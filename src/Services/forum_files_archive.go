package Services

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"cuento-backend/src/Logging"
)

// A forum's files archive holds the files admins and users uploaded, laid out as in the public
// directory: the stylesheets (archived versions too) and favicon.ico at the top, plus the
// upload directories. It is the archive the platform's forum import takes. Files that ship with
// the frontend build are left out.

// ForumFileSubdirs are the upload directories of a forum's files archive.
var ForumFileSubdirs = []string{"assets", "avatars", "reactions"}

// forumStylesheetName matches the stylesheets and their archived versions.
var forumStylesheetName = regexp.MustCompile(`^(main_style|custom_style)[A-Za-z0-9_.-]*\.css$`)

// IsForumTopLevelFile reports whether name, a file directly in the public directory, belongs in
// the archive: favicon.ico, or a stylesheet or an archived version of one.
func IsForumTopLevelFile(name string) bool {
	return name == "favicon.ico" || forumStylesheetName.MatchString(name)
}

// FilesArchiveStaleAfter is the age after which admins are told to regenerate the archive.
const FilesArchiveStaleAfter = 24 * time.Hour

// ErrFilesArchiveRunning is returned when an archive is requested while one is being made.
var ErrFilesArchiveRunning = errors.New("a files archive is already being generated")

// filesArchiveJob is the in-memory state of a site's archive generation.
type filesArchiveJob struct {
	mu      sync.Mutex
	running bool
	lastErr string
}

// FilesArchiveStatus describes a site's stored archive and its generation.
type FilesArchiveStatus struct {
	Exists    bool
	Running   bool
	CreatedAt time.Time
	SizeBytes int64
	Stale     bool
	// Error is why the last generation failed; empty after a success.
	Error string
}

// FilesArchivePath is where the site's files archive is stored: beside the public directory,
// so it is never served.
func (s *Site) FilesArchivePath() string {
	return filepath.Join(filepath.Dir(s.PublicDir), "files-archive", "files.tar.gz")
}

func partialPath(archivePath string) string {
	return archivePath + ".partial"
}

// GetFilesArchiveStatus reads the stored archive's date and size and the generation state.
func GetFilesArchiveStatus(site *Site) (FilesArchiveStatus, error) {
	site.filesArchive.mu.Lock()
	status := FilesArchiveStatus{Running: site.filesArchive.running, Error: site.filesArchive.lastErr}
	site.filesArchive.mu.Unlock()

	info, err := os.Stat(site.FilesArchivePath())
	if errors.Is(err, fs.ErrNotExist) {
		return status, nil
	}
	if err != nil {
		return status, fmt.Errorf("reading files archive: %w", err)
	}
	status.Exists = true
	status.CreatedAt = info.ModTime()
	status.SizeBytes = info.Size()
	status.Stale = time.Since(info.ModTime()) > FilesArchiveStaleAfter
	return status, nil
}

// StartFilesArchive generates the site's files archive in the background. The stored archive
// stays available until the new one is complete and replaces it; if generation fails, it is kept.
func StartFilesArchive(site *Site) error {
	job := &site.filesArchive
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.running {
		return ErrFilesArchiveRunning
	}
	job.running = true
	site.Go(func(_ context.Context) {
		err := buildFilesArchive(site)
		job.mu.Lock()
		defer job.mu.Unlock()
		job.running = false
		job.lastErr = ""
		if err != nil {
			job.lastErr = err.Error()
			Logging.Errorf(site.Name, "generating files archive: %v", err)
		}
	})
	return nil
}

// RemovePartialFilesArchive deletes what a generation interrupted by a restart left behind.
func RemovePartialFilesArchive(site *Site) {
	err := os.Remove(partialPath(site.FilesArchivePath()))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		Logging.Errorf(site.Name, "removing partial files archive: %v", err)
	}
}

// buildFilesArchive writes the archive next to the stored one and renames it over it.
func buildFilesArchive(site *Site) error {
	target := site.FilesArchivePath()
	if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(target), err)
	}
	partial := partialPath(target)
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		return fmt.Errorf("creating %s: %w", partial, err)
	}
	writeErr := WriteForumFilesArchive(f, site.PublicDir, site.AvatarDir)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		os.Remove(partial)
		return err
	}
	if err := os.Rename(partial, target); err != nil {
		os.Remove(partial)
		return fmt.Errorf("replacing %s: %w", target, err)
	}
	return nil
}

// WriteForumFilesArchive writes the forum's files as a tar.gz to w. Avatars are stored under
// avatars/ wherever avatarDir is. Missing directories are skipped.
func WriteForumFilesArchive(w io.Writer, publicDir, avatarDir string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := writeForumFiles(tw, publicDir, avatarDir); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("finishing tar: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("finishing gzip: %w", err)
	}
	return nil
}

func writeForumFiles(tw *tar.Writer, publicDir, avatarDir string) error {
	entries, err := os.ReadDir(publicDir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", publicDir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && IsForumTopLevelFile(name) {
			if err := addArchiveFile(tw, filepath.Join(publicDir, name), name); err != nil {
				return err
			}
		}
	}
	for _, sub := range ForumFileSubdirs {
		dir := filepath.Join(publicDir, sub)
		if sub == "avatars" {
			dir = avatarDir
		}
		if err := addArchiveDir(tw, dir, sub); err != nil {
			return err
		}
	}
	return nil
}

// addArchiveDir adds the directory tree at dir under the archive name prefix. Only regular files
// and directories are added; symlinks and macOS metadata files are skipped.
func addArchiveDir(tw *tar.Writer, dir, prefix string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		name := path.Join(prefix, filepath.ToSlash(rel))
		switch {
		case d.Name() == ".DS_Store" || strings.HasPrefix(d.Name(), "._"):
			return nil
		case d.IsDir():
			return addArchiveEntry(tw, p, name+"/", nil)
		case d.Type().IsRegular():
			return addArchiveFile(tw, p, name)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("archiving %s: %w", dir, err)
	}
	return nil
}

func addArchiveFile(tw *tar.Writer, p, name string) error {
	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("opening %s: %w", p, err)
	}
	defer f.Close()
	return addArchiveEntry(tw, p, name, f)
}

// addArchiveEntry writes the header for the file or directory at p as name, then its content.
func addArchiveEntry(tw *tar.Writer, p, name string, content io.Reader) error {
	info, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("reading %s: %w", p, err)
	}
	hdr, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("archiving %s: %w", p, err)
	}
	hdr.Name = name
	hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("archiving %s: %w", p, err)
	}
	if content == nil {
		return nil
	}
	// A file that grows while it is read must not overrun the size in its header.
	if _, err := io.Copy(tw, io.LimitReader(content, hdr.Size)); err != nil {
		return fmt.Errorf("archiving %s: %w", p, err)
	}
	return nil
}
