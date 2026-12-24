package terminal

import (
	"crypto/rand"
	"crypto/sha256"
	"github.com/komari-monitor/komari/internal/config"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/komari-monitor/komari/database/clients"
	"github.com/komari-monitor/komari/utils/sudotoken"
	agent_runtime "github.com/komari-monitor/komari/web/agent"
	"github.com/komari-monitor/komari/web/api"
)

func RequestTerminal(c *gin.Context) {
	nodeID := c.Param("uuid")
	minutes, err := config.GetAs[int]("terminal_retention_minutes", 30)
	if err != nil || minutes < 1 || minutes > 1440 {
		api.RespondError(c, 500, "Invalid terminal retention configuration")
		return
	}
	retention := time.Duration(minutes) * time.Minute
	if raw := c.Query("retention_seconds"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 60 || n > 86400 {
			api.RespondError(c, 400, "Terminal retention must be 60–86400 seconds")
			return
		}
		retention = time.Duration(n) * time.Second
	}

	client, err := clients.GetClientByUUID(nodeID)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, "Client not found")
		return
	}
	if !api.IsWebSocketUpgrade(c) {
		api.RespondError(c, http.StatusBadRequest, "Require WebSocket upgrade")
		return
	}

	userID := c.GetString("uuid")
	loginToken, _ := c.Cookie("session_token")
	_, usingAPIKey := c.Get("api_key")
	requireSudo := client.Terminal2FARequired
	resumable := loginToken != "" && !usingAPIKey && c.Query("resume") == "1"

	if requireSudo {
		token, _ := c.Cookie(sudotoken.CookieName)
		if !sudotoken.Default.Validate(token, userID, loginToken, nodeID, true) {
			api.RespondError(c, http.StatusUnauthorized, "Verify 2FA for this node first")
			return
		}
	}
	conn, err := api.UpgradeWebSocket(c)
	if err != nil {
		return
	}
	session := &terminalSession{
		id:           rand.Text(),
		nodeID:       nodeID,
		userID:       userID,
		loginHash:    sha256.Sum256([]byte(loginToken)),
		requesterIP:  c.ClientIP(),
		resumable:    resumable,
		sudoVerified: requireSudo,
		retention:    retention,
		events:       make(chan terminalEvent),
		done:         make(chan struct{}),
	}
	terminalSessions.Lock()
	terminalSessions.byID[session.id] = session
	terminalSessions.Unlock()
	go session.run(&terminalPeer{conn: conn, browser: true, resumable: resumable})

	agent := agent_runtime.GetConnectedClients()[nodeID]
	if agent == nil {
		session.post(terminalEvent{dispatchError: "Client offline! 被控端离线!\r\n"})
		return
	}
	if err := agent.WriteJSON(gin.H{"message": "terminal", "request_id": session.id, "retention_seconds": int(retention.Seconds())}); err != nil {
		session.post(terminalEvent{dispatchError: "Could not reach agent. 无法连接被控端。\r\n"})
	}
}

// ResumeTerminal reattaches the authenticated browser session to its existing
// PTY. The separate route prevents an older server from opening a second shell.
func ResumeTerminal(c *gin.Context) {
	if !api.IsWebSocketUpgrade(c) {
		api.RespondError(c, http.StatusBadRequest, "Require terminal resume WebSocket")
		return
	}
	nodeID := c.Param("uuid")
	session := findTerminalSession(c.Query("request_id"))
	loginToken, _ := c.Cookie("session_token")
	_, usingAPIKey := c.Get("api_key")
	if session == nil || usingAPIKey || !session.ownedBy(nodeID, c.GetString("uuid"), loginToken) {
		api.RespondError(c, http.StatusNotFound, "Terminal session not found")
		return
	}
	client, err := clients.GetClientByUUID(nodeID)
	if err != nil {
		api.RespondError(c, http.StatusNotFound, "Client not found")
		return
	}
	requireSudo := client.Terminal2FARequired
	if requireSudo && !session.sudoVerified {
		api.RespondError(c, http.StatusUnauthorized, "Verify 2FA for this node first")
		return
	}
	attachTerminalPeer(c, session, true)
}

func upgradeTerminal(c *gin.Context, resumable bool) (*websocket.Conn, error) {
	if !resumable {
		return api.UpgradeWebSocket(c)
	}
	return api.UpgradeWebSocket(c, func(upgrader *websocket.Upgrader) {
		upgrader.Subprotocols = []string{resumeProtocol}
	})
}
