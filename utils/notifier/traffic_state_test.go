package notifier

import (
	"github.com/komari-monitor/komari/database/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
	"time"
)

func TestDeliveredTrafficAlertSurvivesRestartAndReset(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	if err := db.AutoMigrate(&models.Client{}); err != nil {
		t.Fatal(err)
	}
	c := models.Client{UUID: "alert-node", Token: "alert-node", TrafficLimit: 1000, TrafficLimitType: "sum"}
	db.Create(&c)
	if err := persistTrafficAlert(db, c, 85); err != nil {
		t.Fatal(err)
	}
	trafficCache.Flush()
	if err := restoreTrafficAlerts(db, time.Now()); err != nil {
		t.Fatal(err)
	}
	if step, _ := trafficCache.Get("traffic:" + c.UUID); step != 85 {
		t.Fatal("delivered marker lost on restart")
	}
	if err := persistTrafficAlert(db, c, 0); err != nil {
		t.Fatal(err)
	}
	restoreTrafficAlerts(db, time.Now())
	if _, ok := trafficCache.Get("traffic:" + c.UUID); ok {
		t.Fatal("reset marker restored")
	}
	persistTrafficAlert(db, c, 90)
	db.Model(&models.Client{}).Where("uuid = ?", c.UUID).UpdateColumn("traffic_limit", 2000)
	restoreTrafficAlerts(db, time.Now())
	if _, ok := trafficCache.Get("traffic:" + c.UUID); ok {
		t.Fatal("marker for old quota restored")
	}
}
