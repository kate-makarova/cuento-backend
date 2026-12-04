package Services

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func testJPEG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encoding test image: %v", err)
	}
	return buf.Bytes()
}

var versionedAvatarURL = regexp.MustCompile(`^/avatars/user/7\.jpg\?v=[0-9a-f]{12}$`)

func TestSaveAvatar_ReturnsVersionedURL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	red, err := saveAvatar(dir, testJPEG(t, 300, 200, color.RGBA{255, 0, 0, 255}), "user", 7, 100, 100, false)
	if err != nil {
		t.Fatalf("saveAvatar: %v", err)
	}
	if !versionedAvatarURL.MatchString(red) {
		t.Errorf("url = %q, want /avatars/user/7.jpg?v=<12 hex>", red)
	}

	redAgain, err := saveAvatar(dir, testJPEG(t, 300, 200, color.RGBA{255, 0, 0, 255}), "user", 7, 100, 100, false)
	if err != nil {
		t.Fatalf("saveAvatar: %v", err)
	}
	if redAgain != red {
		t.Errorf("same image gave url %q, then %q; want the same url", red, redAgain)
	}

	blue, err := saveAvatar(dir, testJPEG(t, 300, 200, color.RGBA{0, 0, 255, 255}), "user", 7, 100, 100, false)
	if err != nil {
		t.Fatalf("saveAvatar: %v", err)
	}
	if blue == red {
		t.Errorf("new image kept url %q; want a new version", blue)
	}
}

func TestSaveAvatar_ResizesAndWritesFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		srcW, srcH   int
		width        int
		height       int
		less         bool
		wantW, wantH int
	}{
		{"fill to configured size", 300, 200, 100, 120, false, 100, 120},
		{"less mode shrinks larger image to fit", 300, 200, 100, 100, true, 100, 66},
		{"less mode keeps smaller image", 50, 40, 100, 100, true, 50, 40},
		{"no configured size keeps image", 300, 200, 0, 0, false, 300, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if _, err := saveAvatar(dir, testJPEG(t, tt.srcW, tt.srcH, color.White), "user", 3, tt.width, tt.height, tt.less); err != nil {
				t.Fatalf("saveAvatar: %v", err)
			}
			f, err := os.Open(filepath.Join(dir, "user", "3.jpg"))
			if err != nil {
				t.Fatalf("saved file: %v", err)
			}
			defer f.Close()
			cfg, err := jpeg.DecodeConfig(f)
			if err != nil {
				t.Fatalf("decoding saved file: %v", err)
			}
			if cfg.Width != tt.wantW || cfg.Height != tt.wantH {
				t.Errorf("saved size = %dx%d, want %dx%d", cfg.Width, cfg.Height, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestSaveAvatar_RejectsInvalidInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data []byte
	}{
		{"not an image", []byte("hello, this is text")},
		{"too large", make([]byte, maxAvatarInputBytes+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			url, err := saveAvatar(dir, tt.data, "user", 3, 100, 100, false)
			if err == nil {
				t.Fatalf("saveAvatar = %q, want an error", url)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "user", "3.jpg")); !os.IsNotExist(statErr) {
				t.Errorf("file written despite error (stat err %v)", statErr)
			}
		})
	}
}
