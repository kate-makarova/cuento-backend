package EventHandlers

import (
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"os"
	"path/filepath"
)

func RegisterStaticFileEventHandlers() {
	Events.Subscribe(Events.StaticFileUploaded, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.StaticFileUploadedEvent)
		if !ok {
			return
		}
		PruneStaticFileVersions(db, event.FileType)
	})
}

// PruneStaticFileVersions keeps the 3 newest versions of a static file type and deletes the
// older ones from the site's public directory and from the database.
func PruneStaticFileVersions(db *sql.DB, fileType string) {
	rows, err := db.Query(
		"SELECT file_name FROM static_files WHERE file_type = ? ORDER BY file_created_date DESC",
		fileType,
	)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error querying static files for cleanup: %v", err)
		return
	}
	defer rows.Close()

	var fileNames []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			continue
		}
		fileNames = append(fileNames, name)
	}

	if len(fileNames) <= 3 {
		return
	}

	publicDir := Services.SiteFor(db).PublicDir
	for _, name := range fileNames[3:] {
		path := filepath.Join(publicDir, name)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			Logging.Errorf(Services.InstanceOf(db), "Error deleting static file %s: %v", name, err)
		}
		if _, err := db.Exec("DELETE FROM static_files WHERE file_name = ?", name); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error deleting static file record %s: %v", name, err)
		}
	}
}
