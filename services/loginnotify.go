package services

import (
	"encoding/json"
	"net"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// KnownLoginIpsKey is the user setting with the client IPs a user recently logged in from, newest first.
const KnownLoginIpsKey = internalSettingPrefix + "knownLoginIps"

// maxKnownLoginIps keeps the list well inside the 4000 characters a user setting can hold.
const maxKnownLoginIps = 20

// rememberLoginIp moves ip to the front of known and reports whether it was not known before.
func rememberLoginIp(known []string, ip string) ([]string, bool) {
	result := []string{ip}
	isNew := true
	for _, v := range known {
		if v == ip {
			isNew = false
			continue
		}
		if len(result) < maxKnownLoginIps {
			result = append(result, v)
		}
	}
	return result, isNew
}

// RecordLogin remembers the client IP of a login and reports whether the user should be emailed about a
// login from a new IP: the IP is new, the user logged in before (the very first login is not reported)
// and the user turned on the loginNewIp notification. IPs are recorded even when the notification is off,
// so turning it on later does not report every known IP once.
func (ps *Profile) RecordLogin(user *models.User, ip string) (bool, error) {
	if net.ParseIP(ip) == nil {
		return false, nil
	}

	settings, err := ps.settings(user.ID)
	if err != nil {
		return false, err
	}

	var known []string
	if raw, ok := settings[KnownLoginIpsKey]; ok {
		//a broken value is treated as an empty list rather than locking the user out
		_ = json.Unmarshal([]byte(raw), &known)
	}

	updated, isNew := rememberLoginIp(known, ip)
	if !isNew && len(known) > 0 && known[0] == ip {
		//nothing changed, skip the write
		return false, nil
	}

	data, err := json.Marshal(updated)
	if err != nil {
		return false, err
	}
	uss := &UserSettings{DB: ps.DB}
	if err = uss.Update(&models.UserSetting{Key: KnownLoginIpsKey, UserID: user.ID, Value: string(data)}); err != nil {
		return false, err
	}

	if !isNew || len(known) == 0 {
		return false, nil
	}
	notify, _ := normalizeBool(settings[ProfileKeyNotifyLoginNewIp])
	return notify == "true", nil
}

// NotifyLoginFromNewIp records the login and sends the loginNewIp email when RecordLogin asks for it.
// Failures are logged, they never fail the login.
func NotifyLoginFromNewIp(ps *Profile, user *models.User, ip string) {
	notify, err := ps.RecordLogin(user, ip)
	if err != nil {
		logging.Error.Printf("Error recording login IP: %s", err)
		return
	}
	if !notify {
		return
	}
	err = GetEmailService().SendEmail(user.Email, "loginNewIp", map[string]interface{}{
		"IP":   ip,
		"TIME": time.Now().UTC().Format(time.RFC1123),
	}, true)
	if err != nil {
		logging.Error.Printf("Error sending email: %s", err)
	}
}
