package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func decodeSmileTree(t *testing.T, w *httptest.ResponseRecorder) Controllers.SmileTreeResponse {
	t.Helper()
	var got Controllers.SmileTreeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding smile tree: %v", err)
	}
	return got
}

func smileVersion(t *testing.T, f *fixture, userID int) string {
	t.Helper()
	w := f.do(t, "GET", "/smiles/version", userID, nil)
	expectStatus(t, w, http.StatusOK)
	var got Controllers.SmileVersionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding smile version: %v", err)
	}
	return got.Version
}

func setOrder(t *testing.T, f *fixture, userID int, ids []int) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, "POST", "/smile/order", userID, map[string]interface{}{"smile_ids": ids})
}

func TestSetSmileOrder_Permissions(t *testing.T) {
	tests := []struct {
		name       string
		user       func(f *fixture) int
		wantStatus int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"no role", func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"member", func(f *fixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			smile := addSmile(t, f, "https://x/a.png", nil, nil)

			w := setOrder(t, f, tt.user(f), []int{smile})

			expectStatus(t, w, tt.wantStatus)
			wantRows := 0
			if tt.wantStatus == http.StatusOK {
				wantRows = 1
			}
			if got := f.count(t, "SELECT COUNT(*) FROM user_smile_order"); got != wantRows {
				t.Errorf("order rows = %d, want %d", got, wantRows)
			}
		})
	}
}

func TestSetSmileOrder_Rejected(t *testing.T) {
	tests := []struct {
		name string
		ids  func(f *fixture, adminSmile int) []int
	}{
		{"another user's smile", func(f *fixture, adminSmile int) []int {
			return []int{adminSmile, addSmile(t, f, "https://x/o.png", nil, f.admin)}
		}},
		{"unknown smile", func(f *fixture, adminSmile int) []int { return []int{adminSmile, 999999} }},
		{"duplicate smile", func(f *fixture, adminSmile int) []int { return []int{adminSmile, adminSmile} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			adminSmile := addSmile(t, f, "https://x/a.png", nil, nil)
			f.exec(t, "INSERT INTO user_smile_order (user_id, smile_id, position) VALUES (?, ?, 7)", f.member, adminSmile)
			before := smileVersion(t, f, f.member)

			w := setOrder(t, f, f.member, tt.ids(f, adminSmile))

			expectStatus(t, w, http.StatusBadRequest)
			if got := f.count(t, "SELECT COUNT(*) FROM user_smile_order WHERE user_id = ? AND position = 7", f.member); got != 1 {
				t.Errorf("previous order changed, rows with old position = %d, want 1", got)
			}
			if after := smileVersion(t, f, f.member); after != before {
				t.Errorf("version changed on rejected order: %q -> %q", before, after)
			}
		})
	}
}

func TestSetSmileOrder_ReplacesOrderAndBumpsVersion(t *testing.T) {
	f := newFixture(t)
	a := addSmile(t, f, "https://x/a.png", nil, nil)
	b := addSmile(t, f, "https://x/b.png", nil, nil)
	own := addSmile(t, f, "https://x/own.png", nil, f.member)
	expectStatus(t, setOrder(t, f, f.member, []int{a, b, own}), http.StatusOK)
	before := smileVersion(t, f, f.member)
	otherBefore := smileVersion(t, f, f.admin)

	w := setOrder(t, f, f.member, []int{own, b})

	expectStatus(t, w, http.StatusOK)
	var resp Controllers.SmileVersionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	after := smileVersion(t, f, f.member)
	if after == before || resp.Version != after {
		t.Errorf("version before %q, after %q, response %q: want a new version echoed in the response", before, after, resp.Version)
	}
	if got := smileVersion(t, f, f.admin); got != otherBefore {
		t.Errorf("another user's version changed: %q -> %q", otherBefore, got)
	}
	if got := f.count(t, "SELECT COUNT(*) FROM user_smile_order WHERE user_id = ?", f.member); got != 2 {
		t.Errorf("order rows = %d, want 2 (old rows replaced)", got)
	}

	expectStatus(t, setOrder(t, f, f.member, []int{}), http.StatusOK)
	if got := f.count(t, "SELECT COUNT(*) FROM user_smile_order WHERE user_id = ?", f.member); got != 0 {
		t.Errorf("order rows after empty list = %d, want 0", got)
	}
}

