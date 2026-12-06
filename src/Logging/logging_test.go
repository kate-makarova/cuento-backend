package Logging

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These tests swap the package's clock and output, so none of them runs in parallel.

func captureOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	setOutput(buf)
	t.Cleanup(func() { setOutput(os.Stderr) })
	return buf
}

func fixClock(t *testing.T, at time.Time) {
	t.Helper()
	now = func() time.Time { return at }
	t.Cleanup(func() { now = time.Now })
}

func decodeLines(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line is not JSON: %q: %v", line, err)
		}
		entries = append(entries, e)
	}
	return entries
}

func thisLine() int {
	_, _, line, _ := runtime.Caller(1)
	return line
}

func TestErrorf_WritesAllFields(t *testing.T) {
	buf := captureOutput(t)
	fixClock(t, time.Date(2026, 12, 5, 14, 3, 22, 123_000_000, time.Local))

	line := thisLine() + 1
	Errorf("f12", "loading topic %d: %s", 7, "timeout")

	entries := decodeLines(t, buf.String())
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	e := entries[0]
	want := map[string]any{
		"date":     "2026-12-05",
		"time":     "14:03:22.123",
		"level":    "error",
		"instance": "f12",
		"message":  "loading topic 7: timeout",
		"file":     "src/Logging/logging_test.go:" + strconv.Itoa(line),
		"function": "Logging.TestErrorf_WritesAllFields",
	}
	for key, value := range want {
		if e[key] != value {
			t.Errorf("%s = %v, want %v", key, e[key], value)
		}
	}
	trace, _ := e["trace"].(string)
	if !strings.HasPrefix(trace, "Logging.TestErrorf_WritesAllFields (src/Logging/logging_test.go:"+strconv.Itoa(line)+")") {
		t.Errorf("trace does not start at the caller:\n%s", trace)
	}
	if strings.Contains(trace, "Logging.logf") || strings.Contains(trace, "Logging.Errorf") {
		t.Errorf("trace includes the logging functions themselves:\n%s", trace)
	}
}

func TestInfofAndWarnf_OmitEmptyOptionalFields(t *testing.T) {
	tests := []struct {
		name  string
		log   func()
		level string
	}{
		{"info", func() { Infof("", "server starting") }, LevelInfo},
		{"warn", func() { Warnf("", "server starting") }, LevelWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := captureOutput(t)
			tt.log()
			raw := buf.String()
			for _, key := range []string{"instance", "user_id", "user_roles", "code", "trace"} {
				if strings.Contains(raw, `"`+key+`"`) {
					t.Errorf("empty %s was written: %s", key, raw)
				}
			}
			e := decodeLines(t, raw)[0]
			if e["level"] != tt.level || e["message"] != "server starting" {
				t.Errorf("got %v", e)
			}
		})
	}
}

func logThroughHelper() { ErrorfDepth(1, "", "from helper") }

func TestErrorfDepth_AttributesEntryToHelpersCaller(t *testing.T) {
	buf := captureOutput(t)

	line := thisLine() + 1
	logThroughHelper()

	e := decodeLines(t, buf.String())[0]
	if e["file"] != "src/Logging/logging_test.go:"+strconv.Itoa(line) {
		t.Errorf("file = %v, want the line calling the helper (%d)", e["file"], line)
	}
	if e["function"] != "Logging.TestErrorfDepth_AttributesEntryToHelpersCaller" {
		t.Errorf("function = %v", e["function"])
	}
}

func TestStdLogWriter_WritesWarnEntryAtCaller(t *testing.T) {
	buf := captureOutput(t)
	logger := log.New(stdLogWriter{}, "", 0)

	line := thisLine() + 1
	logger.Printf("library says %s", "hi")

	e := decodeLines(t, buf.String())[0]
	if e["level"] != "warn" || e["message"] != "library says hi" {
		t.Errorf("got %v", e)
	}
	if e["file"] != "src/Logging/logging_test.go:"+strconv.Itoa(line) {
		t.Errorf("file = %v, want line %d", e["file"], line)
	}
}

var panicLine int

func panicking() {
	panicLine = thisLine() + 1
	panic("kaboom")
}

