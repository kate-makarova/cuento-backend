package Services

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The monitor names its day files by the server's local date, so ReadHealthData must pick the
// files by local date too, on servers east and west of UTC. It once used UTC midnight and missed
// today's file for hours a day (in New York from 14:00 to 19:00).
func TestReadHealthData_LocalDayFiles(t *testing.T) {
	tests := []struct {
		name       string
		zone       string
		start, end string // local times
		want       []string
	}{
		{"west of UTC, afternoon", "America/New_York", "2026-12-04 16:00:00", "2026-12-04 17:00:00", []string{"2026-12-04 16:30:00"}},
		{"east of UTC, after midnight", "Europe/Moscow", "2026-12-05 00:30:00", "2026-12-05 01:30:00", []string{"2026-12-05 01:00:00"}},
		{"across local midnight", "America/New_York", "2026-12-04 23:30:00", "2026-12-05 00:30:00", []string{"2026-12-04 23:45:00", "2026-12-05 00:15:00"}},
		{"UTC", "UTC", "2026-12-04 16:00:00", "2026-12-04 17:00:00", []string{"2026-12-04 16:30:00"}},
	}
	rows := []string{"2026-12-03 16:30:00", "2026-12-04 16:30:00", "2026-12-04 23:45:00", "2026-12-05 00:15:00", "2026-12-05 01:00:00"}

	local := time.Local
	t.Cleanup(func() { time.Local = local })
	t.Chdir(t.TempDir())
	writeHealthRows(t, rows)

	for _, tt := range tests {
		zone, err := time.LoadLocation(tt.zone)
		if err != nil {
			t.Fatal(err)
		}
		time.Local = zone
		start, _ := time.ParseInLocation("2006-01-02 15:04:05", tt.start, zone)
		end, _ := time.ParseInLocation("2006-01-02 15:04:05", tt.end, zone)

		got := ReadHealthData(start, end).RAM
		if len(got) != len(tt.want) {
			t.Errorf("%s: samples %v, want %v", tt.name, keys(got), tt.want)
			continue
		}
		for _, ts := range tt.want {
			if _, ok := got[ts]; !ok {
				t.Errorf("%s: missing %s, got %v", tt.name, ts, keys(got))
			}
		}
	}
}

// writeHealthRows writes one RAM sample per local timestamp into the day file the monitor would
// have written it to.
func writeHealthRows(t *testing.T, rows []string) {
	t.Helper()
	if err := os.MkdirAll(healthLogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, ts := range rows {
		file := filepath.Join(healthLogDir, "health_"+ts[:10]+".csv")
		if _, err := os.Stat(file); os.IsNotExist(err) {
			if err := os.WriteFile(file, []byte(healthCSVHeader), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, err = fmt.Fprintf(f, "%s,8,3,5,,,,1\n", ts)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
