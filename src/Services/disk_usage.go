package Services

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cuento-backend/src/Logging"
)

// Disk usage of the filesystem that holds the server's files, broken down by what owns the
// space. Walking directories is slow, so a background job measures every diskUsageInterval and
// the dashboards read the last result.

const diskUsageInterval = 15 * time.Minute

// Owners of space shared by every forum on the server.
const (
	DiskLogs    = "logs"
	DiskSearch  = "search"
	DiskBackups = "backups"
)

// Slice keys besides the shared owners.
const (
	DiskDatabase = "database"
	DiskFiles    = "files"
	DiskOther    = "other"
	DiskFree     = "free"
)

// diskRoot is the directory whose filesystem is measured: the backend's working directory,
// which also holds the logs.
const diskRoot = "."

// SiteDiskUsage is one forum's share: its database and its uploaded files.
type SiteDiskUsage struct {
	Name     string
	Database uint64
	Files    uint64
}

// DiskUsage is one measurement. Space that no owner accounts for (the system, MariaDB's own
// files, anything on another filesystem or unreadable) is Other.
type DiskUsage struct {
	MeasuredAt time.Time
	Total      uint64
	Free       uint64
	Sites      []SiteDiskUsage
	Shared     map[string]uint64
}

// DiskSlice is one part of the pie.
type DiskSlice struct {
	Key   string `json:"key"`
	Bytes uint64 `json:"bytes"`
}

// Other is the used space no owner accounts for.
func (u *DiskUsage) Other() uint64 {
	used := u.Total - min(u.Free, u.Total)
	var owned uint64
	for _, s := range u.Sites {
		owned += s.Database + s.Files
	}
	for _, b := range u.Shared {
		owned += b
	}
	if owned >= used {
		return 0
	}
	return used - owned
}

// Slices breaks the disk down by owner, all forums together: database, files, the shared
// owners, other and free. Owners with no space are left out.
func (u *DiskUsage) Slices() []DiskSlice {
	var database, files uint64
	for _, s := range u.Sites {
		database += s.Database
		files += s.Files
	}
	return u.SlicesWith([]DiskSlice{{DiskDatabase, database}, {DiskFiles, files}})
}

// SlicesWith appends the shared owners (in the order the dashboards colour them), other and
// free to owners (for callers that group the
// forums their own way) and drops owners with no space.
func (u *DiskUsage) SlicesWith(owners []DiskSlice) []DiskSlice {
	all := append(append([]DiskSlice(nil), owners...),
		DiskSlice{DiskLogs, u.Shared[DiskLogs]},
		DiskSlice{DiskSearch, u.Shared[DiskSearch]},
		DiskSlice{DiskBackups, u.Shared[DiskBackups]},
		DiskSlice{DiskOther, u.Other()},
	)
	slices := make([]DiskSlice, 0, len(all)+1)
	for _, s := range all {
		if s.Bytes > 0 {
			slices = append(slices, s)
		}
	}
	return append(slices, DiskSlice{DiskFree, u.Free})
}

var (
	latestDiskUsage atomic.Pointer[DiskUsage]

	sharedDiskDirsMu sync.Mutex
	sharedDiskDirs   = map[string][]string{
		DiskLogs:   {"logs"},
		DiskSearch: {envOr("SONIC_DATA_DIR", "/var/lib/sonic"), envOr("QDRANT_DATA_DIR", "/var/lib/qdrant")},
	}
)

func envOr(name, fallback string) string {
	if v := strings.TrimRight(os.Getenv(name), "/"); v != "" {
		return v
	}
	return fallback
}

// AddSharedDiskDir counts dir towards a shared owner (for example the platform's dumps as
// DiskBackups) from the next measurement on.
func AddSharedDiskDir(owner, dir string) {
	sharedDiskDirsMu.Lock()
	defer sharedDiskDirsMu.Unlock()
	for _, d := range sharedDiskDirs[owner] {
		if d == dir {
			return
		}
	}
	sharedDiskDirs[owner] = append(sharedDiskDirs[owner], dir)
}

func sharedDirsSnapshot() map[string][]string {
	sharedDiskDirsMu.Lock()
	defer sharedDiskDirsMu.Unlock()
	snapshot := make(map[string][]string, len(sharedDiskDirs))
	for owner, dirs := range sharedDiskDirs {
		snapshot[owner] = append([]string(nil), dirs...)
	}
	return snapshot
}

