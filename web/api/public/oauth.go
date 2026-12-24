package public

import (
	"crypto/subtle"
	"fmt"
	"github.com/komari-monitor/komari/web/api"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/auditlog"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils"
	"github.com/komari-monitor/komari/web/oauth"
)

// /api/oauth
func OAuth(c *gin.Context) {
	OAuthEnabled, _ := config.GetAs[bool](config.OAuthEnabledKey, false)
	if !OAuthEnabled {
		c.JSON(403, gin.H{"status": "error", "error": "OAuth is not enabled"})
		return
	}

	provider := oauth.CurrentProvider()
	if provider == nil {
		api.RespondError(c, 500, "OAuth provider is not configured")
		return
	}
	authURL, state := provider.GetAuthorizationURL(utils.GetCallbackURL(c))
	if state == "" || authURL == "" {
		api.RespondError(c, 500, "OAuth initialization failed")
		return
	}

	http.SetCookie(c.Writer, &http.Cookie{Name: "oauth_state", Value: state, Path: "/", MaxAge: 300, Secure: utils.GetScheme(c) == "https", HttpOnly: true, SameSite: http.SameSiteLaxMode})

	c.Redirect(302, authURL)
}

// /api/oauth_callback
func OAuthCallback(c *gin.Context) {

	// 验证state防止CSRF攻击
	state, _ := c.Cookie("oauth_state")
	http.SetCookie(c.Writer, &http.Cookie{Name: "oauth_state", Value: "", Path: "/", MaxAge: -1, Secure: utils.GetScheme(c) == "https", HttpOnly: true, SameSite: http.SameSiteLaxMode})

	enabled, _ := config.GetAs[bool](config.OAuthEnabledKey, false)
	provider := oauth.CurrentProvider()
	if !enabled || provider == nil {
		api.RespondError(c, 403, "OAuth is not enabled")
		return
	}
	if state == "" || c.Query("state") == "" || subtle.ConstantTimeCompare([]byte(state), []byte(c.Query("state"))) != 1 {
		api.RespondError(c, 400, "Invalid state")
		return
	}

	queries := make(map[string]string)
	for key, values := range c.Request.URL.Query() {
		if len(values) > 0 {
			queries[key] = values[0]
		}
	}
	oidcUser, err := provider.OnCallback(c, state, queries, utils.GetCallbackURL(c))
	if err != nil {
		c.JSON(500, gin.H{"status": "error", "error": "Failed to get user info: " + err.Error()})
		return
	}

	// ID作为SSO ID
	sso_id := fmt.Sprintf("%s_%s", provider.GetName(), oidcUser.UserId)

	binding, isBinding := oauth.ConsumeBinding(state)
	if !isBinding && binding.UserUUID != "" {
		api.RespondError(c, 403, "Binding request expired")
		return
	}
	if isBinding {
		session, _ := c.Cookie("session_token")
		actor, err := accounts.GetSession(session)
		if err != nil || actor != binding.UserUUID || accounts.HashSessionToken(session) != binding.SessionHash {
			api.RespondError(c, 403, "Binding session expired")
			return
		}
		if existing, err := accounts.GetUserBySSO(sso_id); err == nil && existing.UUID != actor {
			api.RespondError(c, 409, "External account is already bound to another user")
			return
		}
		if err := accounts.BindingExternalAccount(actor, sso_id); err != nil {
			api.RespondError(c, 500, "Binding failed")
			return
		}
		auditlog.Log(c.ClientIP(), actor, "bound external account (OAuth)", "security")
		c.Redirect(302, "/admin")
		return
	}

	// 尝试获取用户
	user, err := accounts.GetUserBySSO(sso_id)
	if err != nil {
		c.JSON(401, gin.H{
			"status":  "error",
			"message": "please log in and bind your external account first.",
		})
		return
	}

	if user.TwoFactor != "" {
		token, ok := oauth.NewChallenge(user.UUID, c.ClientIP())
		if !ok {
			api.RespondError(c, 429, "Too many pending OAuth challenges")
			return
		}
		http.SetCookie(c.Writer, &http.Cookie{Name: "oauth_2fa_token", Value: token, Path: "/api/oauth/2fa", MaxAge: 300, Secure: utils.GetScheme(c) == "https", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		c.Redirect(302, "/oauth-2fa")
		return
	}
	// 创建会话（OAuth 登录固定 30 天）
	session, err := accounts.CreateSession(user.UUID, 30*86400, c.Request.UserAgent(), c.ClientIP(), "oauth")
	if err != nil {
		c.JSON(500, gin.H{"status": "error", "message": err.Error()})
		return
	}

	// 设置cookie并返回
	setSessionCookie(c, session, 30*86400)
	auditlog.Log(c.ClientIP(), user.UUID, "logged in (OAuth)", "login")
	c.Redirect(302, "/admin")
}

func OAuthSecondFactor(c *gin.Context) {
	enabled, _ := config.GetAs[bool](config.OAuthEnabledKey, false)
	if !enabled {
		api.RespondError(c, 403, "OAuth is not enabled")
		return
	}
	token, _ := c.Cookie("oauth_2fa_token")
	flow, ok := oauth.Challenge(token, c.ClientIP())
	if !ok {
		api.RespondError(c, 401, "OAuth challenge expired; sign in again")
		return
	}
	var req struct {
		Code string `json:"2fa_code"`
	}
	if c.ShouldBindJSON(&req) != nil {
		api.RespondError(c, 400, "Invalid request")
		return
	}
	valid, err := accounts.Verify2Fa(flow.UserUUID, req.Code, c.ClientIP())
	if err != nil {
		api.RespondSensitive2FAError(c, err, 403)
		return
	}
	if !valid {
		api.RespondError(c, 403, "Invalid 2FA code")
		return
	}
	if !oauth.ConsumeChallenge(token) {
		api.RespondError(c, 401, "OAuth challenge already used")
		return
	}
	session, err := accounts.CreateSession(flow.UserUUID, 30*86400, c.Request.UserAgent(), c.ClientIP(), "oauth")
	if err != nil {
		api.RespondError(c, 500, "Failed to create login session")
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: "oauth_2fa_token", Value: "", Path: "/api/oauth/2fa", MaxAge: -1, HttpOnly: true, Secure: utils.GetScheme(c) == "https", SameSite: http.SameSiteLaxMode})
	setSessionCookie(c, session, 30*86400)
	auditlog.Log(c.ClientIP(), flow.UserUUID, "logged in (OAuth + 2FA)", "login")
	api.RespondSuccess(c, nil)
}
