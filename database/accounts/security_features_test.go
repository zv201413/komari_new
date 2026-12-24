package accounts

import (
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"strings"
	"testing"
	"time"
)

func TestHashedSessionLookupAndPublicRevocation(t *testing.T) {
	setupUser(t, "hash-session-owner")
	raw, err := CreateSession("hash-session-owner", 3600, "test", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	var row models.Session
	if err := dbcore.GetDBInstance().Where("uuid = ?", "hash-session-owner").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Session == raw || !strings.HasPrefix(row.Session, "sha256:") {
		t.Fatal("raw token was stored")
	}
	if actor, err := GetSession(raw); err != nil || actor != "hash-session-owner" {
		t.Fatalf("valid cookie rejected: %v", err)
	}
	if _, err := GetSession(row.Session); err == nil {
		t.Fatal("stored hash was accepted as a cookie")
	}
	rows, err := GetAllSessionInfos()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range rows {
		if s.UUID == "hash-session-owner" && s.Session != SessionPublicID(raw) {
			t.Fatal("session list leaked a token")
		}
	}
	if err := DeleteSessionByIdentifier(SessionPublicID(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := GetSession(raw); err == nil {
		t.Fatal("revoked session still works")
	}
	dbcore.GetDBInstance().Create(&models.Session{Session: HashSessionToken("expired"), UUID: "hash-session-owner", Expires: time.Now().Add(-time.Hour)})
	if _, err := GetUserBySession("expired"); err == nil {
		t.Fatal("expired OAuth binding session accepted")
	}
}
func TestTrustedDomainSourcesAndNormalization(t *testing.T) {
	setupUser(t, "domain-owner", "203.0.113.10")
	setupUser(t, "other-domain-owner")
	for _, host := range []string{"one.example.com", "two.example.com"} {
		if err := SaveTrustedDomain(models.TrustedDomain{UserUUID: "domain-owner", Domain: host, IPv4: models.StringArray{"203.0.113.10"}, IPv6: models.StringArray{"2001:db8::10"}}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := IsTrustedIP("domain-owner", "2001:0db8:0:0:0:0:0:10"); err != nil || !ok {
		t.Fatal("equivalent IPv6 not trusted")
	}
	if ok, _ := IsTrustedIP("other-domain-owner", "2001:db8::10"); ok {
		t.Fatal("cross-user trust leaked")
	}
	RemoveTrustedDomain("domain-owner", "one.example.com")
	if ok, _ := IsTrustedIP("domain-owner", "2001:db8::10"); !ok {
		t.Fatal("overlapping domain source was removed")
	}
	RemoveTrustedDomain("domain-owner", "two.example.com")
	if ok, _ := IsTrustedIP("domain-owner", "2001:db8::10"); ok {
		t.Fatal("deleted domain still trusted")
	}
	if ok, _ := IsTrustedIP("domain-owner", "203.0.113.10"); !ok {
		t.Fatal("manual source was removed")
	}
	for _, bad := range []string{"https://node.example.com", "node.example.com:443", "node.example.com/path", "203.0.113.10", "x..com", "-x.example.com"} {
		if _, err := NormalizeDomain(bad); err == nil {
			t.Fatalf("invalid hostname accepted: %s", bad)
		}
	}
	if host, err := NormalizeDomain(" NODE.Example.Com. "); err != nil || host != "node.example.com" {
		t.Fatalf("normalization: %q %v", host, err)
	}
}
