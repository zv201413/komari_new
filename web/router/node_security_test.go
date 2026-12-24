package router

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/cmd/flags"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/clients"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils/sudotoken"
	agent_runtime "github.com/komari-monitor/komari/web/agent"
	"github.com/komari-monitor/komari/web/api"
	"github.com/komari-monitor/komari/web/api/public"
	"github.com/pquerna/otp/totp"
)

func TestNodeSecurityPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	flags.DatabaseFile = filepath.Join(t.TempDir(), "komari.db")
	db := dbcore.GetDBInstance()
	const secret = "JBSWY3DPEHPK3PXP"
	if _, err := accounts.CreateAccount("node-security-admin", "node-security-password"); err != nil {
		t.Fatal(err)
	}
	var user models.User
	if err := db.Where("username = ?", "node-security-admin").First(&user).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&user).Update("two_factor", secret)
	for _, s := range []string{"node-security-session", "node-security-other-session"} {
		if err := db.Create(&models.Session{UUID: user.UUID, Session: s, Expires: time.Now().Add(time.Hour)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, node := range []models.Client{{UUID: "security-node-a", Token: "security-token-a", Name: "A", Terminal2FARequired: true, IPv4: "8.8.8.8"}, {UUID: "security-node-b", Token: "security-token-b", Name: "B", Terminal2FARequired: true, IPv4: "8.8.8.8"}} {
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
		agent_runtime.KeepAlivePresence(node.UUID, 1, time.Minute)
		agent_runtime.RecordSourceIP(node.UUID, node.Token, "8.8.8.8", 0, time.Minute)
	}
	if err := config.Set(config.Sudo2FaRequiredKey, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		config.Set(config.Sudo2FaRequiredKey, false)
		config.Set(config.NodeIPTrustEnabledKey, false)
		db.Where("uuid = ?", user.UUID).Delete(&models.Session{})
		accounts.DeleteAccountByUsername(user.Username)
		clients.DeleteClient("security-node-a")
		clients.DeleteClient("security-node-b")
		agent_runtime.DeleteConnectedClients("security-node-a")
		agent_runtime.DeleteConnectedClients("security-node-b")
		agent_runtime.SetPresence("security-node-a", 1, false)
		agent_runtime.SetPresence("security-node-b", 1, false)
	})
	r := gin.New()
	r.SetTrustedProxies(nil)
	r.Use(api.IdentityMiddleware())
	registerAdminRoutes(r)
	registerPublicRoutes(r)
	registerAgentRoutes(r)
	call := func(method, path, session, body, code string, cookie *http.Cookie, upgrade bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.RemoteAddr = "8.8.8.8:12345"
		req.Header.Set("Content-Type", "application/json")
		if code != "" {
			req.Header.Set("X-2FA-Code", code)
		}
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: session})
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if upgrade {
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Connection", "Upgrade")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	want := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body.String())
		}
	}
	const path = "/api/admin/client/security-node-a/trust-login-ip"
	want(call("POST", path, "", `{"enabled":true}`, "", nil, false), 401)
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "", nil, false), 401)
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "invalid", nil, false), 401)
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	const masterPath = "/api/admin/client/ip-trust-policy"
	want(call("POST", masterPath, "node-security-session", `{"enabled":true}`, "", nil, false), 401)
	want(call("POST", masterPath, "node-security-session", `{"enabled":true}`, "invalid", nil, false), 401)
	master := call("POST", masterPath, "node-security-session", `{"enabled":true}`, code, nil, false)
	want(master, 200)
	var masterGrant *http.Cookie
	for _, cookie := range master.Result().Cookies() {
		if cookie.Name == "komari_ip_trust_admin" {
			masterGrant = cookie
		}
	}
	if masterGrant == nil {
		t.Fatal("verified master did not issue an editing grant")
	}
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 200)
	a, _ := clients.GetClientByUUID("security-node-a")
	b, _ := clients.GetClientByUUID("security-node-b")
	if !a.TrustLoginIP || b.TrustLoginIP {
		t.Fatal("trust did not stay isolated to selected node")
	}
	const nodeBPath = "/api/admin/client/security-node-b/trust-login-ip"
	want(call("POST", nodeBPath, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 200)
	want(call("POST", nodeBPath, "node-security-session", `{"enabled":false}`, "", nil, false), 200)
	want(call("POST", "/api/admin/settings/", "node-security-session", `{"node_ip_trust_enabled":true}`, "", nil, false), 401)
	// Neither ordinary edits nor agent metadata can bypass the security endpoint.
	want(call("POST", "/api/admin/client/security-node-b/edit", "node-security-session", `{"trust_login_ip":true}`, "", nil, false), 200)
	if err := clients.SaveClientInfo(map[string]interface{}{"uuid": "security-node-b", "trust_login_ip": true}); err != nil {
		t.Fatal(err)
	}
	b, _ = clients.GetClientByUUID("security-node-b")
	if b.TrustLoginIP {
		t.Fatal("unverified trust mutation accepted")
	}

	agent_runtime.KeepAlivePresence(a.UUID, 1, time.Minute)
	agent_runtime.RecordSourceIP(a.UUID, a.Token, "8.8.8.8", 0, time.Minute)
	login, _ := json.Marshal(public.LoginRequest{Username: user.Username, Password: "node-security-password"})
	want(call("POST", "/api/login", "", string(login), "", nil, false), 200)
	wrongPassword, _ := json.Marshal(public.LoginRequest{Username: user.Username, Password: "wrong"})
	want(call("POST", "/api/login", "", string(wrongPassword), "", nil, false), 401)
	// A legacy enabled switch must not trust an unlisted NAT64 IPv4 exit.
	if err := clients.SaveClientInfo(map[string]interface{}{"uuid": a.UUID, "ipv4": "", "ipv6": "2001:4860:4860::8888"}); err != nil {
		t.Fatal(err)
	}
	want(call("POST", "/api/login", "", string(login), "", nil, false), 401)
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 409)
	list := call("GET", "/api/admin/client/list", "node-security-session", "", "", nil, false)
	want(list, 200)
	var nodes []models.Client
	if err := json.Unmarshal(list.Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		if node.UUID == a.UUID && (node.ConnectionSourceIP != "8.8.8.8" || node.IPTrustEligible || node.IPv6 != "2001:4860:4860::8888") {
			t.Fatalf("incorrect NAT64 metadata: %+v", node)
		}
	}
	guestNodes := call("GET", "/api/nodes", "", "", "", nil, false)
	want(guestNodes, 200)
	if bytes.Contains(guestNodes.Body.Bytes(), []byte("connection_source_ip")) || bytes.Contains(guestNodes.Body.Bytes(), []byte("ip_trust_eligible")) {
		t.Fatal("connection source disclosed to guests")
	}
	// A self-reported native address cannot exempt another IP. Once the
	// displayed IPv4 matches the verified source, its exemption resumes.
	if err := clients.SaveClientInfo(map[string]interface{}{"uuid": a.UUID, "ipv4": "8.8.8.8", "ipv6": ""}); err != nil {
		t.Fatal(err)
	}
	want(call("POST", "/api/login", "", string(login), "", nil, false), 200)
	// Closing the valve suspends all exemptions and preserves node choices.
	want(call("POST", masterPath, "node-security-session", `{"enabled":false}`, "", masterGrant, false), 401)
	want(call("POST", masterPath, "node-security-session", `{"enabled":false}`, code, masterGrant, false), 200)
	a, _ = clients.GetClientByUUID("security-node-a")
	if !a.TrustLoginIP {
		t.Fatal("closing master erased node choice")
	}
	want(call("POST", "/api/login", "", string(login), "", nil, false), 401)
	want(call("POST", nodeBPath, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 401)
	// Revocation remains available with the valve closed and without a grant.
	want(call("POST", path, "node-security-session", `{"enabled":false}`, "", nil, false), 200)
	want(call("POST", "/api/login", "", string(login), "", nil, false), 401)
	master = call("POST", masterPath, "node-security-session", `{"enabled":true}`, code, nil, false)
	want(master, 200)
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 401)
	for _, cookie := range master.Result().Cookies() {
		if cookie.Name == "komari_ip_trust_admin" {
			masterGrant = cookie
		}
	}
	want(call("POST", path, "node-security-other-session", `{"enabled":true}`, "", masterGrant, false), 401)
	// The display IP and live connection must both be verified.
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 200)
	agent_runtime.SetPresence(a.UUID, 1, false)
	want(call("POST", "/api/login", "", string(login), "", nil, false), 401)
	want(call("POST", path, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 409)

	want(call("POST", "/api/admin/sudo-auth", "node-security-session", `{"2fa_code":"`+code+`","duration":"1h"}`, "", nil, false), 400)
	auth := call("POST", "/api/admin/sudo-auth", "node-security-session", `{"uuid":"security-node-a","2fa_code":"`+code+`","duration":"1h"}`, "", nil, false)
	want(auth, 200)
	var grant *http.Cookie
	for _, cookie := range auth.Result().Cookies() {
		if cookie.Name == sudotoken.CookieName {
			grant = cookie
		}
	}
	if grant == nil || grant.Path != sudotoken.CookiePath(a.UUID) {
		t.Fatal("grant cookie was not scoped to node A")
	}
	want(call("GET", "/api/admin/client/security-node-a/sudo-check", "node-security-session", "", "", grant, false), 200)
	want(call("GET", "/api/admin/client/security-node-b/sudo-check", "node-security-session", "", "", grant, false), 401)
	want(call("GET", "/api/admin/client/security-node-a/sudo-check", "node-security-other-session", "", "", grant, false), 401)
	want(call("GET", "/api/admin/client/security-node-b/terminal", "node-security-session", "", "", grant, true), 401)
	legacy := &http.Cookie{Name: "sudo_token", Value: grant.Value}
	want(call("GET", "/api/admin/client/security-node-a/sudo-check", "node-security-session", "", "", legacy, false), 401)

	t.Run("custom terminal trust durations", func(t *testing.T) {
		for _, tt := range []struct {
			duration  string
			maxAge    int
			singleUse bool
		}{
			{"", 10, true},
			{"always", 10, true},
			{"1m", 60, false},
			{"90m", 5400, false},
			{"3h", 10800, false},
			{"24h", 86400, false},
			{"48h", 172800, false},
		} {
			t.Run(tt.duration, func(t *testing.T) {
				body := `{"uuid":"security-node-a","2fa_code":"` + code + `","duration":"` + tt.duration + `"}`
				auth := call("POST", "/api/admin/sudo-auth", "node-security-session", body, "", nil, false)
				want(auth, 200)
				var cookie *http.Cookie
				for _, c := range auth.Result().Cookies() {
					if c.Name == sudotoken.CookieName {
						cookie = c
					}
				}
				if cookie == nil || cookie.MaxAge != tt.maxAge || cookie.Path != sudotoken.CookiePath(a.UUID) || !cookie.HttpOnly {
					t.Fatalf("incorrect custom trust cookie: %+v", cookie)
				}
				// Preflight must not consume a grant, even when duration is blank.
				for i := 0; i < 2; i++ {
					want(call("GET", "/api/admin/client/security-node-a/sudo-check", "node-security-session", "", "", cookie, false), 200)
				}
				want(call("GET", "/api/admin/client/security-node-b/sudo-check", "node-security-session", "", "", cookie, false), 401)
				want(call("GET", "/api/admin/client/security-node-a/sudo-check", "node-security-other-session", "", "", cookie, false), 401)
				if !sudotoken.Default.Validate(cookie.Value, user.UUID, "node-security-session", a.UUID, true) {
					t.Fatal("grant did not authorize the first terminal connection")
				}
				status := http.StatusOK
				if tt.singleUse {
					status = http.StatusUnauthorized
				}
				want(call("GET", "/api/admin/client/security-node-a/sudo-check", "node-security-session", "", "", cookie, false), status)
			})
		}
		for _, invalid := range []string{"0m", "-1h", "1.5h", "1h30m", "30s", "2562048h"} {
			body := `{"uuid":"security-node-a","2fa_code":"` + code + `","duration":"` + invalid + `"}`
			response := call("POST", "/api/admin/sudo-auth", "node-security-session", body, "", nil, false)
			want(response, http.StatusBadRequest)
			if len(response.Result().Cookies()) != 0 {
				t.Fatalf("invalid duration %q issued a grant", invalid)
			}
		}
	})

	t.Run("terminal resume", func(t *testing.T) {
		testTerminalResume(t, r, user.UUID, a, b)
	})

	{
		// Exercise the same deletion endpoint as the node table, with two
		// trusted agents sharing an exit IP and an independent manual entry.
		agent_runtime.KeepAlivePresence(b.UUID, 1, time.Minute)
		agent_runtime.RecordSourceIP(b.UUID, b.Token, "8.8.8.8", 0, time.Minute)
		want(call("POST", nodeBPath, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 200)
		b, _ = clients.GetClientByUUID("security-node-b")
		for _, node := range []models.Client{a, b} {
			agent_runtime.KeepAlivePresence(node.UUID, 1, time.Minute)
			agent_runtime.RecordSourceIP(node.UUID, node.Token, "8.8.8.8", 0, time.Minute)
		}
		want(call("POST", "/api/login", "", string(login), "", nil, false), 200)
		want(call("POST", "/api/admin/client/security-node-a/remove", "", "", "", nil, false), 401)
		want(call("POST", "/api/admin/client/security-node-a/remove", "node-security-session", "", "", nil, false), 200)
		if _, err := clients.GetClientByUUID(a.UUID); err == nil {
			t.Fatal("deleted node still exists")
		}
		if agent_runtime.MatchesSourceIP(a.UUID, a.Token, "8.8.8.8") {
			t.Fatal("deleted node retained its observed source IP")
		}
		// Node B still authorizes the shared IP until its own trust is revoked.
		want(call("POST", "/api/login", "", string(login), "", nil, false), 200)
		want(call("POST", nodeBPath, "node-security-session", `{"enabled":false}`, "", nil, false), 200)
		want(call("POST", "/api/login", "", string(login), "", nil, false), 401)
		want(call("POST", nodeBPath, "node-security-session", `{"enabled":true}`, "", masterGrant, false), 200)
		if err := accounts.AddTrustedIP(user.UUID, "8.8.8.8"); err != nil {
			t.Fatal(err)
		}
		want(call("POST", "/api/admin/client/security-node-b/remove", "node-security-session", "", "", nil, false), 200)
		if agent_runtime.MatchesSourceIP(b.UUID, b.Token, "8.8.8.8") {
			t.Fatal("last deleted node retained its observed source IP")
		}
		// Deleting an automatic grant must not delete an explicitly added IP.
		if trusted, err := accounts.IsTrustedIP(user.UUID, "8.8.8.8"); err != nil || !trusted {
			t.Fatalf("manual trust was lost: trusted=%v, err=%v", trusted, err)
		}
		want(call("POST", "/api/login", "", string(login), "", nil, false), 200)
		want(call("POST", "/api/admin/trusted-ips/remove", "node-security-session", `{"ip":"8.8.8.8"}`, "", nil, false), 200)
		want(call("POST", "/api/login", "", string(login), "", nil, false), 401)
	}
}
