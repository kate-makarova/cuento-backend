package test

import (
	"bytes"
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

const stubSmileURL = "https://i.example.com/smile.png"

// pngBytes returns n bytes that http.DetectContentType recognises as image/png.
func pngBytes(n int) []byte {
	data := make([]byte, n)
	copy(data, "\x89PNG\r\n\x1a\n")
	return data
}

// enableSmileUploads turns image uploading on and points the imgbb client at a
// stub server that answers with stubSmileURL, or with an error when fail is set.
// The returned func gives the image bytes the stub last received.
func enableSmileUploads(t *testing.T, f *fixture, fail bool) func() []byte {
	t.Helper()
	f.exec(t, "UPDATE global_settings SET setting_value = 'y' WHERE setting_name = 'use_image_uploading'")
	f.exec(t, "UPDATE global_settings SET setting_value = 'test-key' WHERE setting_name = 'imgbb_api_key'")

	var received []byte
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if file, _, err := r.FormFile("image"); err == nil {
			received, _ = io.ReadAll(file)
			_ = file.Close()
		}
		if fail {
			_, _ = w.Write([]byte(`{"success": false, "status": 400}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"success": true, "status": 200, "data": {"url": %q, "thumb": {"url": %q}}}`, stubSmileURL, stubSmileURL)
	}))
	previous := Services.ImgbbUploadURL
	Services.ImgbbUploadURL = stub.URL
	t.Cleanup(func() {
		Services.ImgbbUploadURL = previous
		stub.Close()
	})
	return func() []byte { return received }
}

// uploadSmile posts a multipart request to /smile/upload; nil data sends no file.
func uploadSmile(t *testing.T, f *fixture, userID int, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	return uploadSmileTo(t, f, "/smile/upload", userID, data)
}

// uploadSmileTo posts a multipart smile upload to path; nil data sends no file.
func uploadSmileTo(t *testing.T, f *fixture, path string, userID int, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if data != nil {
		part, err := writer.CreateFormFile("file", "smile.png")
		if err != nil {
			t.Fatalf("creating form file: %v", err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatalf("writing form file: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing multipart writer: %v", err)
	}

	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if userID != 0 {
		req.Header.Set("Authorization", "Bearer "+signToken(t, userID))
	}
	w := httptest.NewRecorder()
	newTestRouter(f.db).ServeHTTP(w, req)
	return w
}

func addSmile(t *testing.T, f *fixture, url string, categoryID, userID interface{}) int {
	t.Helper()
	return f.insert(t, "INSERT INTO smiles (url, category_id, user_id) VALUES (?, ?, ?)", url, categoryID, userID)
}

func TestUploadUserSmile_Permissions(t *testing.T) {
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
			enableSmileUploads(t, f, false)

			w := uploadSmile(t, f, tt.user(f), pngBytes(100))

			expectStatus(t, w, tt.wantStatus)
			wantRows := 0
			if tt.wantStatus == http.StatusOK {
				wantRows = 1
			}
			if got := f.count(t, "SELECT COUNT(*) FROM smiles"); got != wantRows {
				t.Errorf("smiles rows = %d, want %d", got, wantRows)
			}
		})
	}
}

func TestUploadUserSmile_SavesOwnSmile(t *testing.T) {
	f := newFixture(t)
	enableSmileUploads(t, f, false)

	w := uploadSmile(t, f, f.member, pngBytes(100))

	expectStatus(t, w, http.StatusOK)
	var got Entities.Smile
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if got.Id == 0 || got.URL != stubSmileURL {
		t.Errorf("response = %+v, want new id and url %q", got, stubSmileURL)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM smiles WHERE id = ? AND user_id = ? AND url = ? AND category_id IS NULL", got.Id, f.member, stubSmileURL); n != 1 {
		t.Errorf("stored smile not found with user_id=%d and no category", f.member)
	}
}

func TestUploadUserSmile_Rejected(t *testing.T) {
	tests := []struct {
		name         string
		setup        func(t *testing.T, f *fixture)
		data         []byte
		wantStatus   int
		uploadsOff   bool
		imgbbFailure bool
	}{
		{name: "uploading disabled", data: pngBytes(100), wantStatus: http.StatusForbidden, uploadsOff: true},
		{name: "no file", data: nil, wantStatus: http.StatusBadRequest},
		{name: "not an image", data: []byte("just some text, not a picture"), wantStatus: http.StatusBadRequest},
		{name: "too large", data: pngBytes(Controllers.MaxUserSmileBytes + 1), wantStatus: http.StatusBadRequest},
		{name: "image host fails", data: pngBytes(100), wantStatus: http.StatusInternalServerError, imgbbFailure: true},
		{
			name: "smile limit reached",
			setup: func(t *testing.T, f *fixture) {
				for i := 0; i < Controllers.MaxUserSmiles; i++ {
					addSmile(t, f, fmt.Sprintf("https://i.example.com/%d.png", i), nil, f.member)
				}
			},
			data:       pngBytes(100),
			wantStatus: http.StatusConflict,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if !tt.uploadsOff {
				enableSmileUploads(t, f, tt.imgbbFailure)
			}
			if tt.setup != nil {
				tt.setup(t, f)
			}
			before := f.count(t, "SELECT COUNT(*) FROM smiles")

			w := uploadSmile(t, f, f.member, tt.data)

			expectStatus(t, w, tt.wantStatus)
			if after := f.count(t, "SELECT COUNT(*) FROM smiles"); after != before {
				t.Errorf("smiles rows went from %d to %d, want unchanged", before, after)
			}
		})
	}
}

