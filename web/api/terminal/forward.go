package terminal

import (
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"
)

type terminalPeer struct {
	conn      *websocket.Conn
	browser   bool
	resumable bool
}

type terminalEvent struct {
	peer          *terminalPeer
	attach        bool
	messageType   int
	data          []byte
	err           error
	dispatchError string
}

type terminalControl struct {
	Type             string `json:"type"`
	RequestID        string `json:"request_id,omitempty"`
	RetentionSeconds int    `json:"retention_seconds,omitempty"`
}

func (p *terminalPeer) control(kind, id string, retention ...int) {
	if !p.resumable {
		return
	}
	if err := p.conn.SetWriteDeadline(time.Now().Add(terminalWrite)); err != nil {
		_ = p.conn.Close()
		return
	}
	seconds := 0
	if len(retention) > 0 {
		seconds = retention[0]
	}
	if err := p.conn.WriteJSON(terminalControl{Type: kind, RequestID: id, RetentionSeconds: seconds}); err != nil {
		_ = p.conn.Close()
	}
}

func (p *terminalPeer) write(kind int, data []byte) {
	if err := p.conn.SetWriteDeadline(time.Now().Add(terminalWrite)); err != nil {
		_ = p.conn.Close()
		return
	}
	if err := p.conn.WriteMessage(kind, data); err != nil {
		_ = p.conn.Close()
	}
}

func (p *terminalPeer) read(s *terminalSession) {
	refresh := func() error {
		return p.conn.SetReadDeadline(time.Now().Add(terminalRead))
	}
	p.conn.SetPongHandler(func(_ string) error { return refresh() })
	for {
		if err := refresh(); err != nil {
			s.post(terminalEvent{peer: p, err: err})
			return
		}
		kind, data, err := p.conn.ReadMessage()
		if !s.post(terminalEvent{peer: p, messageType: kind, data: data, err: err}) || err != nil {
			return
		}
	}
}

// Return true when a peer explicitly terminates the session. Legacy peers
// still use the original text/binary conventions.
func forwardTerminalFrame(event terminalEvent, other *terminalPeer) bool {
	kind := websocket.BinaryMessage
	if event.messageType == websocket.TextMessage {
		if event.peer.resumable {
			var control terminalControl
			if json.Unmarshal(event.data, &control) != nil {
				return false
			}
			switch control.Type {
			case "terminate":
				return true
			case "heartbeat":
				event.peer.control("heartbeat", "")
				return false
			case "input", "resize":
				if !event.peer.browser {
					return false
				}
				kind = websocket.TextMessage
			default:
				return false
			}
		} else if event.peer.browser && len(event.data) > 0 && event.data[0] == '{' {
			kind = websocket.TextMessage
		}
	}
	if other != nil {
		other.write(kind, event.data)
	}
	return false
}
