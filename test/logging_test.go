package test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"cuento-backend/src/Logging"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"

	"github.com/gin-gonic/gin"
)

// useTempLog points the log at a fresh directory and returns a reader for its entries. Tests using
// it must not run in parallel: the log output is process-wide.
func useTempLog(t *testing.T) func() []map[string]any {
	t.Helper()
	dir := t.TempDir()
	if err := Logging.Init(dir); err != nil {
		t.Fatal(err)
	}
	return func() []map[string]any {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(dir, "app_*.log"))
		if err != nil {
			t.Fatal(err)
		}
		var entries []map[string]any
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				var e map[string]any
				if err := json.Unmarshal([]byte(line), &e); err != nil {
					t.Fatalf("log line is not JSON: %q", line)
				}
				entries = append(entries, e)
			}
		}
		return entries
	}
}

// entriesFor keeps the entries whose message starts with prefix; background jobs of other tests
// may log into the same file.
func entriesFor(entries []map[string]any, prefix string) []map[string]any {
	var kept []map[string]any
	for _, e := range entries {
		if msg, _ := e["message"].(string); strings.HasPrefix(msg, prefix) {
			kept = append(kept, e)
		}
	}
	return kept
}

var (
	failLine  int
	panicLine int
)

func lineHere() int {
	_, _, line, _ := runtime.Caller(1)
	return line
}

// newLoggingRouter wires RecoveryMiddleware and ErrorMiddleware the way main.go does, with
// handlers that fail in each way a real controller can.
func newLoggingRouter() *gin.Engine {
	r := gin.New()
	r.Use(Middlewares.RecoveryMiddleware())
	r.Use(Middlewares.ErrorMiddleware())
	g := r.Group("/")
	g.Use(Middlewares.OptionalAuthMiddleware())
	g.GET("/fail/:code", func(c *gin.Context) {
		code, _ := strconv.Atoi(c.Param("code"))
		failLine = lineHere() + 1
		Middlewares.Fail(c, code, "boom")
	})
	g.GET("/raw-error", func(c *gin.Context) {
		_ = c.Error(errors.New("raw failure"))
	})
	g.GET("/panic", func(c *gin.Context) {
		panicLine = lineHere() + 1
		panic("kaboom")
	})
	return r
}

func (f *fixture) get(t *testing.T, router *gin.Engine, path string, userID int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if userID != 0 {
		req.Header.Set("Authorization", "Bearer "+signToken(t, userID))
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func assertErrorBody(t *testing.T, w *httptest.ResponseRecorder, code int, message string) {
	t.Helper()
	if w.Code != code {
		t.Errorf("status = %d, want %d", w.Code, code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] != message || len(body) != 1 {
		t.Errorf("body = %s, want {\"error\": %q}", w.Body.String(), message)
	}
}

func TestErrorMiddleware_LogsServerErrorWithUserAndRoles(t *testing.T) {
	f := newFixture(t)
	readLog := useTempLog(t)

	w := f.get(t, newLoggingRouter(), "/fail/500", f.admin)

	assertErrorBody(t, w, http.StatusInternalServerError, "boom")
	entries := entriesFor(readLog(), "GET /fail/500")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1: %v", len(entries), entries)
	}
	e := entries[0]
	want := map[string]any{
		"level":      "error",
		"code":       float64(500),
		"message":    "GET /fail/500: boom",
		"user_id":    float64(f.admin),
		"user_roles": []any{"user", "admin"},
		"file":       "test/logging_test.go:" + strconv.Itoa(failLine),
	}
	for key, value := range want {
		if !reflect.DeepEqual(e[key], value) {
			t.Errorf("%s = %v, want %v", key, e[key], value)
		}
	}
	if fn, _ := e["function"].(string); !strings.HasPrefix(fn, "test.newLoggingRouter.func") {
		t.Errorf("function = %v", e["function"])
	}
	if trace, _ := e["trace"].(string); !strings.Contains(trace, "test/logging_test.go:"+strconv.Itoa(failLine)) {
		t.Errorf("trace does not include the failing line:\n%s", trace)
	}
	if _, ok := e["instance"]; ok {
		t.Errorf("single-forum entry has an instance: %v", e["instance"])
	}
}

func TestErrorMiddleware_GuestServerErrorHasNoUserFields(t *testing.T) {
	f := newFixture(t)
	readLog := useTempLog(t)

	f.get(t, newLoggingRouter(), "/fail/503", 0)

	entries := entriesFor(readLog(), "GET /fail/503")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	for _, key := range []string{"user_id", "user_roles"} {
		if _, ok := entries[0][key]; ok {
			t.Errorf("guest entry has %s: %v", key, entries[0][key])
		}
	}
}

func TestErrorMiddleware_DoesNotLogClientErrors(t *testing.T) {
	f := newFixture(t)
	readLog := useTempLog(t)
	router := newLoggingRouter()

	for _, code := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
		w := f.get(t, router, "/fail/"+strconv.Itoa(code), f.member)
		assertErrorBody(t, w, code, "boom")
	}

	if entries := entriesFor(readLog(), "GET /fail/"); len(entries) != 0 {
		t.Errorf("client errors were logged: %v", entries)
	}
}

func TestErrorMiddleware_LogsErrorNotMadeWithFail(t *testing.T) {
	f := newFixture(t)
	readLog := useTempLog(t)

	w := f.get(t, newLoggingRouter(), "/raw-error", f.member)

	assertErrorBody(t, w, http.StatusInternalServerError, "An unexpected server error occurred")
	entries := entriesFor(readLog(), "GET /raw-error")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0]["message"] != "GET /raw-error: raw failure" || entries[0]["code"] != float64(500) {
		t.Errorf("got %v", entries[0])
	}
	if fn, _ := entries[0]["function"].(string); fn == "" {
		t.Error("function is empty; want the handler's name")
	}
}

