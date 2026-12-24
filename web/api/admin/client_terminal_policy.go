package admin

import (
	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/auditlog"
	"github.com/komari-monitor/komari/database/clients"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/web/api"
	"net/http"
)

func SetClientTerminalPolicy(c *gin.Context) {
	var req struct {
		Required *bool  `json:"required"`
		Code     string `json:"2fa_code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Required == nil {
		api.RespondError(c, 400, "required must be a boolean")
		return
	}
	actor := c.GetString("uuid")
	session, _ := c.Cookie("session_token")
	if _, apiKey := c.Get("api_key"); apiKey || session == "" {
		api.RespondError(c, 401, "A user login session is required")
		return
	}
	node, err := clients.GetClientByUUID(c.Param("uuid"))
	if err != nil {
		api.RespondError(c, 404, "Client not found")
		return
	}
	user, err := accounts.GetUserByUUID(actor)
	if err != nil {
		api.RespondError(c, 401, "Not authenticated")
		return
	}
	if *req.Required && user.TwoFactor == "" {
		api.RespondError(c, 400, "Set up an authenticator before enabling terminal verification")
		return
	}
	if node.Terminal2FARequired && !*req.Required {
		if req.Code != "" {
			c.Set("2fa_code", req.Code)
		}
		if err := api.VerifySensitive2FA(c); err != nil {
			api.RespondSensitive2FAError(c, err, http.StatusForbidden)
			return
		}
	}
	if err := dbcore.GetDBInstance().Model(&models.Client{}).Where("uuid = ?", node.UUID).UpdateColumn("terminal_2fa_required", *req.Required).Error; err != nil {
		api.RespondError(c, 500, "Failed to save terminal policy")
		return
	}
	auditlog.Log(c.ClientIP(), actor, "changed terminal verification for node "+node.UUID, "security")
	api.RespondSuccess(c, gin.H{"terminal_2fa_required": *req.Required})
}
