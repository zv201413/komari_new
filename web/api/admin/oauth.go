package admin

import (
	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils"
	"github.com/komari-monitor/komari/web/api"
	"github.com/komari-monitor/komari/web/oauth"
	"net/http"
)

// oauth.go
// 外部账号绑定/解绑：绑定走 302 重定向，保留为 REST handler（不走 RPC 桥）。
// OIDC provider 配置的 get/set 已迁移为 RPC2 方法（见 web/rpc/jsonrpc/admin.provider.go）。

func BindingExternalAccount(c *gin.Context) {
	session, _ := c.Cookie("session_token")
	user, err := accounts.GetUserBySession(session)
	if err != nil {
		api.RespondError(c, 500, "No user found: "+err.Error())
		return
	}
	enabled, _ := config.GetAs[bool](config.OAuthEnabledKey, false)
	provider := oauth.CurrentProvider()
	if !enabled || provider == nil {
		api.RespondError(c, 403, "OAuth is not enabled")
		return
	}
	authURL, state := provider.GetAuthorizationURL(utils.GetCallbackURL(c))
	if state == "" || authURL == "" {
		api.RespondError(c, 500, "OAuth initialization failed")
		return
	}
	if !oauth.SaveBinding(state, oauth.SecurityFlow{UserUUID: user.UUID, SessionHash: accounts.HashSessionToken(session)}) {
		api.RespondError(c, 429, "Too many pending bindings")
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: "oauth_state", Value: state, Path: "/", MaxAge: 300, Secure: utils.GetScheme(c) == "https", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	api.RespondSuccess(c, map[string]string{"url": authURL})
}

func UnbindExternalAccount(c *gin.Context) {
	session, _ := c.Cookie("session_token")
	user, err := accounts.GetUserBySession(session)
	if err != nil {
		api.RespondError(c, 500, "No user found: "+err.Error())
		return
	}
	if err := accounts.UnbindExternalAccount(user.UUID); err != nil {
		api.RespondError(c, 500, "Failed to unbind external account: "+err.Error())
		return
	}
	api.RespondSuccess(c, nil)
}
