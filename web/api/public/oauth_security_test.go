package public

import (
	"bytes"
	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/web/oauth"
	"github.com/komari-monitor/komari/web/oauth/factory"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type securityTestProvider struct{ Config struct{} }

func (*securityTestProvider) GetName() string                           { return "security-test" }
func (p *securityTestProvider) GetConfiguration() factory.Configuration { return &p.Config }
func (*securityTestProvider) GetAuthorizationURL(string) (string, string) {
	return "https://provider.example/authorize", "test-state"
}
func (*securityTestProvider) OnCallback(*gin.Context, string, map[string]string, string) (factory.OidcCallback, error) {
	return factory.OidcCallback{UserId: "external-id"}, nil
}
func (*securityTestProvider) Init() error    { return nil }
func (*securityTestProvider) Destroy() error { return nil }

func TestOAuthRequiresSecondFactorBeforeCreatingSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const owner = "oauth-security-owner"
	const secret = "JBSWY3DPEHPK3PXP"
	db := dbcore.GetDBInstance()
	db.Create(&models.User{UUID: owner, Username: owner, SSOID: "security-test_external-id", TwoFactor: secret})
	defer db.Where("uuid = ?", owner).Delete(&models.Session{})
	defer db.Where("uuid = ?", owner).Delete(&models.User{})
	config.Set(config.OAuthEnabledKey, true)
	defer config.Set(config.OAuthEnabledKey, false)
	factory.RegisterOidcProvider(func() factory.IOidcProvider { return &securityTestProvider{} })
	if err := oauth.LoadProvider("security-test", "{}"); err != nil {
		t.Fatal(err)
	}
	defer oauth.Shutdown()
	r := gin.New()
	r.GET("/callback", OAuthCallback)
	r.POST("/api/oauth/2fa", OAuthSecondFactor)
	callback := func(state string, want int) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/callback?state="+state, nil)
		req.RemoteAddr = "192.0.2.10:1234"
		req.AddCookie(&http.Cookie{Name: "oauth_state", Value: "test-state"})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("callback %d want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	callback("wrong", 400)
	w := callback("test-state", 302)
	if w.Header().Get("Location") != "/oauth-2fa" {
		t.Fatal("OAuth skipped account 2FA")
	}
	var challenge *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "session_token" {
			t.Fatal("session issued before 2FA")
		}
		if c.Name == "oauth_2fa_token" {
			challenge = c
		}
	}
	if challenge == nil {
		t.Fatal("missing challenge cookie")
	}
	verify := func(code, ip string, want int) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/oauth/2fa", bytes.NewBufferString(`{"2fa_code":"`+code+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = ip + ":1234"
		req.AddCookie(challenge)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("verify %d want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	code, _ := totp.GenerateCode(secret, time.Now())
	verify(code, "192.0.2.20", 401)
	verify("bad", "192.0.2.10", 403)
	response := verify(code, "192.0.2.10", 200)
	var raw string
	for _, c := range response.Result().Cookies() {
		if c.Name == "session_token" {
			raw = c.Value
		}
	}
	if _, err := accounts.GetSession(raw); err != nil {
		t.Fatalf("verified session unusable: %v", err)
	}
	verify(code, "192.0.2.10", 401)
}
