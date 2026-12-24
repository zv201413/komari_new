package accounts

import (
	"context"
	"fmt"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"golang.org/x/net/idna"
	"gorm.io/gorm/clause"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

func NormalizeDomain(raw string) (string, error) {
	host, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	host = strings.ToLower(host)
	if err != nil || len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return "", fmt.Errorf("enter a hostname without scheme, port or path")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("invalid hostname")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", fmt.Errorf("invalid hostname")
			}
		}
	}
	return host, nil
}

// Only DNS is consulted; the server never connects to the resolved destination.
func ResolveDomain(ctx context.Context, host string) ([]string, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, nil, fmt.Errorf("DNS resolution failed: %w", err)
	}
	v4, v6 := make([]string, 0), make([]string, 0)
	seen := map[string]bool{}
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip.IP)
		if !ok || ip.Zone != "" {
			continue
		}
		addr = addr.Unmap()
		value := addr.String()
		if seen[value] {
			continue
		}
		seen[value] = true
		if addr.Is4() {
			v4 = append(v4, value)
		} else {
			v6 = append(v6, value)
		}
	}
	if len(v4)+len(v6) == 0 {
		return nil, nil, fmt.Errorf("DNS returned no A or AAAA records")
	}
	if len(v4)+len(v6) > 128 {
		return nil, nil, fmt.Errorf("too many DNS addresses")
	}
	sort.Strings(v4)
	sort.Strings(v6)
	return v4, v6, nil
}

func GetTrustedDomains(owner string) ([]models.TrustedDomain, error) {
	rows := make([]models.TrustedDomain, 0)
	err := dbcore.GetDBInstance().Where("user_uuid = ?", owner).Order("domain").Find(&rows).Error
	return rows, err
}
func SaveTrustedDomain(row models.TrustedDomain) error {
	if _, err := GetUserByUUID(row.UserUUID); err != nil {
		return err
	}
	row.ConfirmedAt = time.Now().UTC()
	return dbcore.GetDBInstance().Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_uuid"}, {Name: "domain"}}, DoUpdates: clause.AssignmentColumns([]string{"ipv4", "ipv6", "confirmed_at"})}).Create(&row).Error
}
func RemoveTrustedDomain(owner, domain string) error {
	return dbcore.GetDBInstance().Where("user_uuid = ? AND domain = ?", owner, domain).Delete(&models.TrustedDomain{}).Error
}
