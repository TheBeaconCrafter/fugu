package config

import (
	"errors"
	"reflect"
	"testing"

	"github.com/spf13/viper"
)

func TestSettingsSchemaIsConsistent(t *testing.T) {
	groups := map[string]bool{}
	for _, g := range SettingGroups() {
		if groups[g.Key] {
			t.Errorf("duplicate group %s", g.Key)
		}
		groups[g.Key] = true
	}

	used := map[string]bool{}
	keys := map[string]bool{}
	for _, d := range Settings() {
		if keys[d.Key] {
			t.Errorf("duplicate setting %s", d.Key)
		}
		keys[d.Key] = true
		if !groups[d.Group] {
			t.Errorf("%s: unknown group %s", d.Key, d.Group)
		}
		used[d.Group] = true
		if d.Description == "" {
			t.Errorf("%s: missing description", d.Key)
		}
		if _, ok := defaults[d.Key]; !ok {
			t.Errorf("%s: no default registered", d.Key)
		}
		if d.Default() != nil {
			if _, err := d.Normalize(d.Default()); err != nil {
				t.Errorf("%s: default %v does not validate: %s", d.Key, d.Default(), err)
			}
		}
		if LookupSetting(d.Key) != d {
			t.Errorf("%s: lookup returned another definition", d.Key)
		}
	}
	for g := range groups {
		if !used[g] {
			t.Errorf("group %s has no settings", g)
		}
	}
	if LookupSetting("panel.sessionKey") != nil || LookupSetting("panel.token") != nil {
		t.Errorf("internal secrets must not be editable")
	}
	for _, k := range []string{EmailPassword.Key(), EmailKey.Key()} {
		if !LookupSetting(k).Secret {
			t.Errorf("%s must be secret", k)
		}
	}
}

func TestSettingNormalize(t *testing.T) {
	tests := []struct {
		key     string
		in      interface{}
		want    interface{}
		wantErr bool
	}{
		{key: DefaultLocale.Key(), in: "de_DE", want: "de_DE"},
		{key: DefaultLocale.Key(), in: " es_419 ", want: "es_419"},
		{key: DefaultLocale.Key(), in: "", want: ""},
		{key: DefaultLocale.Key(), in: "german", wantErr: true},
		{key: DefaultLocale.Key(), in: "de-DE", wantErr: true},
		{key: DefaultLocale.Key(), in: 12, wantErr: true},

		{key: PasswordMinLength.Key(), in: float64(12), want: 12},
		{key: PasswordMinLength.Key(), in: "10", want: 10},
		{key: PasswordMinLength.Key(), in: float64(7), wantErr: true},
		{key: PasswordMinLength.Key(), in: float64(73), wantErr: true},
		{key: PasswordMinLength.Key(), in: 9.5, wantErr: true},
		{key: PasswordMinLength.Key(), in: true, wantErr: true},
		{key: PasswordMinLength.Key(), in: "ten", wantErr: true},

		{key: PasswordComplexity.Key(), in: "strong", want: "strong"},
		{key: PasswordComplexity.Key(), in: "extreme", wantErr: true},

		{key: SessionLifetimeMinutes.Key(), in: float64(15), want: 15},
		{key: SessionLifetimeMinutes.Key(), in: float64(14), wantErr: true},
		{key: SessionLifetimeMinutes.Key(), in: float64(43201), wantErr: true},

		{key: EnforceAdminTwoFactor.Key(), in: true, want: true},
		{key: EnforceAdminTwoFactor.Key(), in: "false", want: false},
		{key: EnforceAdminTwoFactor.Key(), in: "maybe", wantErr: true},

		{key: LoginRateLimit.Key(), in: float64(0), want: 0},
		{key: LoginRateLimit.Key(), in: float64(-1), wantErr: true},

		{key: LockoutAttempts.Key(), in: float64(5), want: 5},
		{key: LockoutAttempts.Key(), in: float64(-1), wantErr: true},
		{key: LockoutMinutes.Key(), in: float64(0), wantErr: true},
		{key: LockoutMinutes.Key(), in: float64(30), want: 30},
		{key: AuditRetentionDays.Key(), in: float64(0), want: 0},
		{key: AuditRetentionDays.Key(), in: float64(36501), wantErr: true},

		{key: AllowedServerTypes.Key(), in: []interface{}{"minecraft-java", " minecraft-java", "srcds", ""}, want: []string{"minecraft-java", "srcds"}},
		{key: AllowedServerTypes.Key(), in: nil, want: []string{}},
		{key: AllowedServerTypes.Key(), in: []interface{}{"bad type"}, wantErr: true},
		{key: AllowedServerTypes.Key(), in: []interface{}{1}, wantErr: true},
		{key: AllowedServerTypes.Key(), in: "minecraft-java", wantErr: true},

		{key: MaxBackupsPerServer.Key(), in: float64(3), want: 3},

		{key: AllowUserAvatars.Key(), in: false, want: false},

		//legacy settings keep the permissive upstream casting
		{key: CompanyName.Key(), in: 42, want: "42"},
		{key: RegistrationEnabled.Key(), in: "nope", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			got, err := LookupSetting(tt.key).Normalize(tt.in)
			if tt.wantErr {
				var se *SettingError
				if !errors.As(err, &se) || se.Key != tt.key {
					t.Fatalf("expected SettingError for %v, got %v (%v)", tt.in, err, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %v: %s", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

// resetSettings puts the given settings back to their defaults after the test.
func resetSettings(t *testing.T, keys ...string) {
	t.Cleanup(func() {
		for _, k := range keys {
			viper.Set(k, nil)
		}
	})
}

func TestApplySettingsIsAllOrNothing(t *testing.T) {
	resetSettings(t, PasswordMinLength.Key(), SessionLifetimeMinutes.Key(), AllowedServerTypes.Key())

	err := ApplySettings(map[string]interface{}{
		PasswordMinLength.Key():      float64(12),
		SessionLifetimeMinutes.Key(): float64(1),
	}, false)
	if err == nil {
		t.Fatalf("expected an error")
	}
	if PasswordMinLength.Value() != 8 {
		t.Fatalf("a rejected batch must not change other settings, got %d", PasswordMinLength.Value())
	}

	err = ApplySettings(map[string]interface{}{
		PasswordMinLength.Key():  float64(12),
		AllowedServerTypes.Key(): []interface{}{"srcds"},
		"not.a.setting":          "ignored",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if PasswordMinLength.Value() != 12 {
		t.Fatalf("got %d", PasswordMinLength.Value())
	}
	if got := AllowedServerTypes.Value(); !reflect.DeepEqual(got, []string{"srcds"}) {
		t.Fatalf("got %v", got)
	}
	if viper.Get("not.a.setting") != nil {
		t.Fatalf("unknown keys must be ignored")
	}
}

func TestSettingHasValue(t *testing.T) {
	resetSettings(t, EmailPassword.Key())
	d := LookupSetting(EmailPassword.Key())
	if d.HasValue() {
		t.Fatalf("empty secret reported as set")
	}
	if err := d.Set("hunter2", false); err != nil {
		t.Fatal(err)
	}
	if !d.HasValue() {
		t.Fatalf("set secret reported as empty")
	}
}
