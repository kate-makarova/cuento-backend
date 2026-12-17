package Services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// writeFiles creates each file (relative path → content) under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// readArchive returns the archive's regular files (name → content) and its directory names.
func readArchive(t *testing.T, r io.Reader) (map[string]string, []string) {
	t.Helper()
	gz, err := gzip.NewReader(r)
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	var dirs []string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, dirs
		}
		if err != nil {
			t.Fatalf("reading tar: %v", err)
		}
		if hdr.Typeflag == tar.TypeDir {
			dirs = append(dirs, hdr.Name)
			continue
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[hdr.Name] = string(content)
	}
}

func TestWriteForumFilesArchive_Contents(t *testing.T) {
	t.Parallel()
	publicFiles := map[string]string{
		"main_style.css":                     "main",
		"main_style_2026-01-15_14-30-00.css": "old main",
		"custom_style.css":                   "custom",
		"favicon.ico":                        "icon",
		"index.html":                         "build",
		"main-ABC123.js":                     "build",
		"other.css":                          "build",
		"assets/logo.png":                    "logo",
		"assets/fonts/a.woff2":               "font",
		"assets/.DS_Store":                   "mac",
		"assets/._logo.png":                  "mac",
		"reactions/heart.png":                "heart",
		"avatars/user/2.jpg":                 "avatar",
		"media/build.svg":                    "build",
	}
	tests := []struct {
		name      string
		external  map[string]string // files in a separate avatar dir; nil = PublicDir/avatars
		want      []string
		wantDirs  []string
		symlinked bool
	}{
		{
			name: "avatars in the public directory",
			want: []string{
				"assets/fonts/a.woff2", "assets/logo.png", "avatars/user/2.jpg", "custom_style.css",
				"favicon.ico", "main_style.css", "main_style_2026-01-15_14-30-00.css", "reactions/heart.png",
			},
			wantDirs: []string{"assets/", "assets/fonts/", "avatars/", "avatars/user/", "reactions/"},
		},
		{
			name:     "avatars outside the public directory are stored under avatars/",
			external: map[string]string{"character/7.jpg": "external avatar"},
			want: []string{
				"assets/fonts/a.woff2", "assets/logo.png", "avatars/character/7.jpg", "custom_style.css",
				"favicon.ico", "main_style.css", "main_style_2026-01-15_14-30-00.css", "reactions/heart.png",
			},
			wantDirs: []string{"assets/", "assets/fonts/", "avatars/", "avatars/character/", "reactions/"},
		},
		{
			name:      "symlinks are left out",
			symlinked: true,
			want: []string{
				"assets/fonts/a.woff2", "assets/logo.png", "avatars/user/2.jpg", "custom_style.css",
				"favicon.ico", "main_style.css", "main_style_2026-01-15_14-30-00.css", "reactions/heart.png",
			},
			wantDirs: []string{"assets/", "assets/fonts/", "avatars/", "avatars/user/", "reactions/"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			publicDir := t.TempDir()
			writeFiles(t, publicDir, publicFiles)
			avatarDir := filepath.Join(publicDir, "avatars")
			if tt.external != nil {
				avatarDir = t.TempDir()
				writeFiles(t, avatarDir, tt.external)
			}
			if tt.symlinked {
				secret := filepath.Join(t.TempDir(), "secret.txt")
				writeFiles(t, filepath.Dir(secret), map[string]string{"secret.txt": "secret"})
				for _, link := range []string{"main_style_link.css", "assets/link.txt"} {
					if err := os.Symlink(secret, filepath.Join(publicDir, link)); err != nil {
						t.Fatal(err)
					}
				}
			}

			var buf bytes.Buffer
			if err := WriteForumFilesArchive(&buf, publicDir, avatarDir); err != nil {
				t.Fatalf("WriteForumFilesArchive: %v", err)
			}
			files, dirs := readArchive(t, &buf)

			var names []string
			for name := range files {
				names = append(names, name)
			}
			slices.Sort(names)
			if !slices.Equal(names, tt.want) {
				t.Errorf("files = %v, want %v", names, tt.want)
			}
			if !slices.Equal(dirs, tt.wantDirs) {
				t.Errorf("dirs = %v, want %v", dirs, tt.wantDirs)
			}
			if files["main_style.css"] != "main" || files["assets/logo.png"] != "logo" {
				t.Errorf("file content not kept: %q, %q", files["main_style.css"], files["assets/logo.png"])
			}
		})
	}
}

func TestWriteForumFilesArchive_MissingDirectories(t *testing.T) {
	t.Parallel()
	publicDir := t.TempDir()
	writeFiles(t, publicDir, map[string]string{"main_style.css": "main"})

	var buf bytes.Buffer
	if err := WriteForumFilesArchive(&buf, publicDir, filepath.Join(publicDir, "avatars")); err != nil {
		t.Fatalf("WriteForumFilesArchive: %v", err)
	}
	files, dirs := readArchive(t, &buf)
	if len(files) != 1 || files["main_style.css"] != "main" || len(dirs) != 0 {
		t.Errorf("files = %v, dirs = %v; want only main_style.css", files, dirs)
	}
}

func TestWriteForumFilesArchive_MissingPublicDir(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing")
	if err := WriteForumFilesArchive(io.Discard, missing, filepath.Join(missing, "avatars")); err == nil {
		t.Error("expected an error for a missing public directory")
	}
}

func newArchiveTestSite(t *testing.T) *Site {
	t.Helper()
	publicDir := filepath.Join(t.TempDir(), "public")
	writeFiles(t, publicDir, map[string]string{"main_style.css": "first"})
	site := NewSite(SiteConfig{PublicDir: publicDir})
	t.Cleanup(func() { site.Stop(5 * time.Second) })
	return site
}