func TestGetSmileTree_UserOrder(t *testing.T) {
	f := newFixture(t)
	faces := f.insert(t, "INSERT INTO smile_category (name, position) VALUES ('Faces', 1)")
	animals := f.insert(t, "INSERT INTO smile_category (name, position) VALUES ('Animals', 2)")
	f1 := addSmile(t, f, "https://x/f1.png", faces, nil)
	f2 := addSmile(t, f, "https://x/f2.png", faces, nil)
	f3 := addSmile(t, f, "https://x/f3.png", faces, nil)
	a1 := addSmile(t, f, "https://x/a1.png", animals, nil)
	a2 := addSmile(t, f, "https://x/a2.png", animals, nil)
	u1 := addSmile(t, f, "https://x/u1.png", nil, f.member)
	u2 := addSmile(t, f, "https://x/u2.png", nil, f.member)
	expectStatus(t, setOrder(t, f, f.member, []int{f3, f1, a2, a1, u2, u1}), http.StatusOK)
	added := addSmile(t, f, "https://x/new.png", faces, nil)
	newOwn := addSmile(t, f, "https://x/u3.png", nil, f.member)

	tests := []struct {
		name         string
		user         int
		wantFaces    []int
		wantAnimals  []int
		wantUploaded []int
	}{
		{"member sees own order, unordered smiles last", f.member, []int{f3, f1, f2, added}, []int{a2, a1}, []int{u2, u1, newOwn}},
		{"another user sees default order", f.admin, []int{f1, f2, f3, added}, []int{a1, a2}, nil},
		{"guest sees default order", 0, []int{f1, f2, f3, added}, []int{a1, a2}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", "/smiles", tt.user, nil)

			expectStatus(t, w, http.StatusOK)
			got := decodeSmileTree(t, w)
			if len(got.Categories) != 2 {
				t.Fatalf("categories = %d, want 2", len(got.Categories))
			}
			if got.Version != smileVersion(t, f, tt.user) {
				t.Errorf("tree version %q differs from /smiles/version", got.Version)
			}
			check := func(section string, smiles []int, want []int) {
				if fmt.Sprint(smiles) != fmt.Sprint(want) {
					t.Errorf("%s = %v, want %v", section, smiles, want)
				}
			}
			check("faces", smileIDs(got.Categories[0].Smiles), tt.wantFaces)
			check("animals", smileIDs(got.Categories[1].Smiles), tt.wantAnimals)
			check("uploaded", smileIDs(got.Uploaded), tt.wantUploaded)
		})
	}
}

func TestSmileOrder_CascadesOnSmileDelete(t *testing.T) {
	f := newFixture(t)
	smile := addSmile(t, f, "https://x/a.png", nil, f.member)
	expectStatus(t, setOrder(t, f, f.member, []int{smile}), http.StatusOK)

	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/smile/delete/%d", smile), f.member, nil), http.StatusOK)

	if got := f.count(t, "SELECT COUNT(*) FROM user_smile_order"); got != 0 {
		t.Errorf("order rows after smile delete = %d, want 0", got)
	}
}

func TestSmileVersion_BumpedByWrites(t *testing.T) {
	tests := []struct {
		name        string
		run         func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder
		wantChanged bool
	}{
		{"admin creates category", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			return f.do(t, "POST", "/admin/smile-category/create", f.admin, map[string]interface{}{"name": "New"})
		}, true},
		{"admin updates category", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			return f.do(t, "POST", fmt.Sprintf("/admin/smile-category/update/%d", category), f.admin, map[string]interface{}{"name": "Renamed", "position": 3})
		}, true},
		{"admin deletes category", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			return f.do(t, "GET", fmt.Sprintf("/admin/smile-category/delete/%d", category), f.admin, nil)
		}, true},
		{"admin deletes smile", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			return f.do(t, "GET", fmt.Sprintf("/admin/smile/delete/%d", smile), f.admin, nil)
		}, true},
		{"admin moves smile", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			return f.do(t, "POST", fmt.Sprintf("/admin/smile/update-category/%d", smile), f.admin, map[string]interface{}{"category_id": nil})
		}, true},
		{"admin uploads smile", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			enableSmileUploads(t, f, false)
			return uploadSmileTo(t, f, "/admin/smile/upload", f.admin, pngBytes(100))
		}, true},
		{"member uploads own smile", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			enableSmileUploads(t, f, false)
			return uploadSmile(t, f, f.member, pngBytes(100))
		}, true},
		{"member deletes own smile", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			own := addSmile(t, f, "https://x/own.png", nil, f.member)
			return f.do(t, "GET", fmt.Sprintf("/smile/delete/%d", own), f.member, nil)
		}, true},
		{"failed admin delete", func(t *testing.T, f *fixture, category, smile int) *httptest.ResponseRecorder {
			return f.do(t, "GET", "/admin/smile/delete/999999", f.admin, nil)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			category := f.insert(t, "INSERT INTO smile_category (name, position) VALUES ('Faces', 1)")
			smile := addSmile(t, f, "https://x/a.png", category, nil)
			before := smileVersion(t, f, f.member)

			w := tt.run(t, f, category, smile)

			if tt.wantChanged {
				expectStatus(t, w, http.StatusOK)
			}
			if changed := smileVersion(t, f, f.member) != before; changed != tt.wantChanged {
				t.Errorf("member's smiles version changed = %v, want %v", changed, tt.wantChanged)
			}
		})
	}
}

func smileIDs(list []Entities.Smile) []int {
	var ids []int
	for _, s := range list {
		ids = append(ids, s.Id)
	}
	return ids
}

func TestUserSmileWrites_ReturnNewVersion(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, f *fixture) *httptest.ResponseRecorder
	}{
		{"upload", func(t *testing.T, f *fixture) *httptest.ResponseRecorder {
			enableSmileUploads(t, f, false)
			return uploadSmile(t, f, f.member, pngBytes(100))
		}},
		{"delete", func(t *testing.T, f *fixture) *httptest.ResponseRecorder {
			own := addSmile(t, f, "https://x/own.png", nil, f.member)
			return f.do(t, "GET", fmt.Sprintf("/smile/delete/%d", own), f.member, nil)
		}},
		{"reorder", func(t *testing.T, f *fixture) *httptest.ResponseRecorder {
			return setOrder(t, f, f.member, []int{addSmile(t, f, "https://x/a.png", nil, nil)})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			before := smileVersion(t, f, f.member)

			w := tt.run(t, f)

			expectStatus(t, w, http.StatusOK)
			var got Controllers.SmileVersionResponse
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			if want := smileVersion(t, f, f.member); got.Version != want || got.Version == before {
				t.Errorf("response version = %q, want current %q (was %q)", got.Version, want, before)
			}
		})
	}
}