func TestDeleteUserSmile(t *testing.T) {
	tests := []struct {
		name       string
		user       func(f *fixture) int
		smile      func(t *testing.T, f *fixture) int
		wantStatus int
		wantGone   bool
	}{
		{
			name:       "unauthenticated",
			user:       func(f *fixture) int { return 0 },
			smile:      func(t *testing.T, f *fixture) int { return addSmile(t, f, "https://x/1.png", nil, f.member) },
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "guest role",
			user:       func(f *fixture) int { return f.guestUser },
			smile:      func(t *testing.T, f *fixture) int { return addSmile(t, f, "https://x/1.png", nil, f.guestUser) },
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "another user's smile",
			user:       func(f *fixture) int { return f.member },
			smile:      func(t *testing.T, f *fixture) int { return addSmile(t, f, "https://x/1.png", nil, f.admin) },
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "admin smile",
			user:       func(f *fixture) int { return f.member },
			smile:      func(t *testing.T, f *fixture) int { return addSmile(t, f, "https://x/1.png", nil, nil) },
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "own smile",
			user:       func(f *fixture) int { return f.member },
			smile:      func(t *testing.T, f *fixture) int { return addSmile(t, f, "https://x/1.png", nil, f.member) },
			wantStatus: http.StatusOK,
			wantGone:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			id := tt.smile(t, f)

			w := f.do(t, "GET", fmt.Sprintf("/smile/delete/%d", id), tt.user(f), nil)

			expectStatus(t, w, tt.wantStatus)
			gone := f.count(t, "SELECT COUNT(*) FROM smiles WHERE id = ?", id) == 0
			if gone != tt.wantGone {
				t.Errorf("smile deleted = %v, want %v", gone, tt.wantGone)
			}
		})
	}
}

func TestGetSmileTree_UploadedSmilesArePerUser(t *testing.T) {
	f := newFixture(t)
	category := f.insert(t, "INSERT INTO smile_category (name, position) VALUES ('Faces', 1)")
	adminSmile := addSmile(t, f, "https://x/admin.png", category, nil)
	memberSmile := addSmile(t, f, "https://x/member.png", nil, f.member)
	addSmile(t, f, "https://x/other.png", nil, f.admin)

	tests := []struct {
		name         string
		user         int
		wantUploaded []int
	}{
		{"guest sees no uploaded smiles", 0, nil},
		{"member sees only own uploaded smiles", f.member, []int{memberSmile}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", "/smiles", tt.user, nil)

			expectStatus(t, w, http.StatusOK)
			var got Controllers.SmileTreeResponse
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			if got.Uploaded == nil {
				t.Fatalf("uploaded is null, want a JSON array")
			}
			var uploadedIDs []int
			for _, s := range got.Uploaded {
				uploadedIDs = append(uploadedIDs, s.Id)
			}
			if fmt.Sprint(uploadedIDs) != fmt.Sprint(tt.wantUploaded) {
				t.Errorf("uploaded ids = %v, want %v", uploadedIDs, tt.wantUploaded)
			}
			if len(got.Categories) != 1 || len(got.Categories[0].Smiles) != 1 || got.Categories[0].Smiles[0].Id != adminSmile {
				t.Errorf("categories = %+v, want one category holding only admin smile %d", got.Categories, adminSmile)
			}
		})
	}
}

func TestGetSmileList_ExcludesUserSmiles(t *testing.T) {
	f := newFixture(t)
	adminSmile := addSmile(t, f, "https://x/admin.png", nil, nil)
	addSmile(t, f, "https://x/member.png", nil, f.member)

	w := f.do(t, "GET", "/admin/smile/list", f.admin, nil)

	expectStatus(t, w, http.StatusOK)
	var got []Entities.Smile
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(got) != 1 || got[0].Id != adminSmile {
		t.Errorf("admin list = %+v, want only admin smile %d", got, adminSmile)
	}
}

