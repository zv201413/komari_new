package migrations

import (
	"github.com/komari-monitor/komari/database/models"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils/sessiontoken"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
	"time"
)

func TestSecurityMigrationPreservesExistingProtection(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	if err := db.Exec("CREATE TABLE clients (uuid TEXT PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	db.Exec("INSERT INTO clients(uuid) VALUES ('old')")
	if err := db.AutoMigrate(&config.ConfigItem{}, &models.Session{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&config.ConfigItem{Key: "sudo_2fa_required", Value: "true"})
	db.Create(&models.Session{Session: "legacy-secret", UUID: "owner", Expires: time.Now().Add(time.Hour)})
	for i := 0; i < 2; i++ {
		if err := migrateSecurity(db); err != nil {
			t.Fatal(err)
		}
	}
	var required bool
	db.Raw("SELECT terminal_2fa_required FROM clients WHERE uuid='old'").Scan(&required)
	if !required {
		t.Fatal("old protection was lost")
	}
	var row models.Session
	db.First(&row)
	if row.Session != sessiontoken.Hash("legacy-secret") {
		t.Fatal("legacy token was not hashed")
	}
	db.Exec("INSERT INTO clients(uuid) VALUES ('new')")
	db.Raw("SELECT terminal_2fa_required FROM clients WHERE uuid='new'").Scan(&required)
	if required {
		t.Fatal("new nodes must default to disabled")
	}
}
