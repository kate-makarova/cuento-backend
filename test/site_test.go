package test

import (
	"cuento-backend/src/EventHandlers"
	"cuento-backend/src/Services"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Pruning used to delete old versions from ./public while uploads write to the public directory,
// so archived CSS versions were never removed from disk.
func TestPruneStaticFileVersions_DeletesFromSitePublicDir(t *testing.T) {
	f := newFixture(t)
	site := Services.SiteFor(f.db)
	previousDir := site.PublicDir
	site.PublicDir = t.TempDir()
	t.Cleanup(func() { site.PublicDir = previousDir })

	// default_tables.sql already has main_style.css dated 2026-03-01.
	archived := map[string]string{
		"main_style_2026-01-01_00-00-00.css": "2026-01-01 00:00:00",
		"main_style_2026-01-02_00-00-00.css": "2026-01-02 00:00:00",
		"main_style_2026-01-03_00-00-00.css": "2026-01-03 00:00:00",
		"main_style_2026-01-04_00-00-00.css": "2026-01-04 00:00:00",
	}
	for name, date := range archived {
		f.exec(t, "INSERT INTO static_files (file_name, file_created_date, file_type) VALUES (?, ?, 'main_style.css')", name, date)
	}
	for _, name := range append([]string{"main_style.css"}, keys(archived)...) {
		if err := os.WriteFile(filepath.Join(site.PublicDir, name), []byte("body{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	EventHandlers.PruneStaticFileVersions(f.db, "main_style.css")

	kept := []string{"main_style.css", "main_style_2026-01-04_00-00-00.css", "main_style_2026-01-03_00-00-00.css"}
	deleted := []string{"main_style_2026-01-02_00-00-00.css", "main_style_2026-01-01_00-00-00.css"}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(site.PublicDir, name)); err != nil {
			t.Errorf("%s was deleted from disk, want kept: %v", name, err)
		}
		if n := f.count(t, "SELECT COUNT(*) FROM static_files WHERE file_name = ?", name); n != 1 {
			t.Errorf("%s has %d rows, want 1", name, n)
		}
	}
	for _, name := range deleted {
		if _, err := os.Stat(filepath.Join(site.PublicDir, name)); !os.IsNotExist(err) {
			t.Errorf("%s still on disk, want deleted (stat err: %v)", name, err)
		}
		if n := f.count(t, "SELECT COUNT(*) FROM static_files WHERE file_name = ?", name); n != 0 {
			t.Errorf("%s has %d rows, want 0", name, n)
		}
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Forum files must be written under the site's PublicDir. A hard-coded path would write every
// forum's uploads into one shared directory.
func TestNoHardcodedPublicPaths(t *testing.T) {
	forbidden := regexp.MustCompile(`"(\./)?\.\./frontend|"\./public"`)
	allowed := map[string]bool{filepath.Join("..", "src", "Services", "site_resolver.go"): true}

	var files []string
	_ = filepath.Walk(filepath.Join("..", "src"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	files = append(files, filepath.Join("..", "main.go"))
	if len(files) < 50 {
		t.Fatalf("found only %d source files; is the test running from the test directory?", len(files))
	}

	for _, path := range files {
		if allowed[path] {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if forbidden.MatchString(line) {
				t.Errorf("%s:%d hard-codes a public directory; use Services.SiteFor(db).PublicDir: %s", path, i+1, strings.TrimSpace(line))
			}
		}
	}
}
