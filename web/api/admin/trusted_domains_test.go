package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/web/api"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDomainPreviewIsBoundToUserAndConfirmedSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := dbcore.GetDBInstance()
	const owner = "dns-preview-owner"
	const secret = "JBSWY3DPEHPK3PXP"
	if err := db.Create(&models.User{UUID: owner, Username: owner, TwoFactor: secret}).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Where("user_uuid = ?", owner).Delete(&models.TrustedDomain{})
	defer db.Where("uuid = ?", owner).Delete(&models.User{})
	old := resolveTrustedDomain
	defer func() { resolveTrustedDomain = old }()
	resolveTrustedDomain = func(context.Context, string) ([]string, []string, error) {
		return []string{"203.0.113.10"}, []string{"2001:db8::10"}, nil
	}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("uuid", c.GetHeader("X-Test-User")) })
	r.POST("/resolve", ResolveTrustedDomain)
	r.POST("/confirm", api.RequireSensitive2FA(), ConfirmTrustedDomain)
	call := func(path, actor string, body any, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", actor)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		var result map[string]any
		json.Unmarshal(w.Body.Bytes(), &result)
		return result
	}
	preview := call("/resolve", owner, map[string]any{"domain": "node.example.com"}, 200)["data"].(map[string]any)
	token := preview["token"].(string)
	call("/confirm", owner, map[string]any{"token": token}, http.StatusUnauthorized)
	code, _ := totp.GenerateCode(secret, time.Now())
	call("/confirm", owner, map[string]any{"token": token, "2fa_code": code, "ipv4": []string{"8.8.8.8"}}, 200)
	var row models.TrustedDomain
	db.Where("user_uuid = ?", owner).First(&row)
	if row.IPv4[0] != "203.0.113.10" {
		t.Fatal("client substituted unpreviewed addresses")
	}
	call("/confirm", owner, map[string]any{"token": token, "2fa_code": code}, 409)
}
