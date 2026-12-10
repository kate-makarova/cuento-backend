package Services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

const gdriveFolderName = "Cuento Backups"

// GDriveCredentials are what GDriveProvider needs to reach a Drive: an OAuth2 client and a
// refresh token for the account that owns the storage, and optionally a folder to use instead
// of the "Cuento Backups" folder.
type GDriveCredentials struct {
	ClientID     string
	ClientSecret string
	RefreshToken string
	FolderID     string
}

// Complete reports whether the credentials can reach a Drive.
func (c GDriveCredentials) Complete() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.RefreshToken != ""
}

// GDriveProvider implements BackupStorageProvider using Google Drive.
type GDriveProvider struct {
	creds GDriveCredentials
}

func NewGDriveProvider(creds GDriveCredentials) *GDriveProvider {
	return &GDriveProvider{creds: creds}
}

// Upload stores the content read from r as filename and returns the new file's ID. The
// content is streamed in chunks, so r can be larger than memory.
func (p *GDriveProvider) Upload(filename string, r io.Reader) (string, error) {
	svc, err := p.service()
	if err != nil {
		return "", err
	}
	folderID, err := p.backupFolderID(svc)
	if err != nil {
		return "", err
	}
	f, err := svc.Files.Create(&drive.File{
		Name:    filename,
		Parents: []string{folderID},
	}).SupportsAllDrives(true).Fields("id").Media(r).Do()
	if err != nil {
		return "", fmt.Errorf("upload %s: %w", filename, err)
	}
	return f.Id, nil
}

func (p *GDriveProvider) ListBackups() ([]BackupFile, error) {
	svc, err := p.service()
	if err != nil {
		return nil, err
	}
	folderID, err := p.backupFolderID(svc)
	if err != nil {
		return nil, err
	}
	q := fmt.Sprintf("'%s' in parents and trashed = false", folderID)
	list, err := svc.Files.List().Q(q).Fields("files(id,name,createdTime)").OrderBy("createdTime desc").
		SupportsAllDrives(true).IncludeItemsFromAllDrives(true).Do()
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}
	files := make([]BackupFile, 0, len(list.Files))
	for _, f := range list.Files {
		t, _ := time.Parse(time.RFC3339, f.CreatedTime)
		files = append(files, BackupFile{ID: f.Id, Name: f.Name, CreatedTime: t})
	}
	return files, nil
}

func (p *GDriveProvider) Download(fileID string) (io.ReadCloser, string, error) {
	svc, err := p.service()
	if err != nil {
		return nil, "", err
	}
	meta, err := svc.Files.Get(fileID).Fields("name").Do()
	if err != nil {
		return nil, "", fmt.Errorf("get file metadata: %w", err)
	}
	resp, err := svc.Files.Get(fileID).Download()
	if err != nil {
		return nil, "", fmt.Errorf("download file: %w", err)
	}
	return resp.Body, meta.Name, nil
}

// Delete removes a file. A file that is already gone counts as deleted.
func (p *GDriveProvider) Delete(fileID string) error {
	svc, err := p.service()
	if err != nil {
		return err
	}
	return deleteDriveFile(svc, fileID)
}

func deleteDriveFile(svc *drive.Service, fileID string) error {
	err := svc.Files.Delete(fileID).SupportsAllDrives(true).Do()
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) && apiErr.Code == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete file %s: %w", fileID, err)
	}
	return nil
}

// Prune deletes all but the keep newest files of the backup folder. It tries every file and
// returns the errors of those it could not delete.
func (p *GDriveProvider) Prune(keep int) error {
	if keep <= 0 {
		return nil
	}
	svc, err := p.service()
	if err != nil {
		return err
	}
	folderID, err := p.backupFolderID(svc)
	if err != nil {
		return err
	}
	q := fmt.Sprintf("'%s' in parents and trashed = false", folderID)
	list, err := svc.Files.List().Q(q).Fields("files(id,name)").OrderBy("createdTime desc").
		SupportsAllDrives(true).IncludeItemsFromAllDrives(true).Do()
	if err != nil {
		return fmt.Errorf("list backups for pruning: %w", err)
	}
	if len(list.Files) <= keep {
		return nil
	}
	var errs []error
	for _, f := range list.Files[keep:] {
		if err := deleteDriveFile(svc, f.Id); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (p *GDriveProvider) service() (*drive.Service, error) {
	if !p.creds.Complete() {
		return nil, fmt.Errorf("google drive oauth2 credentials not configured")
	}
	cfg := &oauth2.Config{
		ClientID:     p.creds.ClientID,
		ClientSecret: p.creds.ClientSecret,
		Scopes:       []string{drive.DriveScope},
		Endpoint:     google.Endpoint,
	}
	token := &oauth2.Token{RefreshToken: p.creds.RefreshToken}
	svc, err := drive.NewService(context.Background(),
		option.WithTokenSource(cfg.TokenSource(context.Background(), token)),
	)
	if err != nil {
		return nil, fmt.Errorf("create drive service: %w", err)
	}
	return svc, nil
}

// backupFolderID returns the configured folder ID if one is set, otherwise searches for (and
// creates) a "Cuento Backups" folder in the account's Drive.
func (p *GDriveProvider) backupFolderID(svc *drive.Service) (string, error) {
	if p.creds.FolderID != "" {
		return p.creds.FolderID, nil
	}
	q := fmt.Sprintf("name = '%s' and mimeType = 'application/vnd.google-apps.folder' and trashed = false", gdriveFolderName)
	list, err := svc.Files.List().Q(q).Fields("files(id)").
		SupportsAllDrives(true).IncludeItemsFromAllDrives(true).Do()
	if err != nil {
		return "", fmt.Errorf("search backup folder: %w", err)
	}
	if len(list.Files) > 0 {
		return list.Files[0].Id, nil
	}
	folder, err := svc.Files.Create(&drive.File{
		Name:     gdriveFolderName,
		MimeType: "application/vnd.google-apps.folder",
	}).SupportsAllDrives(true).Fields("id").Do()
	if err != nil {
		return "", fmt.Errorf("create backup folder: %w", err)
	}
	return folder.Id, nil
}
