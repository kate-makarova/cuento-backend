package test

import (
	"bytes"
	"cuento-backend/src/Controllers"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

const (
	browserUA   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	googlebotUA = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	unnamedUA   = "Mozilla/5.0 (compatible; SomeNewBot/1.0)"
)

func postGuestActivity(t *testing.T, f *fixture, userAgent, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/guest/activity", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	w := httptest.NewRecorder()
	newTestRouter(f.db).ServeHTTP(w, req)
	return w
}

// guestOnPage finds the guest entry reporting the given (unique) page id.
func guestOnPage(t *testing.T, f *fixture, pageID string) *Controllers.ActiveUserInfo {
	t.Helper()
	w := f.do(t, "GET", "/active-users/activity", f.member, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("activity: status %d, body %s", w.Code, w.Body.String())
	}
	var list []Controllers.ActiveUserInfo
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decoding activity: %v", err)
	}
	for i := range list {
		if list[i].IsGuest && list[i].CurrentPageId != nil && *list[i].CurrentPageId == pageID {
			return &list[i]
		}
	}
	return nil
}

func TestUpdateGuestLocation_LabelsBots(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name        string
		userAgent   string
		pageID      string
		wantBot     bool
		wantBotName string
	}{
		{"browser", browserUA, "9101", false, ""},
		{"googlebot", googlebotUA, "9102", true, "Google"},
		{"unnamed bot", unnamedUA, "9103", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postGuestActivity(t, f, tt.userAgent, `{"page_type":"profile","page_id":"`+tt.pageID+`"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", w.Code, w.Body.String())
			}
			g := guestOnPage(t, f, tt.pageID)
			if g == nil {
				t.Fatalf("guest on page %s not in activity list", tt.pageID)
			}
			if g.IsBot != tt.wantBot || g.BotName != tt.wantBotName {
				t.Errorf("is_bot=%v bot_name=%q, want %v %q", g.IsBot, g.BotName, tt.wantBot, tt.wantBotName)
			}
			if len(g.Username) != 7 || g.Username[0] != '#' {
				t.Errorf("username %q, want #xxxxxx", g.Username)
			}
		})
	}
}

func TestUpdateGuestLocation_InvalidBody(t *testing.T) {
	f := newFixture(t)
	if w := postGuestActivity(t, f, browserUA, `{}`); w.Code != http.StatusBadRequest {
		t.Errorf("missing page_type: status %d, want 400", w.Code)
	}
}

func TestGetActiveUsers_CountsBotsSeparately(t *testing.T) {
	f := newFixture(t)
	read := func() (guests, bots int) {
		w := f.do(t, "GET", "/active-users", 0, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", w.Code, w.Body.String())
		}
		var resp struct {
			Guests int `json:"guests"`
			Bots   int `json:"bots"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decoding: %v", err)
		}
		return resp.Guests, resp.Bots
	}
	// Guest storage is shared per site across tests, so assert on the change.
	guests0, bots0 := read()
	postGuestActivity(t, f, browserUA+" counts-test", `{"page_type":"index"}`)
	postGuestActivity(t, f, googlebotUA+" counts-test", `{"page_type":"index"}`)
	postGuestActivity(t, f, unnamedUA+" counts-test", `{"page_type":"index"}`)
	guests1, bots1 := read()
	if guests1-guests0 != 1 || bots1-bots0 != 2 {
		t.Errorf("delta guests=%d bots=%d, want 1 and 2", guests1-guests0, bots1-bots0)
	}
}
