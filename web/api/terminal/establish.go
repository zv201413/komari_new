package terminal

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/web/api"
)

func EstablishConnection(c *gin.Context) {
	session := findTerminalSession(c.Query("id"))
	if session == nil || c.GetString("client_uuid") != session.nodeID {
		api.RespondError(c, http.StatusNotFound, "Terminal session not found")
		return
	}
	if !api.IsWebSocketUpgrade(c) {
		api.RespondError(c, http.StatusBadRequest, "Require WebSocket upgrade")
		return
	}
	attachTerminalPeer(c, session, false)
}

func attachTerminalPeer(c *gin.Context, session *terminalSession, browser bool) {
	conn, err := upgradeTerminal(c, session.resumable && !browser)
	if err != nil {
		return
	}
	peer := &terminalPeer{conn: conn, browser: browser, resumable: browser || conn.Subprotocol() == resumeProtocol}
	if !session.post(terminalEvent{peer: peer, attach: true}) {
		peer.control("terminate", "")
		_ = conn.Close()
	}
}
