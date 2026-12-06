package Logging

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultDir     = "logs/app"
	filePrefix     = "app_"
	fileSuffix     = ".log"
	dayFormat      = "2006-01-02"
	retainedMonths = 2
)

// Init sends every log line, including the standard log package's, to a file per day in dir.
func Init(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating log directory %s: %w", dir, err)
	}
	setOutput(&dailyFile{dir: dir})
	log.SetFlags(0)
	log.SetOutput(stdLogWriter{})
	return nil
}

// dailyFile writes to dir/app_YYYY-MM-DD.log for the current local date. The date is checked
// on every write, so a line is never put in the wrong day's file however late a timer fires.
type dailyFile struct {
	dir  string
	mu   sync.Mutex
	day  string
	file *os.File
}

func (d *dailyFile) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	day := now().Format(dayFormat)
	if day != d.day || d.file == nil {
		if err := d.open(day); err != nil {
			return 0, err
		}
	}
	return d.file.Write(p)
}

func (d *dailyFile) open(day string) error {
	f, err := os.OpenFile(filepath.Join(d.dir, filePrefix+day+fileSuffix), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0640)
	if err != nil {
		return fmt.Errorf("opening log file for %s: %w", day, err)
	}
	if d.file != nil {
		_ = d.file.Close() // the old day's file; every write to it has already returned
	}
	d.file, d.day = f, day
	return nil
}

// StartRetention deletes dir's log files older than two months now and after every local
// midnight, in the background, for as long as the process runs.
func StartRetention(dir string) {
	go runRetention(dir)
}

func runRetention(dir string) {
	for {
		pruneOldFiles(dir, now())
		t := now()
		nextMidnight := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		time.Sleep(nextMidnight.Sub(t))
	}
}

// pruneOldFiles deletes the app_YYYY-MM-DD.log files in dir dated before retentionCutoff(today).
// Other files are left alone.
func pruneOldFiles(dir string, today time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		Errorf("", "log retention: reading %s: %v", dir, err)
		return
	}
	cutoff := retentionCutoff(today)
	deleted := 0
	for _, entry := range entries {
		day, ok := fileDay(entry.Name(), today.Location())
		if !ok || entry.IsDir() || !day.Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			Errorf("", "log retention: deleting %s: %v", entry.Name(), err)
			continue
		}
		deleted++
	}
	if deleted > 0 {
		Infof("", "log retention: deleted %d file(s) dated before %s", deleted, cutoff.Format(dayFormat))
	}
}

// retentionCutoff is the date two calendar months before today. When that month is shorter,
// it is the month's last day (30 April → 28 or 29 February), not a day in the next month.
func retentionCutoff(today time.Time) time.Time {
	firstOfMonth := time.Date(today.Year(), today.Month()-retainedMonths, 1, 0, 0, 0, 0, today.Location())
	lastDay := firstOfMonth.AddDate(0, 1, -1).Day()
	return firstOfMonth.AddDate(0, 0, min(today.Day(), lastDay)-1)
}

func fileDay(name string, loc *time.Location) (time.Time, bool) {
	if !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, fileSuffix) {
		return time.Time{}, false
	}
	day, err := time.ParseInLocation(dayFormat, strings.TrimSuffix(strings.TrimPrefix(name, filePrefix), fileSuffix), loc)
	return day, err == nil
}

// stdLogWriter turns lines from the standard log package (libraries', and gin's warnings) into
// warn entries, attributed to the frame that called the log package.
type stdLogWriter struct{}

func (stdLogWriter) Write(p []byte) (int, error) {
	file, function := "", ""
	inLog := false
	for _, frame := range stack(2) { // from the log package's frame that called Write
		isLog := strings.HasPrefix(frame.Function, "log.")
		if inLog && !isLog {
			file, function = shortFile(frame.File)+":"+strconv.Itoa(frame.Line), shortFunction(frame.Function)
			break
		}
		inLog = inLog || isLog
	}
	Write(Entry{Level: LevelWarn, Message: strings.TrimRight(string(p), "\n"), File: file, Function: function})
	return len(p), nil
}