func TestUpdateCategoryId_IgnoresUserSmiles(t *testing.T) {
	f := newFixture(t)
	category := f.insert(t, "INSERT INTO smile_category (name, position) VALUES ('Faces', 1)")
	memberSmile := addSmile(t, f, "https://x/member.png", nil, f.member)

	w := f.do(t, "POST", fmt.Sprintf("/admin/smile/update-category/%d", memberSmile), f.admin, map[string]int{"category_id": category})

	expectStatus(t, w, http.StatusNotFound)
	if n := f.count(t, "SELECT COUNT(*) FROM smiles WHERE id = ? AND category_id IS NULL", memberSmile); n != 1 {
		t.Errorf("user smile was moved into a category")
	}
}

// noisePNG returns a w×h PNG of random pixels, which compresses badly and so is large on disk.
func noisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	rng := rand.New(rand.NewSource(1))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.NRGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding noise png: %v", err)
	}
	return buf.Bytes()
}

func setSmileSetting(t *testing.T, f *fixture, name, value string) {
	t.Helper()
	f.exec(t, "UPDATE global_settings SET setting_value = ? WHERE setting_name = ?", value, name)
}

func TestUploadUserSmile_UploadSettings(t *testing.T) {
	tests := []struct {
		name           string
		imageUploading string
		userSmiles     string
		wantStatus     int
	}{
		{"both enabled", "y", "y", http.StatusOK},
		{"custom user smiles disabled", "y", "n", http.StatusForbidden},
		{"image uploading disabled", "n", "y", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			enableSmileUploads(t, f, false)
			setSmileSetting(t, f, "use_image_uploading", tt.imageUploading)
			setSmileSetting(t, f, "allow_custom_user_smiles", tt.userSmiles)

			w := uploadSmile(t, f, f.member, pngBytes(100))

			expectStatus(t, w, tt.wantStatus)
			wantRows := 0
			if tt.wantStatus == http.StatusOK {
				wantRows = 1
			}
			if got := f.count(t, "SELECT COUNT(*) FROM smiles"); got != wantRows {
				t.Errorf("smiles rows = %d, want %d", got, wantRows)
			}
		})
	}
}

func TestUploadUserSmile_Resize(t *testing.T) {
	tests := []struct {
		name         string
		resize       string
		side         int // the noise PNG is side×side, or 200×100 when 0
		wantStatus   int
		wantW, wantH int
	}{
		{"resize on shrinks before upload", "y", 0, http.StatusOK, 32, 16},
		{"resize on accepts a source over 512 KB", "y", 600, http.StatusOK, 32, 32},
		{"resize off uploads the original", "n", 0, http.StatusOK, 200, 100},
		{"resize off rejects a source over 512 KB", "n", 600, http.StatusBadRequest, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			received := enableSmileUploads(t, f, false)
			setSmileSetting(t, f, "resize_custom_user_smiles", tt.resize)
			setSmileSetting(t, f, "custom_user_smile_size", "32")
			data := noisePNG(t, 200, 100)
			if tt.side > 0 {
				data = noisePNG(t, tt.side, tt.side)
				if len(data) <= Controllers.MaxUserSmileBytes {
					t.Fatalf("test image is %d bytes, want over %d", len(data), Controllers.MaxUserSmileBytes)
				}
			}

			w := uploadSmile(t, f, f.member, data)

			expectStatus(t, w, tt.wantStatus)
			if tt.wantStatus != http.StatusOK {
				return
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(received()))
			if err != nil {
				t.Fatalf("image host received no decodable image: %v", err)
			}
			if cfg.Width != tt.wantW || cfg.Height != tt.wantH {
				t.Errorf("uploaded size = %dx%d, want %dx%d", cfg.Width, cfg.Height, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestGetSmileTree_KeepsUploadedSmilesWhenUploadsDisabled(t *testing.T) {
	f := newFixture(t)
	setSmileSetting(t, f, "allow_custom_user_smiles", "n")
	memberSmile := addSmile(t, f, "https://x/member.png", nil, f.member)

	w := f.do(t, "GET", "/smiles", f.member, nil)

	expectStatus(t, w, http.StatusOK)
	var got Controllers.SmileTreeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(got.Uploaded) != 1 || got.Uploaded[0].Id != memberSmile {
		t.Errorf("uploaded = %+v, want existing smile %d", got.Uploaded, memberSmile)
	}
}

func TestDeleteUserSmile_AllowedWhenUploadsDisabled(t *testing.T) {
	f := newFixture(t)
	setSmileSetting(t, f, "allow_custom_user_smiles", "n")
	memberSmile := addSmile(t, f, "https://x/member.png", nil, f.member)

	w := f.do(t, "GET", fmt.Sprintf("/smile/delete/%d", memberSmile), f.member, nil)

	expectStatus(t, w, http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM smiles WHERE id = ?", memberSmile); n != 0 {
		t.Errorf("smile %d still exists after delete", memberSmile)
	}
}
