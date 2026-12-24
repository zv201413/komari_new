package migrations

import (
	"encoding/json"
	"github.com/komari-monitor/komari/database/models"
	appconfig "github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils/sessiontoken"
	"gorm.io/gorm"
)

// Run before current models are migrated: absence of the node column identifies
// old deployments, and copying the old global value preserves existing protection.
func migrateSecurity(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&models.Client{}) && !tx.Migrator().HasColumn(&models.Client{}, "terminal_2fa_required") {
			enabled := false
			if tx.Migrator().HasTable(&appconfig.ConfigItem{}) && !hasLegacyConfigTable(tx) {
				var item appconfig.ConfigItem
				if err := tx.Where("key = ?", "sudo_2fa_required").Find(&item).Error; err != nil {
					return err
				}
				if item.Value != "" {
					if err := json.Unmarshal([]byte(item.Value), &enabled); err != nil {
						return err
					}
				}
			}
			if err := tx.Migrator().AddColumn(&models.Client{}, "Terminal2FARequired"); err != nil {
				return err
			}
			if err := tx.Model(&models.Client{}).Where("1 = 1").UpdateColumn("terminal_2fa_required", enabled).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&models.Session{}) {
			var rows []models.Session
			if err := tx.Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				if !sessiontoken.IsHash(row.Session) {
					if err := tx.Model(&models.Session{}).Where("session = ?", row.Session).UpdateColumn("session", sessiontoken.Hash(row.Session)).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

// RunSecurity executes after the startup upgrade backup, before AutoMigrate.
func RunSecurity(ctx Context) error { return migrateSecurity(ctx.DB) }
