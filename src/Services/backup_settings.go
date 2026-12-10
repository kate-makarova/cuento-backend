package Services

import (
	"database/sql"
	"time"
)

type BackupSettingsRow struct {
	GdriveEnabled      bool
	GdriveFrequency    string
	GdriveKeep         int
	GdriveLastRun      *time.Time
	GdriveFolderID     string
	GdriveClientID     string
	GdriveClientSecret string
	GdriveRefreshToken string
}

func GetBackupSettings(db *sql.DB) (BackupSettingsRow, error) {
	var row BackupSettingsRow
	var folderID, clientID, clientSecret, refreshToken sql.NullString
	var lastRun sql.NullTime
	err := db.QueryRow(`
		SELECT gdrive_enabled, gdrive_frequency, gdrive_keep, gdrive_last_run,
		       gdrive_folder_id, gdrive_client_id, gdrive_client_secret, gdrive_refresh_token
		FROM backup_settings WHERE id = 1`).
		Scan(&row.GdriveEnabled, &row.GdriveFrequency, &row.GdriveKeep, &lastRun,
			&folderID, &clientID, &clientSecret, &refreshToken)
	if err != nil {
		return row, err
	}
	row.GdriveFolderID = folderID.String
	row.GdriveClientID = clientID.String
	row.GdriveClientSecret = clientSecret.String
	row.GdriveRefreshToken = refreshToken.String
	if lastRun.Valid {
		row.GdriveLastRun = &lastRun.Time
	}
	return row, nil
}

func SaveBackupSettings(enabled bool, frequency string, keep int, folderID, clientID, clientSecret, refreshToken string, db *sql.DB) error {
	_, err := db.Exec(`
		UPDATE backup_settings
		SET gdrive_enabled       = ?,
		    gdrive_frequency     = ?,
		    gdrive_keep          = ?,
		    gdrive_folder_id     = ?,
		    gdrive_client_id     = ?,
		    gdrive_client_secret = ?,
		    gdrive_refresh_token = ?
		WHERE id = 1`, enabled, frequency, keep, folderID, clientID, clientSecret, refreshToken)
	return err
}

// Credentials returns what a GDriveProvider needs from these settings.
func (r BackupSettingsRow) Credentials() GDriveCredentials {
	return GDriveCredentials{
		ClientID:     r.GdriveClientID,
		ClientSecret: r.GdriveClientSecret,
		RefreshToken: r.GdriveRefreshToken,
		FolderID:     r.GdriveFolderID,
	}
}
