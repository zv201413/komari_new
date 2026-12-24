package terminal

import (
	"crypto/sha256"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/komari-monitor/komari/database/auditlog"
)

const (
	resumeProtocol  = "komari-terminal-resume"
	terminalConnect = 30 * time.Second
	terminalRetain  = 30 * time.Minute
	terminalPing    = 20 * time.Second
	terminalRead    = 65 * time.Second
	terminalWrite   = 5 * time.Second
)

type terminalSession struct {
	id, nodeID, userID, requesterIP string
	loginHash                       [sha256.Size]byte
	resumable, sudoVerified         bool
	retention                       time.Duration
	events                          chan terminalEvent
	done                            chan struct{}
}

var terminalSessions = struct {
	sync.Mutex
	byID map[string]*terminalSession
}{byID: make(map[string]*terminalSession)}

func findTerminalSession(id string) *terminalSession {
	terminalSessions.Lock()
	defer terminalSessions.Unlock()
	return terminalSessions.byID[id]
}

func (s *terminalSession) ownedBy(nodeID, userID, loginToken string) bool {
	return s.resumable && loginToken != "" && s.nodeID == nodeID && s.userID == userID &&
		s.loginHash == sha256.Sum256([]byte(loginToken))
}

func (s *terminalSession) post(event terminalEvent) bool {
	select {
	case s.events <- event:
		return true
	case <-s.done:
		return false
	}
}

// The session owns both peers and their writes. Each peer has one read loop.
// Suspended connections share a deadline until both sides are attached again.
func (s *terminalSession) run(browser *terminalPeer) {
	var agent *terminalPeer
	var connectedAt time.Time
	timer := time.NewTimer(terminalConnect)
	deadline := timer.C
	deadlineAt := time.Now().Add(terminalConnect)
	heartbeat := time.NewTicker(terminalPing)
	defer timer.Stop()
	defer heartbeat.Stop()
	defer func() {
		terminalSessions.Lock()
		delete(terminalSessions.byID, s.id)
		terminalSessions.Unlock()
		close(s.done)
		for _, peer := range []*terminalPeer{browser, agent} {
			if peer != nil {
				peer.control("terminate", "")
				_ = peer.conn.Close()
			}
		}
		if !connectedAt.IsZero() {
			auditlog.Log(s.requesterIP, s.userID, "disconnected, terminal id:"+s.id+", duration:"+time.Since(connectedAt).String(), "terminal")
		}
	}()
	browser.control("assigned", s.id, int(s.retentionDuration().Seconds()))
	browser.write(websocket.TextMessage, []byte("等待被控端连接 waiting for agent...\r\n"))
	go browser.read(s)

	for {
		select {
		case <-deadline:
			if connectedAt.IsZero() && browser != nil {
				browser.write(websocket.TextMessage, []byte("被控端连接超时 timeout\r\n"))
			}
			return
		case <-heartbeat.C:
			for _, peer := range []*terminalPeer{browser, agent} {
				if peer != nil && peer.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(terminalWrite)) != nil {
					_ = peer.conn.Close()
				}
			}
		case event := <-s.events:
			if event.dispatchError != "" {
				if browser != nil {
					browser.write(websocket.TextMessage, []byte(event.dispatchError))
				}
				return
			}
			peer := event.peer
			current, other := &agent, browser
			if peer.browser {
				current, other = &browser, agent
			}
			if event.attach {
				if deadline != nil && !time.Now().Before(deadlineAt) {
					peer.control("terminate", "")
					_ = peer.conn.Close()
					return
				}
				if *current != nil {
					_ = peer.conn.WriteControl(websocket.CloseMessage,
						websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "Previous terminal connection is still attached"),
						time.Now().Add(terminalWrite))
					_ = peer.conn.Close()
					continue
				}
				*current = peer
				if peer.browser {
					peer.control("assigned", s.id, int(s.retentionDuration().Seconds()))
				} else if connectedAt.IsZero() {
					connectedAt = time.Now()
					auditlog.Log(s.requesterIP, s.userID, "established, terminal id:"+s.id, "terminal")
				}
				if other != nil {
					timer.Stop()
					deadline = nil
					browser.control("ready", "")
					agent.control("ready", "")
				} else {
					peer.control("abort", "")
				}
				go peer.read(s)
				continue
			}
			if *current != peer {
				continue
			}
			if event.err != nil {
				*current = nil
				_ = peer.conn.Close()
				gracefulBrowserClose := peer.browser &&
					websocket.IsCloseError(event.err, websocket.CloseNormalClosure, websocket.CloseGoingAway)
				if !peer.resumable || gracefulBrowserClose {
					return
				}
				if deadline == nil {
					deadlineAt = time.Now().Add(s.retentionDuration())
					timer.Reset(s.retentionDuration())
					deadline = timer.C
				}
				if other != nil {
					other.control("abort", "")
				}
				continue
			}
			if forwardTerminalFrame(event, other) {
				return
			}
		}
	}
}

func (s *terminalSession) retentionDuration() time.Duration {
	if s.retention > 0 {
		return s.retention
	}
	return terminalRetain
}
