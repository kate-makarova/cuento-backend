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
	"strconv"
	"strings"
	"time"
)

// BackupStorageProvider is the interface backup targets must implement.
// Swap Google Drive for any other provider (S3, Backblaze, etc.) by
// implementing this interface and returning it from resolveBackupProvider.
type BackupStorageProvider interface {
	Upload(filename string, data []byte) error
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

// resolveBackupProvider returns the configured provider, or nil if none is set up.
func resolveBackupProvider(db *sql.DB) BackupStorageProvider {
	settings, err := GetBackupSettings(db)
	if err != nil || settings.GdriveClientID == "" || settings.GdriveRefreshToken == "" {
		return nil
	}
	return NewGDriveProvider(db)
}

func StartBackupScheduler(db *sql.DB) {
	SiteFor(db).Go(func(ctx context.Context) {
		runScheduledBackupIfDue(db)
		runEvery(ctx, time.Hour, func() { runScheduledBackupIfDue(db) })
	})
}

func runScheduledBackupIfDue(db *sql.DB) {
	settings, err := GetBackupSettings(db)
	if err != nil {
		Logging.Errorf(InstanceOf(db), "Backup scheduler: failed to read settings: %v", err)
		return
	}
	if !settings.GdriveEnabled {
		return
	}
	frequency := settings.GdriveFrequency
	if frequency == "" {
		frequency = "daily"
	}

	due := settings.GdriveLastRun == nil
	if !due {
		now := time.Now().UTC()
		lastRun := settings.GdriveLastRun.UTC()
		switch frequency {
		case "daily":
			due = now.Sub(lastRun) >= 24*time.Hour
		case "weekly":
			due = now.Sub(lastRun) >= 7*24*time.Hour
		case "monthly":
			due = now.Year() > lastRun.Year() || now.Month() > lastRun.Month()
		}
	}

	if !due {
		return
	}
	Logging.Infof(InstanceOf(db), "Backup scheduler: starting %s backup", frequency)
	if err := RunCloudBackup(db); err != nil {
		Logging.Errorf(InstanceOf(db), "Backup scheduler: backup failed: %v", err)
	} else {
		Logging.Infof(InstanceOf(db), "Backup scheduler: backup completed successfully")
	}
}

func RunCloudBackup(db *sql.DB) error {
	provider := resolveBackupProvider(db)
	if provider == nil {
		return fmt.Errorf("no backup provider configured")
	}

	keepStr, _ := GetBackupSetting("gdrive_backup_keep", db)
	keep := 5
	if n, err := strconv.Atoi(keepStr); err == nil && n > 0 {
		keep = n
	}

	Logging.Infof(InstanceOf(db), "Backup scheduler: dumping database")
	var buf bytes.Buffer
	if err := MysqldumpToWriter(db, &buf); err != nil {
		return fmt.Errorf("mysqldump: %w", err)
	}
	Logging.Infof(InstanceOf(db), "Backup scheduler: dump size %d bytes", buf.Len())

	filename := fmt.Sprintf("backup_%s.sql", time.Now().UTC().Format("2006-01-02_15-04-05"))
	Logging.Infof(InstanceOf(db), "Backup scheduler: uploading %s", filename)
	if err := provider.Upload(filename, buf.Bytes()); err != nil {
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
