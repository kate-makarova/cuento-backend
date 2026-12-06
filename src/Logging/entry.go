// Package Logging writes the backend's log: one JSON Entry per line, into a file per day
// (see daily_file.go). Nothing is written to stdout.
package Logging

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

const (
	LevelError = "error"
	LevelWarn  = "warn"
	LevelInfo  = "info"
)

// Entry is one log line. Only Date, Time, Level, Message, File and Function are always set.
type Entry struct {
	Date      string   `json:"date"`
	Time      string   `json:"time"`
	Level     string   `json:"level"`
	Instance  string   `json:"instance,omitempty"`
	UserID    int      `json:"user_id,omitempty"`
	UserRoles []string `json:"user_roles,omitempty"`
	Code      int      `json:"code,omitempty"`
	Message   string   `json:"message"`
	File      string   `json:"file"`
	Function  string   `json:"function"`
	Trace     string   `json:"trace,omitempty"`
}

var (
	outputMu sync.Mutex
	// output is os.Stderr until Init opens the log directory, so nothing is lost before that.
	output io.Writer = os.Stderr
	now              = time.Now
)

func setOutput(w io.Writer) {
	outputMu.Lock()
	output = w
	outputMu.Unlock()
}

// Write stamps e with the current date and time and writes it as one line.
func Write(e Entry) {
	t := now()
	e.Date = t.Format("2006-01-02")
	e.Time = t.Format("15:04:05.000")
	line, err := json.Marshal(e)
	if err != nil {
		line, _ = json.Marshal(Entry{Date: e.Date, Time: e.Time, Level: LevelError, Message: "log entry not encodable: " + err.Error()})
	}
	line = append(line, '\n')

	outputMu.Lock()
	defer outputMu.Unlock()
	if _, err := output.Write(line); err != nil && output != io.Writer(os.Stderr) {
		// The log file is unwritable (disk full, permissions): stderr is the only place left.
		_, _ = os.Stderr.Write(line)
	}
}

// Errorf logs an error with the caller's file, function and stack trace. instance is the
// forum's name in multi-tenant builds and empty otherwise (Services.InstanceOf).
func Errorf(instance, format string, args ...any) {
	logf(LevelError, ownCaller, instance, format, args...)
}

// ErrorfDepth is Errorf for logging helpers: depth 1 attributes the entry to the helper's caller.
func ErrorfDepth(depth int, instance, format string, args ...any) {
	logf(LevelError, ownCaller+depth, instance, format, args...)
}

// Warnf logs a warning with the caller's file and function.
func Warnf(instance, format string, args ...any) {
	logf(LevelWarn, ownCaller, instance, format, args...)
}

// Infof logs an informational line with the caller's file and function.
func Infof(instance, format string, args ...any) {
	logf(LevelInfo, ownCaller, instance, format, args...)
}

// ownCaller is the skip, counted from Caller, that reaches the code calling Errorf, Warnf or
// Infof: Caller, logf, Errorf/Warnf/Infof, caller.
const ownCaller = 3

// logf must be called directly by an exported logging function.
func logf(level string, skip int, instance, format string, args ...any) {
	file, function := Caller(skip)
	e := Entry{
		Level:    level,
		Instance: instance,
		Message:  fmt.Sprintf(format, args...),
		File:     file,
		Function: function,
	}
	if level == LevelError {
		e.Trace = Trace(skip)
	}
	Write(e)
}