func waitForArchive(t *testing.T, site *Site) FilesArchiveStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status, err := GetFilesArchiveStatus(site)
		if err != nil {
			t.Fatal(err)
		}
		if !status.Running {
			return status
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("archive generation did not finish")
	return FilesArchiveStatus{}
}

func archivedStylesheet(t *testing.T, site *Site) string {
	t.Helper()
	f, err := os.Open(site.FilesArchivePath())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	files, _ := readArchive(t, f)
	return files["main_style.css"]
}

func TestStartFilesArchive_GeneratesAndReplaces(t *testing.T) {
	t.Parallel()
	site := newArchiveTestSite(t)

	status, err := GetFilesArchiveStatus(site)
	if err != nil || status.Exists || status.Running {
		t.Fatalf("before generating: status = %+v, err = %v", status, err)
	}

	if err := StartFilesArchive(site); err != nil {
		t.Fatal(err)
	}
	status = waitForArchive(t, site)
	if !status.Exists || status.Error != "" || status.Stale || status.SizeBytes == 0 {
		t.Fatalf("after generating: status = %+v", status)
	}
	if got := archivedStylesheet(t, site); got != "first" {
		t.Errorf("archived main_style.css = %q, want first", got)
	}

	writeFiles(t, site.PublicDir, map[string]string{"main_style.css": "second"})
	if err := StartFilesArchive(site); err != nil {
		t.Fatal(err)
	}
	waitForArchive(t, site)
	if got := archivedStylesheet(t, site); got != "second" {
		t.Errorf("regenerated main_style.css = %q, want second", got)
	}
	if _, err := os.Stat(partialPath(site.FilesArchivePath())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial file left behind: %v", err)
	}
}

func TestStartFilesArchive_FailureKeepsStoredArchive(t *testing.T) {
	t.Parallel()
	site := newArchiveTestSite(t)
	if err := StartFilesArchive(site); err != nil {
		t.Fatal(err)
	}
	waitForArchive(t, site)

	if err := os.RemoveAll(site.PublicDir); err != nil {
		t.Fatal(err)
	}
	if err := StartFilesArchive(site); err != nil {
		t.Fatal(err)
	}
	status := waitForArchive(t, site)
	if status.Error == "" {
		t.Error("a failed generation reported no error")
	}
	if !status.Exists {
		t.Fatal("the stored archive was removed by a failed generation")
	}
	if got := archivedStylesheet(t, site); got != "first" {
		t.Errorf("stored main_style.css = %q, want first", got)
	}
	if _, err := os.Stat(partialPath(site.FilesArchivePath())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial file left behind: %v", err)
	}

	writeFiles(t, site.PublicDir, map[string]string{"main_style.css": "third"})
	if err := StartFilesArchive(site); err != nil {
		t.Fatal(err)
	}
	if status := waitForArchive(t, site); status.Error != "" {
		t.Errorf("error kept after a successful generation: %q", status.Error)
	}
}

func TestStartFilesArchive_OneAtATime(t *testing.T) {
	t.Parallel()
	site := newArchiveTestSite(t)
	site.filesArchive.running = true // a generation in progress
	if err := StartFilesArchive(site); !errors.Is(err, ErrFilesArchiveRunning) {
		t.Errorf("err = %v, want ErrFilesArchiveRunning", err)
	}
}

func TestGetFilesArchiveStatus_Stale(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		age  time.Duration
		want bool
	}{
		{"fresh", time.Hour, false},
		{"just under a day", 23 * time.Hour, false},
		{"over a day", 25 * time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			site := newArchiveTestSite(t)
			path := site.FilesArchivePath()
			writeFiles(t, filepath.Dir(path), map[string]string{filepath.Base(path): "archive"})
			created := time.Now().Add(-tt.age)
			if err := os.Chtimes(path, created, created); err != nil {
				t.Fatal(err)
			}
			status, err := GetFilesArchiveStatus(site)
			if err != nil {
				t.Fatal(err)
			}
			if status.Stale != tt.want {
				t.Errorf("stale = %v, want %v", status.Stale, tt.want)
			}
			if status.CreatedAt.Sub(created).Abs() > time.Second {
				t.Errorf("created = %v, want %v", status.CreatedAt, created)
			}
		})
	}
}

func TestRemovePartialFilesArchive(t *testing.T) {
	t.Parallel()
	site := newArchiveTestSite(t)
	path := site.FilesArchivePath()
	writeFiles(t, filepath.Dir(path), map[string]string{
		filepath.Base(path):              "complete",
		filepath.Base(partialPath(path)): "interrupted",
	})

	RemovePartialFilesArchive(site)
	RemovePartialFilesArchive(site) // nothing left to remove is fine

	if _, err := os.Stat(partialPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial file kept: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("complete archive removed: %v", err)
	}
}

func TestIsForumTopLevelFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		want bool
	}{
		{"favicon.ico", true},
		{"main_style.css", true},
		{"custom_style.css", true},
		{"main_style_2026-01-15_14-30-00.css", true},
		{"custom_style_2026-01-15_14-30-00.css", true},
		{"index.html", false},
		{"other.css", false},
		{"main_style.css.bak", false},
		{"main_style/evil.css", false},
		{"favicon.png", false},
	}
	for _, tt := range tests {
		if got := IsForumTopLevelFile(tt.name); got != tt.want {
			t.Errorf("IsForumTopLevelFile(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}
