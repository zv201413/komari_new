package router

import (
	"bytes"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/clients"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/web/api"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPerNodeTerminalPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := dbcore.GetDBInstance()
	const owner = "terminal-policy-owner"
	const raw = "terminal-policy-session"
	const secret = "JBSWY3DPEHPK3PXP"
	db.Create(&models.User{UUID: owner, Username: owner, TwoFactor: secret})
	db.Create(&models.Session{UUID: owner, Session: accounts.HashSessionToken(raw), Expires: time.Now().Add(time.Hour)})
	for _, id := range []string{"policy-a", "policy-b"} {
		db.Create(&models.Client{UUID: id, Token: id, Name: id})
	}
	defer func() {
		db.Where("uuid = ?", owner).Delete(&models.User{})
		db.Where("uuid = ?", owner).Delete(&models.Session{})
		for _, id := range []string{"policy-a", "policy-b"} {
			clients.DeleteClient(id)
		}
	}()
	r := gin.New()
	r.Use(api.IdentityMiddleware())
	registerAdminRoutes(r)
	call := func(method, path, session, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: session})
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d want %d %s", path, w.Code, want, w.Body.String())
		}
	}
	call("POST", "/api/admin/client/policy-a/terminal-policy", "", `{"required":true}`, 401)
	call("POST", "/api/admin/client/policy-a/terminal-policy", raw, `{"required":true}`, 200)
	call("GET", "/api/admin/client/policy-a/sudo-check", raw, "", 401)
	call("GET", "/api/admin/client/policy-b/sudo-check", raw, "", 200)
	clients.SaveClient(map[string]interface{}{"uuid": "policy-a", "Terminal2FARequired": false})
	clients.SaveClientInfo(map[string]interface{}{"uuid": "policy-a", "terminal_2fa_required": false})
	call("GET", "/api/admin/client/policy-a/sudo-check", raw, "", 401)
	call("POST", "/api/admin/client/policy-a/terminal-policy", raw, `{"required":false}`, 403)
	code, _ := totp.GenerateCode(secret, time.Now())
	call("POST", "/api/admin/client/policy-a/terminal-policy", raw, fmt.Sprintf(`{"required":false,"2fa_code":%q}`, code), 200)
	call("GET", "/api/admin/client/policy-a/sudo-check", raw, "", 200)
}
