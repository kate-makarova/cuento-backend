package Middlewares

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestFail_RecordsCallSiteOnlyForServerErrors(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name       string
		code       int
		wantCaller bool
	}{
		{"server error", http.StatusInternalServerError, true},
		{"bad gateway", http.StatusBadGateway, true},
		{"client error", http.StatusNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())

			_, _, line, _ := runtime.Caller(0)
			Fail(c, tt.code, "boom")

			var appErr *AppError
			if !errors.As(c.Errors.Last().Err, &appErr) {
				t.Fatalf("error is %T, want *AppError", c.Errors.Last().Err)
			}
			if appErr.Code != tt.code || appErr.Message != "boom" {
				t.Errorf("got %d %q", appErr.Code, appErr.Message)
			}
			wantFile := "src/Middlewares/error_test.go:" + strconv.Itoa(line+1)
			if tt.wantCaller {
				if appErr.file != wantFile {
					t.Errorf("file = %q, want %q", appErr.file, wantFile)
				}
				if !strings.HasPrefix(appErr.function, "Middlewares.TestFail_RecordsCallSiteOnlyForServerErrors") {
					t.Errorf("function = %q", appErr.function)
				}
				if !strings.HasPrefix(appErr.trace, appErr.function+" ("+wantFile+")") {
					t.Errorf("trace does not start at the caller:\n%s", appErr.trace)
				}
			} else if appErr.file != "" || appErr.function != "" || appErr.trace != "" {
				t.Errorf("client error recorded a call site: %+v", appErr)
			}
		})
	}
}