func TestPanicSite_PointsAtPanickingFunction(t *testing.T) {
	var file, function, trace string
	func() {
		defer func() {
			recover()
			file, function, trace = PanicSite()
		}()
		panicking()
	}()

	if file != "src/Logging/logging_test.go:"+strconv.Itoa(panicLine) {
		t.Errorf("file = %q, want line %d", file, panicLine)
	}
	if function != "Logging.panicking" {
		t.Errorf("function = %q", function)
	}
	if !strings.HasPrefix(trace, "Logging.panicking (") || strings.Contains(trace, "runtime.") {
		t.Errorf("trace = %q", trace)
	}
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestDailyFile_StartsNewFileWhenDateChanges(t *testing.T) {
	dir := t.TempDir()
	d := &dailyFile{dir: dir}
	clock := time.Date(2026, 12, 5, 23, 59, 59, 0, time.Local)
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })

	if _, err := d.Write([]byte("late\n")); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * time.Second)
	if _, err := d.Write([]byte("early\n")); err != nil {
		t.Fatal(err)
	}

	got := listFiles(t, dir)
	want := []string{"app_2026-12-05.log", "app_2026-12-06.log"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files = %v, want %v", got, want)
	}
	for name, content := range map[string]string{want[0]: "late\n", want[1]: "early\n"} {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		if string(raw) != content {
			t.Errorf("%s = %q, want %q", name, raw, content)
		}
	}
}

func TestDailyFile_AppendsToTodaysFileAfterRestart(t *testing.T) {
	dir := t.TempDir()
	fixClock(t, time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local))

	for _, line := range []string{"before restart\n", "after restart\n"} {
		d := &dailyFile{dir: dir} // a fresh writer, as after a restart
		if _, err := d.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		d.file.Close()
	}

	raw, _ := os.ReadFile(filepath.Join(dir, "app_2026-12-05.log"))
	if string(raw) != "before restart\nafter restart\n" {
		t.Errorf("file = %q", raw)
	}
}

func TestInit_CreatesMissingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs", "app")
	t.Cleanup(func() { setOutput(os.Stderr); log.SetOutput(os.Stderr) })

	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	Infof("", "hello")

	if files := listFiles(t, dir); len(files) != 1 || !strings.HasPrefix(files[0], "app_") {
		t.Errorf("files = %v", files)
	}
}

func TestRetentionCutoff_IsTwoCalendarMonthsBack(t *testing.T) {
	t.Parallel()
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.Local) }
	tests := []struct {
		name  string
		today time.Time
		want  time.Time
	}{
		{"ordinary day", day(2026, 12, 5).Add(15 * time.Hour), day(2026, 10, 5)},
		{"month end to month end", day(2026, 12, 31), day(2026, 10, 31)},
		{"into a shorter month", day(2026, 4, 30), day(2026, 2, 28)},
		{"into a leap February", day(2028, 4, 30), day(2028, 2, 29)},
		{"across the new year", day(2027, 1, 15), day(2026, 11, 15)},
		{"31st into a 30-day month", day(2026, 8, 31), day(2026, 6, 30)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := retentionCutoff(tt.today); !got.Equal(tt.want) {
				t.Errorf("retentionCutoff(%s) = %s, want %s", tt.today.Format("2006-01-02"), got.Format("2006-01-02"), tt.want.Format("2006-01-02"))
			}
		})
	}
}

func TestPruneOldFiles_DeletesOnlyDatedLogsBeforeCutoff(t *testing.T) {
	captureOutput(t)
	dir := t.TempDir()
	for _, name := range []string{
		"app_2026-10-04.log", // one day before the cutoff: deleted
		"app_2026-10-05.log", // exactly two months old: kept
		"app_2026-12-05.log",
		"app_garbage.log",
		"app_2026-13-01.log",
		"health_2020-01-01.csv",
		"notes.txt",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "app_2020-01-01.log"), 0755); err != nil {
		t.Fatal(err)
	}

	pruneOldFiles(dir, time.Date(2026, 12, 5, 0, 0, 1, 0, time.Local))

	got := strings.Join(listFiles(t, dir), ",")
	want := "app_2020-01-01.log,app_2026-10-05.log,app_2026-12-05.log,app_2026-13-01.log,app_garbage.log,health_2020-01-01.csv,notes.txt"
	if got != want {
		t.Errorf("files = %s\nwant    %s", got, want)
	}
}
