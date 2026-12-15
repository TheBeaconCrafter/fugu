package services

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRememberLoginIp(t *testing.T) {
	list, isNew := rememberLoginIp(nil, "192.0.2.1")
	assert.True(t, isNew)
	assert.Equal(t, []string{"192.0.2.1"}, list)

	list, isNew = rememberLoginIp([]string{"192.0.2.1", "192.0.2.2"}, "192.0.2.2")
	assert.False(t, isNew)
	assert.Equal(t, []string{"192.0.2.2", "192.0.2.1"}, list)

	var full []string
	for i := 0; i < maxKnownLoginIps; i++ {
		full = append(full, fmt.Sprintf("198.51.100.%d", i))
	}
	list, isNew = rememberLoginIp(full, "203.0.113.1")
	assert.True(t, isNew)
	assert.Len(t, list, maxKnownLoginIps)
	assert.Equal(t, "203.0.113.1", list[0])
	assert.NotContains(t, list, full[len(full)-1], "the oldest IP is dropped")
}

func TestRecordLogin(t *testing.T) {
	db, user := newProfileDb(t)
	ps := &Profile{DB: db}

	steps := []struct {
		name     string
		ip       string
		optIn    bool
		want     bool
		knownLen int
	}{
		{name: "first login is never reported", ip: "192.0.2.1", optIn: true, want: false, knownLen: 1},
		{name: "same IP again", ip: "192.0.2.1", optIn: true, want: false, knownLen: 1},
		{name: "new IP while opted out is recorded silently", ip: "192.0.2.2", optIn: false, want: false, knownLen: 2},
		{name: "known IP after opting in", ip: "192.0.2.2", optIn: true, want: false, knownLen: 2},
		{name: "new IP while opted in", ip: "2001:db8::1", optIn: true, want: true, knownLen: 3},
		{name: "not an IP", ip: "unknown", optIn: true, want: false, knownLen: 3},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			v := s.optIn
			require.NoError(t, ps.Update(user, &models.UserProfileUpdate{Notifications: &models.NotificationPreferencesUpdate{LoginNewIp: &v}}))

			got, err := ps.RecordLogin(user, s.ip)
			require.NoError(t, err)
			assert.Equal(t, s.want, got)

			settings, err := ps.settings(user.ID)
			require.NoError(t, err)
			var known []string
			require.NoError(t, json.Unmarshal([]byte(settings[KnownLoginIpsKey]), &known))
			assert.Len(t, known, s.knownLen)
		})
	}
}

func TestRecordLoginToleratesBrokenList(t *testing.T) {
	db, user := newProfileDb(t)
	ps := &Profile{DB: db}
	require.NoError(t, (&UserSettings{DB: db}).Update(&models.UserSetting{Key: KnownLoginIpsKey, UserID: user.ID, Value: "not json"}))

	got, err := ps.RecordLogin(user, "192.0.2.1")
	require.NoError(t, err)
	assert.False(t, got, "a broken list counts as a first login")
}
