package Services

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"github.com/disintegration/imaging"
	"github.com/gabriel-vasile/mimetype"
	_ "golang.org/x/image/webp"
)

const maxAvatarInputBytes = 10 << 20 // 10 MB

var allowedAvatarMIMEs = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/bmp":  true,
	"image/webp": true,
}

func SaveUserAvatar(data []byte, userID int, db *sql.DB) (string, error) {
	wStr, _ := GetGlobalSetting("user_avatar_width", db)
	hStr, _ := GetGlobalSetting("user_avatar_height", db)
	lessStr, _ := GetGlobalSetting("user_avatar_less", db)
	w, _ := strconv.Atoi(wStr)
	h, _ := strconv.Atoi(hStr)
	return saveAvatar(SiteFor(db).AvatarDir, data, "user", userID, w, h, lessStr == "y")
}

func SaveCharacterAvatar(data []byte, characterID int, db *sql.DB) (string, error) {
	wStr, _ := GetGlobalSetting("character_avatar_width", db)
	hStr, _ := GetGlobalSetting("character_avatar_height", db)
	w, _ := strconv.Atoi(wStr)
	h, _ := strconv.Atoi(hStr)
	return saveAvatar(SiteFor(db).AvatarDir, data, "character", characterID, w, h, false)
}

func SaveCharacterProfileAvatar(data []byte, profileID int, db *sql.DB) (string, error) {
	wStr, _ := GetGlobalSetting("user_avatar_width", db)
	hStr, _ := GetGlobalSetting("user_avatar_height", db)
	w, _ := strconv.Atoi(wStr)
	h, _ := strconv.Atoi(hStr)
	return saveAvatar(SiteFor(db).AvatarDir, data, "character_profile", profileID, w, h, false)
}

func saveAvatar(avatarDir string, data []byte, subdir string, id int, width, height int, less bool) (string, error) {
	if _, err := checkImageInput(data); err != nil {
		return "", err
	}
	src, err := imaging.Decode(bytes.NewReader(data))
	if err != nil {
		return "", errors.New("invalid or corrupt image data")
	}

	bounds := src.Bounds()
	switch {
	case less && width > 0 && height > 0:
		if bounds.Dx() > width || bounds.Dy() > height {
			src = imaging.Fit(src, width, height, imaging.Lanczos)
		}
	case width > 0 && height > 0:
		src = imaging.Fill(src, width, height, imaging.Center, imaging.Lanczos)
	case width > 0:
		src = imaging.Resize(src, width, 0, imaging.Lanczos)
	case height > 0:
		src = imaging.Resize(src, 0, height, imaging.Lanczos)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 85}); err != nil {
		return "", errors.New("failed to encode image")
	}

	dir := filepath.Join(avatarDir, subdir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create storage directory: %w", err)
	}

	filename := strconv.Itoa(id) + ".jpg"
	path := filepath.Join(dir, filename)
	if err := os.WriteFile(path, buf.Bytes(), 0664); err != nil {
		return "", fmt.Errorf("failed to write image: %w", err)
	}

	if err := chownWwwData(path); err != nil {
		// Non-fatal: file was written; log and continue.
		_ = err
	}

	return avatarURL(subdir, filename, buf.Bytes()), nil
}

// checkImageInput enforces the 10 MB input cap and the image type allow-list, and returns the detected MIME type.
func checkImageInput(data []byte) (string, error) {
	if len(data) > maxAvatarInputBytes {
		return "", errors.New("image exceeds maximum allowed size of 10 MB")
	}
	mime := mimetype.Detect(data).String()
	if !allowedAvatarMIMEs[mime] {
		return "", fmt.Errorf("unsupported image type: %s", mime)
	}
	return mime, nil
}

// avatarURL returns the public URL of a saved avatar. The file name never changes, so the
// URL carries a hash of the image: a new upload gets a new URL and browsers drop the cached copy.
func avatarURL(subdir, filename string, image []byte) string {
	sum := sha256.Sum256(image)
	return "/avatars/" + subdir + "/" + filename + "?v=" + hex.EncodeToString(sum[:6])
}

func chownWwwData(path string) error {
	grp, err := user.LookupGroup("www-data")
	if err != nil {
		return err
	}
	gid, _ := strconv.Atoi(grp.Gid)
	return os.Chown(path, -1, gid)
}
