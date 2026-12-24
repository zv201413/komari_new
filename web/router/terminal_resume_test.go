package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/utils/sudotoken"
	agent_runtime "github.com/komari-monitor/komari/web/agent"
)

func testTerminalResume(t *testing.T, router http.Handler, userID string, node, otherNode models.Client) {
	const session = "node-security-session"
	const protocol = "komari-terminal-resume"
	server := httptest.NewServer(router)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	dial := func(path, cookie, offer string, wantStatus int) *websocket.Conn {
		t.Helper()
		headers := http.Header{"Origin": {server.URL}}
		if cookie != "" {
			headers.Set("Cookie", cookie)
		}
		dialer := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
		if offer != "" {
			dialer.Subprotocols = []string{offer}
		}
		conn, response, err := dialer.Dial(wsURL+path, headers)
		if response == nil || response.StatusCode != wantStatus {
			t.Fatalf("websocket returned %v, want status %d: %v", response, wantStatus, err)
		}
		if conn != nil {
			t.Cleanup(func() { conn.Close() })
		} else {
			response.Body.Close()
		}
		return conn
	}
	read := func(conn *websocket.Conn, kind int) []byte {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			got, data, err := conn.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if got == kind {
				return data
			}
		}
	}
	readControl := func(conn *websocket.Conn, kind string) string {
		t.Helper()
		for {
			var control struct {
				Type             string `json:"type"`
				RequestID        string `json:"request_id"`
				RetentionSeconds int    `json:"retention_seconds"`
			}
			if json.Unmarshal(read(conn, websocket.TextMessage), &control) == nil {
				if control.Type != kind {
					t.Fatalf("unexpected control %q, want %q", control.Type, kind)
				}
				if kind == "assigned" && control.RetentionSeconds != 600 {
					t.Fatalf("custom retention not negotiated: %d", control.RetentionSeconds)
				}
				return control.RequestID
			}
		}
	}
	write := func(conn *websocket.Conn, kind int, data string) {
		t.Helper()
		if err := conn.WriteMessage(kind, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	checkForward := func(from, to *websocket.Conn, message string) {
		t.Helper()
		write(from, websocket.BinaryMessage, message)
		if got := string(read(to, websocket.BinaryMessage)); got != message {
			t.Fatalf("forwarded %q, want %q", got, message)
		}
	}

	control := dial("/api/clients/report?token="+url.QueryEscape(node.Token), "", "", http.StatusSwitchingProtocols)
	defer control.Close()
	write(control, websocket.TextMessage, "{}")
	for until := time.Now().Add(2 * time.Second); agent_runtime.GetConnectedClients()[node.UUID] == nil; {
		if time.Now().After(until) {
			t.Fatal("agent did not register")
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Cleanup(func() { agent_runtime.DeleteConnectedClients(node.UUID) })
	readDispatch := func() string {
		t.Helper()
		control.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, data, err := control.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			var request struct {
				Message   string `json:"message"`
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(data, &request) == nil && request.Message == "terminal" && request.RequestID != "" {
				return request.RequestID
			}
		}
	}

	path := "/api/admin/client/" + node.UUID + "/terminal"
	cookie := "session_token=" + session
	grant := sudotoken.Default.Create(userID, session, node.UUID, time.Minute, true)
	browser := dial(path+"?resume=1&retention_seconds=600", cookie+"; "+sudotoken.CookieName+"="+grant, "", http.StatusSwitchingProtocols)
	id := readControl(browser, "assigned")
	if dispatched := readDispatch(); dispatched != id {
		t.Fatalf("terminal dispatch %q differs from browser assignment %q", dispatched, id)
	}
	dial(path, cookie+"; "+sudotoken.CookieName+"="+grant, "", http.StatusUnauthorized)
	agentPath := func(token string) string {
		return "/api/clients/terminal?" + (url.Values{"id": {id}, "token": {token}}).Encode()
	}
	dial(agentPath(otherNode.Token), "", protocol, http.StatusNotFound)
	agent := dial(agentPath(node.Token), "", protocol, http.StatusSwitchingProtocols)
	if agent.Subprotocol() != protocol {
		t.Fatalf("agent negotiated %q", agent.Subprotocol())
	}
	readControl(agent, "ready")
	readControl(browser, "ready")
	checkForward(agent, browser, "terminal output")
	browser.UnderlyingConn().Close()
	readControl(agent, "abort")

	resume := path + "/resume?request_id=" + url.QueryEscape(id)
	dial(resume, "session_token=node-security-other-session", "", http.StatusNotFound)
	dial(strings.Replace(resume, node.UUID, otherNode.UUID, 1), cookie, "", http.StatusNotFound)
	browser = dial(resume, cookie, "", http.StatusSwitchingProtocols)
	if readControl(browser, "assigned") != id {
		t.Fatal("resumed browser got a different terminal")
	}
	readControl(browser, "ready")
	readControl(agent, "ready")
	checkForward(browser, agent, "terminal input")

	agent.UnderlyingConn().Close()
	readControl(browser, "abort")
	agent = dial(agentPath(node.Token), "", protocol, http.StatusSwitchingProtocols)
	readControl(agent, "ready")
	readControl(browser, "ready")
	checkForward(agent, browser, "output after agent reattached")
	write(browser, websocket.TextMessage, `{"type":"terminate"}`)
	readControl(agent, "terminate")
	dial(resume, cookie, "", http.StatusNotFound)

	// Legacy browsers keep their existing wire format even with a new agent.
	legacyGrant := sudotoken.Default.Create(userID, session, node.UUID, time.Minute, true)
	browser = dial(path, cookie+"; "+sudotoken.CookieName+"="+legacyGrant, "", http.StatusSwitchingProtocols)
	if wait := string(read(browser, websocket.TextMessage)); !strings.Contains(wait, "waiting for agent") {
		t.Fatalf("unexpected legacy greeting %q", wait)
	}
	id = readDispatch()
	agent = dial(agentPath(node.Token), "", protocol, http.StatusSwitchingProtocols)
	if agent.Subprotocol() != "" {
		t.Fatal("legacy browser must use the original agent connection format")
	}
	checkForward(agent, browser, "legacy output")
	browser.Close()
	agent.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := agent.ReadMessage(); err == nil {
		t.Fatal("legacy terminal did not close with its browser")
	}
}
