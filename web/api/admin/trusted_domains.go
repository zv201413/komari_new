package admin

import (
	"crypto/rand"
	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/database/accounts"
	"github.com/komari-monitor/komari/database/auditlog"
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/web/api"
	"sync"
	"time"
)

type domainPreview struct {
	Row     models.TrustedDomain
	Expires time.Time
}

var domainPreviews = struct {
	sync.Mutex
	Rows map[string]domainPreview
}{Rows: map[string]domainPreview{}}
var resolveTrustedDomain = accounts.ResolveDomain

func GetTrustedDomains(c *gin.Context) {
	rows, err := accounts.GetTrustedDomains(c.GetString("uuid"))
	if err != nil {
		api.RespondError(c, 500, "Failed to load trusted domains")
		return
	}
	api.RespondSuccess(c, rows)
}
func ResolveTrustedDomain(c *gin.Context) {
	var req struct {
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&req) != nil {
		api.RespondError(c, 400, "Invalid request")
		return
	}
	host, err := accounts.NormalizeDomain(req.Domain)
	if err != nil {
		api.RespondError(c, 400, err.Error())
		return
	}
	v4, v6, err := resolveTrustedDomain(c.Request.Context(), host)
	if err != nil {
		api.RespondError(c, 400, err.Error())
		return
	}
	row := models.TrustedDomain{UserUUID: c.GetString("uuid"), Domain: host, IPv4: v4, IPv6: v6}
	token := rand.Text()
	domainPreviews.Lock()
	defer domainPreviews.Unlock()
	for key, p := range domainPreviews.Rows {
		if !p.Expires.After(time.Now()) {
			delete(domainPreviews.Rows, key)
		}
	}
	if len(domainPreviews.Rows) >= 1024 {
		api.RespondError(c, 429, "Too many pending DNS previews")
		return
	}
	domainPreviews.Rows[token] = domainPreview{Row: row, Expires: time.Now().Add(5 * time.Minute)}
	api.RespondSuccess(c, gin.H{"token": token, "domain": host, "ipv4": v4, "ipv6": v6})
}
func ConfirmTrustedDomain(c *gin.Context) {
	var req struct {
		Token string `json:"token"`
	}
	if c.ShouldBindJSON(&req) != nil {
		api.RespondError(c, 400, "Invalid request")
		return
	}
	domainPreviews.Lock()
	defer domainPreviews.Unlock()
	p, ok := domainPreviews.Rows[req.Token]
	if !ok || p.Row.UserUUID != c.GetString("uuid") || !p.Expires.After(time.Now()) {
		api.RespondError(c, 409, "DNS preview expired; resolve the domain again")
		return
	}
	if err := accounts.SaveTrustedDomain(p.Row); err != nil {
		api.RespondError(c, 500, "Failed to save trusted domain")
		return
	}
	delete(domainPreviews.Rows, req.Token)
	auditlog.Log(c.ClientIP(), p.Row.UserUUID, "confirmed trusted domain: "+p.Row.Domain, "security")
	api.RespondSuccess(c, gin.H{"domain": p.Row.Domain})
}
func RemoveTrustedDomain(c *gin.Context) {
	var req struct {
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&req) != nil {
		api.RespondError(c, 400, "Invalid request")
		return
	}
	host, err := accounts.NormalizeDomain(req.Domain)
	if err != nil {
		api.RespondError(c, 400, err.Error())
		return
	}
	if err := accounts.RemoveTrustedDomain(c.GetString("uuid"), host); err != nil {
		api.RespondError(c, 500, "Failed to remove trusted domain")
		return
	}
	auditlog.Log(c.ClientIP(), c.GetString("uuid"), "removed trusted domain: "+host, "security")
	api.RespondSuccess(c, nil)
}
