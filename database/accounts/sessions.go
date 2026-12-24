package accounts

import (
	"errors"
	"fmt"
	"github.com/komari-monitor/komari/utils/sessiontoken"
	"gorm.io/gorm"
	"net"
	"strings"
	"time"

	"github.com/komari-monitor/komari/database/dbcore"
	"github.com/komari-monitor/komari/database/models"
	messageevent "github.com/komari-monitor/komari/database/models/messageEvent"
	"github.com/komari-monitor/komari/internal/config"
	"github.com/komari-monitor/komari/utils"
	"github.com/komari-monitor/komari/utils/geoip"
	"github.com/komari-monitor/komari/utils/messageSender"
)

// GetAllSessions 获取所有会话
func GetAllSessions() (sessions []models.Session, err error) {
	db := dbcore.GetDBInstance()
	err = db.Find(&sessions).Error
	if err != nil {
		return nil, err
	}
	return sessions, nil
}

// CreateSession 创建新会话
func CreateSession(uuid string, expires int, userAgent, ip, login_method string) (string, error) {
	db := dbcore.GetDBInstance()
	session := utils.GenerateRandomString(32)

	sessionRecord := models.Session{
		UUID:         uuid,
		Session:      sessiontoken.Hash(session),
		Expires:      time.Now().UTC().Add(time.Duration(expires) * time.Second),
		UserAgent:    userAgent,
		Ip:           ip,
		LoginMethod:  login_method,
		LatestOnline: time.Now().UTC(),
	}
	go func() {
		LoginNotification, _ := config.GetAs[bool](config.LoginNotificationKey, false)
		if LoginNotification {
			ipAddr := net.ParseIP(ip)
			ipinfo, _ := geoip.GetGeoInfo(ipAddr)
			loc := "unknown"
			if ipinfo != nil && ipinfo.Name != "" {
				loc = ipinfo.Name
			}
			messageSender.SendEvent(models.EventMessage{
				Event: messageevent.Login,
				Clients: []models.Client{
					{
						Name:   "Dashboard",
						IPv4:   ip,
						Region: loc,
						OS:     userAgent,
					},
				},
				Time:    time.Now().UTC(),
				Message: fmt.Sprintf("Method: %s", login_method),
				Emoji:   "🔑",
			})
		}
	}()

	err := db.Create(&sessionRecord).Error
	if err != nil {
		return "", err
	}
	return session, nil
}

// GetSession 根据会话 ID 获取 UUID
func GetSession(raw string) (string, error) {
	rec, err := lookupSession(raw)
	if err != nil {
		return "", err
	}
	return rec.UUID, nil
}

func GetUserBySession(raw string) (models.User, error) {
	rec, err := lookupSession(raw)
	if err != nil {
		return models.User{}, err
	}
	return GetUserByUUID(rec.UUID)
}

// DeleteSession 删除指定会话
func DeleteSession(raw string) error {
	if raw == "" {
		return nil
	}
	return dbcore.GetDBInstance().Where("session = ?", sessiontoken.Hash(raw)).Delete(&models.Session{}).Error
}

func DeleteAllSessions() error {
	db := dbcore.GetDBInstance()
	result := db.Where("1 = 1").Delete(&models.Session{})
	if result.Error != nil {
		return result.Error
	}
	return nil
}

func UpdateLatest(session, useragent, ip string) error {
	db := dbcore.GetDBInstance()
	return db.Model(&models.Session{}).Where("session = ?", sessiontoken.Hash(session)).Updates(map[string]interface{}{
		"latest_online":     time.Now().UTC(),
		"latest_user_agent": useragent,
		"latest_ip":         ip,
	}).Error
}

func RemoveExpiredSessions() error {
	db := dbcore.GetDBInstance()
	result := db.Where("expires < ?", time.Now().UTC()).Delete(&models.Session{})
	if result.Error != nil {
		return result.Error
	}
	return nil
}

func HashSessionToken(raw string) string { return sessiontoken.Hash(raw) }
func SessionPublicID(raw string) string  { return sessiontoken.PublicID(sessiontoken.Hash(raw)) }

func lookupSession(raw string) (models.Session, error) {
	if raw == "" || strings.HasPrefix(raw, "sha256:") || strings.HasPrefix(raw, "sess_") {
		return models.Session{}, gorm.ErrRecordNotFound
	}
	db := dbcore.GetDBInstance()
	var rec models.Session
	err := db.Where("session = ?", sessiontoken.Hash(raw)).First(&rec).Error
	if err == gorm.ErrRecordNotFound {
		// Upgrade compatibility for old rows; never accept a stored hash as a cookie.
		err = db.Where("session = ?", raw).First(&rec).Error
		if err == nil {
			err = db.Model(&models.Session{}).Where("session = ?", raw).UpdateColumn("session", sessiontoken.Hash(raw)).Error
			rec.Session = sessiontoken.Hash(raw)
		}
	}
	if err != nil {
		return models.Session{}, err
	}
	if !rec.Expires.After(time.Now()) {
		_ = DeleteSession(raw)
		return models.Session{}, errors.New("session expired")
	}
	return rec, nil
}

func GetAllSessionInfos() ([]models.Session, error) {
	rows, err := GetAllSessions()
	for i := range rows {
		rows[i].Session = sessiontoken.PublicID(rows[i].Session)
	}
	return rows, err
}
func DeleteSessionByIdentifier(id string) error {
	if !strings.HasPrefix(id, "sess_") {
		return DeleteSession(id)
	}
	db := dbcore.GetDBInstance()
	var rows []models.Session
	if err := db.Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if sessiontoken.PublicID(row.Session) == id {
			return db.Where("session = ?", row.Session).Delete(&models.Session{}).Error
		}
	}
	return nil
}
