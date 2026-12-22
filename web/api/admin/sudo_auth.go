package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/auditlog"
	"github.com/komari-monitor/komari/database/clients"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils"
	"github.com/komari-monitor/komari/utils/loginlimiter"
	"github.com/komari-monitor/komari/utils/sudotoken"
	"github.com/komari-monitor/komari/web/api"
)

type sudoAuthRequest struct {
	NodeUUID  string `json:"uuid"`
	TwoFaCode string `json:"2fa_code"`
	Duration  string `json:"duration"` // Empty/"always": single use; positive whole minutes ("90m") or hours ("3h").
}

func parseSudoDuration(d string) (time.Duration, bool, error) {
	d = strings.TrimSpace(d)
	if d == "" || d == "always" {
		return 10 * time.Second, true, nil
	}
	if len(d) < 2 || (d[len(d)-1] != 'm' && d[len(d)-1] != 'h') {
		return 0, false, errors.New("invalid trust duration")
	}
	value := d[:len(d)-1]
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return 0, false, errors.New("invalid trust duration")
		}
	}
	duration, err := time.ParseDuration(d)
	if err != nil || duration <= 0 {
		return 0, false, errors.New("invalid trust duration")
	}
	return duration, false, nil
}

// SudoAuth 验证管理员 2FA 动态码，下发 Sudo Token。
// POST /api/admin/sudo-auth
func SudoAuth(c *gin.Context) {
	var req sudoAuthRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		api.RespondError(c, http.StatusBadRequest, "Invalid request: "+err.Error())
		return
	}
	if req.TwoFaCode == "" {
		api.RespondError(c, http.StatusBadRequest, "2FA code is required")
		return
	}
	if req.NodeUUID == "" {
		api.RespondError(c, http.StatusBadRequest, "Target node UUID is required")
		return
	}
	if _, err := clients.GetClientByUUID(req.NodeUUID); err != nil {
		api.RespondError(c, http.StatusNotFound, "Client not found")
		return
	}
	duration, singleUse, err := parseSudoDuration(req.Duration)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, "Invalid trust duration")
		return
	}

	userUUID, _ := c.Get("uuid")
	uuidStr, _ := userUUID.(string)
	session, _ := c.Cookie("session_token")
	if uuidStr == "" || session == "" {
		api.RespondError(c, http.StatusUnauthorized, "Not authenticated")
		return
	}

	ok, err := accounts.Verify2Fa(uuidStr, req.TwoFaCode, c.ClientIP())
	if _, limited := err.(*loginlimiter.VerificationLimitError); limited {
		api.RespondSensitive2FAError(c, err, http.StatusForbidden)
		return
	}
	if err != nil || !ok {
		api.RespondError(c, http.StatusForbidden, "Invalid 2FA code")
		return
	}

	token := sudotoken.Default.Create(uuidStr, session, req.NodeUUID, duration, singleUse)
	maxAge := int(duration.Seconds())

	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sudotoken.CookieName,
		Value:    token,
		Path:     sudotoken.CookiePath(req.NodeUUID),
		MaxAge:   maxAge,
		Secure:   utils.GetScheme(c) == "https",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	auditlog.Log(c.ClientIP(), uuidStr, "terminal trust granted for node "+req.NodeUUID+": "+req.Duration, "security")
	api.RespondSuccess(c, gin.H{"granted": true})
}

// SudoCheck HTTP 预检：前端建立终端 WS 前先确认 Sudo Token 有效。
// GET /api/admin/client/:uuid/sudo-check
func SudoCheck(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	node := c.Param("uuid")
	if _, err := clients.GetClientByUUID(node); err != nil {
		api.RespondError(c, http.StatusNotFound, "Client not found")
		return
	}
	sudo2FARequired, _ := config.GetAs[bool](config.Sudo2FaRequiredKey, false)
	if !sudo2FARequired {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}
	token, err := c.Cookie(sudotoken.CookieName)
	if err != nil || token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"status": "error", "message": "sudo token required"})
		return
	}
	session, _ := c.Cookie("session_token")
	ok := sudotoken.Default.Validate(token, c.GetString("uuid"), session, node, false)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"status": "error", "message": "sudo token expired"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