// LatestDiskUsage returns the last measurement, or nil before the first one finishes.
func LatestDiskUsage() *DiskUsage {
	return latestDiskUsage.Load()
}

// StartDiskUsageMonitor measures now and then every diskUsageInterval, in the background.
func StartDiskUsageMonitor() {
	go func() {
		for {
			RefreshDiskUsage()
			time.Sleep(diskUsageInterval)
		}
	}()
}

// RefreshDiskUsage measures now and keeps the result for LatestDiskUsage.
func RefreshDiskUsage() {
	usage, err := MeasureDiskUsage(diskRoot, AllSites(), sharedDirsSnapshot())
	if err != nil {
		Logging.Errorf("", "Disk usage: %v", err)
		return
	}
	latestDiskUsage.Store(&usage)
}

// MeasureDiskUsage measures the filesystem holding root. Directories and databases on another
// filesystem are not counted, so every owner is a part of this filesystem.
func MeasureDiskUsage(root string, sites []*Site, shared map[string][]string) (DiskUsage, error) {
	total, free, dev, err := filesystemOf(root)
	if err != nil {
		return DiskUsage{}, err
	}
	usage := DiskUsage{MeasuredAt: time.Now(), Total: total, Free: free, Shared: map[string]uint64{}}
	for _, site := range sites {
		usage.Sites = append(usage.Sites, SiteDiskUsage{
			Name:     site.Name,
			Database: databaseBytesOn(site.DB, dev),
			Files:    DirsBytes(dev, site.PublicDir, site.AvatarDir),
		})
	}
	for owner, dirs := range shared {
		usage.Shared[owner] = DirsBytes(dev, dirs...)
	}
	return usage, nil
}

// filesystemOf returns the size and the space available to the server of the filesystem
// holding path, and its device id.
func filesystemOf(path string) (total, free, dev uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, 0, err
	}
	dev, ok := deviceOf(path)
	if !ok {
		return 0, 0, 0, os.ErrNotExist
	}
	bsize := uint64(st.Bsize)
	return uint64(st.Blocks) * bsize, uint64(st.Bavail) * bsize, dev, nil
}

func deviceOf(path string) (uint64, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// DirsBytes returns the disk space taken by the files under dirs that are on device dev.
// A directory inside another one is counted once; unreadable parts are skipped.
func DirsBytes(dev uint64, dirs ...string) uint64 {
	var total uint64
	for _, dir := range outermostDirs(dirs) {
		if d, ok := deviceOf(dir); !ok || d != dev {
			continue
		}
		_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable: its space stays in Other
			}
			info, err := entry.Info()
			if err != nil {
				return nil
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || uint64(st.Dev) != dev {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if info.Mode().IsRegular() {
				total += uint64(st.Blocks) * 512
			}
			return nil
		})
	}
	return total
}

// outermostDirs drops empty paths, duplicates and directories inside another one in dirs.
func outermostDirs(dirs []string) []string {
	var abs []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if a, err := filepath.Abs(d); err == nil {
			abs = append(abs, a)
		}
	}
	var out []string
	for i, d := range abs {
		inside := false
		for j, other := range abs {
			if i == j {
				continue
			}
			if (d == other && j < i) || strings.HasPrefix(d, other+string(filepath.Separator)) {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, d)
		}
	}
	return out
}

// databaseBytesOn returns the size of db's tables if MariaDB keeps its files on device dev,
// and 0 otherwise (for example when MariaDB runs in a container).
func databaseBytesOn(db *sql.DB, dev uint64) uint64 {
	if db == nil {
		return 0
	}
	dataDir, size, err := DatabaseSize(db)
	if err != nil {
		LogDBError(db, "measuring database size", err)
		return 0
	}
	if d, ok := deviceOf(dataDir); !ok || d != dev {
		return 0
	}
	return size
}

// DatabaseSize returns MariaDB's data directory and the size of the tables and indexes of the
// connection's own database.
func DatabaseSize(db *sql.DB) (dataDir string, size uint64, err error) {
	err = db.QueryRow(`SELECT @@datadir, COALESCE(SUM(data_length + index_length), 0)
		FROM information_schema.TABLES WHERE table_schema = DATABASE()`).Scan(&dataDir, &size)
	return dataDir, size, err
}
