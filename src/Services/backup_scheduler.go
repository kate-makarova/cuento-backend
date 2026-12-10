package Services

import (
	"bytes"
	"context"
	"cuento-backend/config"
	"cuento-backend/src/Logging"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// BackupStorageProvider is the interface backup targets must implement.
// Swap Google Drive for any other provider (S3, Backblaze, etc.) by
// implementing this interface and using it in RunCloudBackup.
type BackupStorageProvider interface {
	// Upload stores the content of r as filename and returns the stored file's ID.
	Upload(filename string, r io.Reader) (string, error)
	ListBackups() ([]BackupFile, error)
	Download(fileID string) (io.ReadCloser, string, error)
	Prune(keep int) error
}

// BackupFile is a provider-agnostic description of a stored backup.
type BackupFile struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	CreatedTime time.Time `json:"created_time"`
}

func StartBackupScheduler(db *sql.DB) {
	SiteFor(db).Go(func(ctx context.Context) {
		runScheduledBackupIfDue(db)
		runEvery(ctx, time.Hour, func() { runScheduledBackupIfDue(db) })
	})
}

// BackupDue reports whether a scheduled backup with this frequency (daily, weekly or monthly;
// anything else counts as daily) is due at now, given the last one ran at lastRun (nil: never).
// Monthly backups are due once per calendar month, in UTC.
func BackupDue(frequency string, lastRun *time.Time, now time.Time) bool {
	if lastRun == nil {
		return true
	}
	last := lastRun.UTC()
	now = now.UTC()
	switch frequency {
	case "weekly":
		return now.Sub(last) >= 7*24*time.Hour
	case "monthly":
		return now.Year() > last.Year() || (now.Year() == last.Year() && now.Month() > last.Month())
	default:
		return now.Sub(last) >= 24*time.Hour
	}
}

func runScheduledBackupIfDue(db *sql.DB) {
	settings, err := GetBackupSettings(db)
	if err != nil {
		Logging.Errorf(InstanceOf(db), "Backup scheduler: failed to read settings: %v", err)
		return
	}
	if !settings.GdriveEnabled || !BackupDue(settings.GdriveFrequency, settings.GdriveLastRun, time.Now()) {
		return
	}
	Logging.Infof(InstanceOf(db), "Backup scheduler: starting %s backup", settings.GdriveFrequency)
	if err := RunCloudBackup(db); err != nil {
		Logging.Errorf(InstanceOf(db), "Backup scheduler: backup failed: %v", err)
	} else {
		Logging.Infof(InstanceOf(db), "Backup scheduler: backup completed successfully")
	}
}

func RunCloudBackup(db *sql.DB) error {
	settings, err := GetBackupSettings(db)
	if err != nil {
		return fmt.Errorf("read backup settings: %w", err)
	}
	creds := settings.Credentials()
	if !creds.Complete() {
		return fmt.Errorf("no backup provider configured")
	}
	var provider BackupStorageProvider = NewGDriveProvider(creds)
	keep := settings.GdriveKeep
	if keep < 1 {
		keep = 5
	}

	Logging.Infof(InstanceOf(db), "Backup scheduler: dumping database")
	var buf bytes.Buffer
	if err := MysqldumpToWriter(db, &buf); err != nil {
		return fmt.Errorf("mysqldump: %w", err)
	}
	Logging.Infof(InstanceOf(db), "Backup scheduler: dump size %d bytes", buf.Len())

	filename := fmt.Sprintf("backup_%s.sql", time.Now().UTC().Format("2006-01-02_15-04-05"))
	Logging.Infof(InstanceOf(db), "Backup scheduler: uploading %s", filename)
	if _, err := provider.Upload(filename, &buf); err != nil {
		return fmt.Errorf("upload: %w", err)
	}

	if _, err := db.Exec(`UPDATE backup_settings SET gdrive_last_run = ? WHERE id = 1`, time.Now().UTC()); err != nil {
		LogDBError(db, "updating backup_settings", err)
	}

	if err := provider.Prune(keep); err != nil {
		Logging.Errorf(InstanceOf(db), "Backup scheduler: prune failed: %v", err)
	}
	return nil
}

// MysqlRestoreFromReader loads an SQL dump into db.
func MysqlRestoreFromReader(db *sql.DB, r io.Reader) error {
	cfg := DatabaseConfig(db)
	if cfg == nil {
		return errUnknownDatabase
	}
	return MysqlLoadConfig(cfg, nil, r)
}

// MysqlLoadConfig runs the SQL read from r in the database cfg connects to, for databases the
// server has not opened. options are mysql client options, such as --sandbox.
func MysqlLoadConfig(cfg *config.DBConfig, options []string, r io.Reader) error {
	args := append(append([]string(nil), options...), cfg.Name)
	return runMysqlClient(cfg, "mysql", args, r, nil)
}

// MysqldumpToWriter writes an SQL dump of db.
func MysqldumpToWriter(db *sql.DB, w io.Writer) error {
	cfg := DatabaseConfig(db)
	if cfg == nil {
		return errUnknownDatabase
	}
	return MysqldumpConfig(cfg, w)
}

// MysqldumpConfig writes an SQL dump of the database cfg connects to, for databases the server
// has not opened.
func MysqldumpConfig(cfg *config.DBConfig, w io.Writer) error {
	return runMysqlClient(cfg, "mysqldump", []string{"--single-transaction", "--routines", "--triggers", cfg.Name}, nil, w)
}

var errUnknownDatabase = errors.New("no connection settings for this database")

// runMysqlClient runs a MariaDB client program for cfg. The password goes in a temporary option
// file only this process can read, not in the arguments, which every user on the server can
// see with ps. (MYSQL_PWD would hide it too, but then the client stops verifying the server's
// certificate.)
func runMysqlClient(cfg *config.DBConfig, name string, args []string, stdin io.Reader, stdout io.Writer) error {
	optionFile, err := writeClientOptionFile(cfg.Password)
	if err != nil {
		return err
	}
	defer os.Remove(optionFile)

	cmd := exec.Command(name, mysqlClientArgs(cfg, optionFile, args)...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", stderrBuf.String(), err)
	}
	return nil
}

// mysqlClientArgs lists a client's arguments; --defaults-extra-file must come first.
func mysqlClientArgs(cfg *config.DBConfig, optionFile string, args []string) []string {
	return append([]string{"--defaults-extra-file=" + optionFile, "-h", cfg.Host, "-P", cfg.Port, "-u", cfg.User}, args...)
}

// writeClientOptionFile writes a [client] option file holding password, readable by this user
// only, and returns its path. The caller removes it.
func writeClientOptionFile(password string) (string, error) {
	f, err := os.CreateTemp("", "cuento-mysql-*.cnf") // created with mode 0600
	if err != nil {
		return "", fmt.Errorf("creating MariaDB option file: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(clientOptions(password)); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("writing MariaDB option file: %w", err)
	}
	return f.Name(), nil
}

// clientOptions is the option file text; the quoted value keeps any character of the password.
func clientOptions(password string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(password)
	return "[client]\npassword=\"" + escaped + "\"\n"
}
