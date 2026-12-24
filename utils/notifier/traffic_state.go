package notifier

import (
	"encoding/json"
	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	"gorm.io/gorm"
	"sync"
	"time"
)

var trafficAlertMu sync.Mutex

type trafficAlertState struct {
	Step      int       `json:"step"`
	Limit     int64     `json:"limit"`
	Type      string    `json:"type"`
	ExpiresAt time.Time `json:"expires_at"`
}

func RestoreTrafficAlerts() error {
	trafficAlertMu.Lock()
	defer trafficAlertMu.Unlock()
	return restoreTrafficAlerts(dbcore.GetDBInstance(), time.Now())
}
func restoreTrafficAlerts(db *gorm.DB, now time.Time) error {
	var rows []models.Client
	if err := db.Select("uuid", "traffic_limit", "traffic_limit_type", "traffic_alert_state").Find(&rows).Error; err != nil {
		return err
	}
	trafficCache.Flush()
	for _, c := range rows {
		var state trafficAlertState
		if json.Unmarshal([]byte(c.TrafficAlertState), &state) == nil && state.Step > 0 && state.Limit == c.TrafficLimit && state.Type == c.TrafficLimitType && state.ExpiresAt.After(now) {
			trafficCache.Set("traffic:"+c.UUID, state.Step, state.ExpiresAt.Sub(now))
		}
	}
	return nil
}
func persistTrafficAlert(db *gorm.DB, c models.Client, step int) error {
	value := ""
	if step > 0 {
		b, err := json.Marshal(trafficAlertState{Step: step, Limit: c.TrafficLimit, Type: c.TrafficLimitType, ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
		if err != nil {
			return err
		}
		value = string(b)
	}
	return db.Model(&models.Client{}).Where("uuid = ?", c.UUID).UpdateColumn("traffic_alert_state", value).Error
}
