package Services

import (
	"testing"
	"time"
)

func TestBackupDue(t *testing.T) {
	t.Parallel()
	at := func(s string) *time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	cases := []struct {
		name      string
		frequency string
		lastRun   *time.Time
		now       string
		want      bool
	}{
		{"never ran", "weekly", nil, "2026-12-09T10:00:00Z", true},
		{"daily, 23h later", "daily", at("2026-12-08T11:00:00Z"), "2026-12-09T10:00:00Z", false},
		{"daily, 24h later", "daily", at("2026-12-08T10:00:00Z"), "2026-12-09T10:00:00Z", true},
		{"empty frequency is daily", "", at("2026-12-08T10:00:00Z"), "2026-12-09T10:00:00Z", true},
		{"unknown frequency is daily", "hourly", at("2026-12-09T09:00:00Z"), "2026-12-09T10:00:00Z", false},
		{"weekly, 6 days later", "weekly", at("2026-12-03T10:00:00Z"), "2026-12-09T10:00:00Z", false},
		{"weekly, 7 days later", "weekly", at("2026-12-02T10:00:00Z"), "2026-12-09T10:00:00Z", true},
		{"monthly, same month", "monthly", at("2026-12-01T00:00:00Z"), "2026-12-31T23:00:00Z", false},
		{"monthly, next month", "monthly", at("2026-11-30T23:00:00Z"), "2026-12-01T00:00:00Z", true},
		{"monthly, december to january", "monthly", at("2026-12-31T23:00:00Z"), "2027-01-01T00:00:00Z", true},
		{"monthly, earlier month of a later year", "monthly", at("2026-12-15T00:00:00Z"), "2027-01-15T00:00:00Z", true},
		{"monthly, compared in UTC", "monthly", at("2026-12-31T23:30:00-03:00"), "2027-01-01T10:00:00Z", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BackupDue(tc.frequency, tc.lastRun, *at(tc.now)); got != tc.want {
				t.Errorf("BackupDue(%q, %v, %s) = %v, want %v", tc.frequency, tc.lastRun, tc.now, got, tc.want)
			}
		})
	}
}

func TestGDriveCredentials_Complete(t *testing.T) {
	t.Parallel()
	full := GDriveCredentials{ClientID: "id", ClientSecret: "secret", RefreshToken: "token"}
	cases := []struct {
		name  string
		creds GDriveCredentials
		want  bool
	}{
		{"all set", full, true},
		{"folder is optional", GDriveCredentials{ClientID: "id", ClientSecret: "secret", RefreshToken: "token", FolderID: "f"}, true},
		{"no client id", GDriveCredentials{ClientSecret: "secret", RefreshToken: "token"}, false},
		{"no secret", GDriveCredentials{ClientID: "id", RefreshToken: "token"}, false},
		{"no refresh token", GDriveCredentials{ClientID: "id", ClientSecret: "secret"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.creds.Complete(); got != tc.want {
				t.Errorf("Complete() = %v, want %v", got, tc.want)
			}
		})
	}
}