func TestRecoveryMiddleware_LogsPanicAndAnswers500(t *testing.T) {
	f := newFixture(t)
	readLog := useTempLog(t)

	w := f.get(t, newLoggingRouter(), "/panic", f.member)

	assertErrorBody(t, w, http.StatusInternalServerError, "An unexpected server error occurred")
	entries := entriesFor(readLog(), "GET /panic")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	e := entries[0]
	want := map[string]any{
		"level":      "error",
		"code":       float64(500),
		"message":    "GET /panic: panic: kaboom",
		"user_id":    float64(f.member),
		"user_roles": []any{"user"},
		"file":       "test/logging_test.go:" + strconv.Itoa(panicLine),
	}
	for key, value := range want {
		if !reflect.DeepEqual(e[key], value) {
			t.Errorf("%s = %v, want %v", key, e[key], value)
		}
	}
	if trace, _ := e["trace"].(string); !strings.HasPrefix(trace, "test.newLoggingRouter.func") {
		t.Errorf("trace does not start at the panicking handler:\n%s", trace)
	}
}

func TestGetUserRoleNames(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name   string
		userID int
		want   []string
	}{
		{"several roles, by role id", f.admin, []string{"user", "admin"}},
		{"one role", f.member, []string{"user"}},
		{"no role", f.noRole, nil},
		{"unknown user", 999999, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Services.GetUserRoleNames(f.db, tt.userID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetUserRoleNames_DatabaseUnavailable(t *testing.T) {
	db, err := sql.Open("mysql", "nobody:nothing@tcp(127.0.0.1:1)/none")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	if _, err := Services.GetUserRoleNames(db, 1); err == nil {
		t.Error("want an error from a closed database")
	}
}

func TestLogDBError(t *testing.T) {
	readLog := useTempLog(t)
	tests := []struct {
		name    string
		err     error
		wantLog bool
	}{
		{"no error", nil, false},
		{"missing row", sql.ErrNoRows, false},
		{"wrapped missing row", fmt.Errorf("scan: %w", sql.ErrNoRows), false},
		{"real failure", errors.New("deadlock found"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action := "LogDBError test " + tt.name
			line := lineHere() + 1
			Services.LogDBError(testDB, action, tt.err)

			entries := entriesFor(readLog(), action)
			if !tt.wantLog {
				if len(entries) != 0 {
					t.Errorf("logged %v", entries)
				}
				return
			}
			if len(entries) != 1 {
				t.Fatalf("got %d entries, want 1", len(entries))
			}
			e := entries[0]
			if e["level"] != "error" || e["message"] != action+": deadlock found" {
				t.Errorf("got %v", e)
			}
			if e["file"] != "test/logging_test.go:"+strconv.Itoa(line) {
				t.Errorf("file = %v, want the caller's line %d", e["file"], line)
			}
		})
	}
}
