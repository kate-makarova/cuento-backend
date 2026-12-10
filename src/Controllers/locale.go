package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// maxLocaleFileSize caps an uploaded locale file; the shipped ru.ts is about 125 KB.
const maxLocaleFileSize = 2 << 20

var (
	localeCodePattern     = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,2}$`)
	localeFileBasePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,90}$`)
)

func abortLocaleRequest(c *gin.Context, code int, message string) {
	Middlewares.Fail(c, code, message)
	c.Abort()
}

// failLocale maps a Services locale error to its HTTP status.
func failLocale(c *gin.Context, err error, action string) {
	switch {
	case errors.Is(err, Services.ErrLocaleNotFound), errors.Is(err, Services.ErrLocaleFileAbsent):
		abortLocaleRequest(c, http.StatusNotFound, err.Error())
	case errors.Is(err, Services.ErrLocaleExists), errors.Is(err, Services.ErrLocaleInstalled):
		abortLocaleRequest(c, http.StatusConflict, err.Error())
	case errors.Is(err, Services.ErrLocaleProtected):
		abortLocaleRequest(c, http.StatusForbidden, err.Error())
	default:
		abortLocaleRequest(c, http.StatusInternalServerError, "Failed to "+action+": "+err.Error())
	}
}

func localeIDParam(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		abortLocaleRequest(c, http.StatusBadRequest, "Invalid locale ID")
		return 0, false
	}
	return id, true
}

func GetLocales(c *gin.Context, db *sql.DB) {
	locales, err := Services.ListLocales(db)
	if err != nil {
		failLocale(c, err, "get locales")
		return
	}
	c.JSON(http.StatusOK, locales)
}

func DownloadFrontEndLocaleFile(c *gin.Context, db *sql.DB) {
	downloadLocaleFile(c, db, true)
}

func DownloadBackEndLocaleFile(c *gin.Context, db *sql.DB) {
	downloadLocaleFile(c, db, false)
}

func downloadLocaleFile(c *gin.Context, db *sql.DB, frontend bool) {
	id, ok := localeIDParam(c)
	if !ok {
		return
	}
	name, content, err := Services.GetLocaleFile(db, id, frontend)
	if err != nil {
		failLocale(c, err, "read locale file")
		return
	}
	contentType := "application/json"
	if frontend {
		contentType = "application/typescript"
	}
	c.Header("Content-Disposition", "attachment; filename="+name)
	c.Data(http.StatusOK, contentType, content)
}

// readLocaleFile reads an uploaded locale file after checking its name has the given extension and
// a plain base name, and that it is within the size cap.
func readLocaleFile(fh *multipart.FileHeader, ext string) (string, []byte, error) {
	name := fh.Filename
	if !strings.HasSuffix(name, ext) || !localeFileBasePattern.MatchString(strings.TrimSuffix(name, ext)) {
		return "", nil, fmt.Errorf("file name must be letters, digits, - or _ followed by %s", ext)
	}
	if fh.Size > maxLocaleFileSize {
		return "", nil, fmt.Errorf("%s is larger than %d bytes", name, maxLocaleFileSize)
	}
	f, err := fh.Open()
	if err != nil {
		return "", nil, fmt.Errorf("opening %s: %w", name, err)
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, maxLocaleFileSize+1))
	if err != nil {
		return "", nil, fmt.Errorf("reading %s: %w", name, err)
	}
	if len(content) > maxLocaleFileSize {
		return "", nil, fmt.Errorf("%s is larger than %d bytes", name, maxLocaleFileSize)
	}
	return name, content, nil
}

// readFrontendLocaleUpload reads and parses the frontend_file form field.
func readFrontendLocaleUpload(fh *multipart.FileHeader) (string, map[string]string, error) {
	name, content, err := readLocaleFile(fh, ".ts")
	if err != nil {
		return "", nil, err
	}
	translations, err := Services.ParseFrontendLocaleFile(content)
	if err != nil {
		return "", nil, fmt.Errorf("invalid frontend locale file: %w", err)
	}
	return name, translations, nil
}

// readBackendLocaleUpload reads and validates the backend_file form field under fileName, the name
// go-i18n takes the language from.
func readBackendLocaleUpload(fh *multipart.FileHeader, fileName string) ([]byte, error) {
	name, content, err := readLocaleFile(fh, ".json")
	if err != nil {
		return nil, err
	}
	if fileName == "" {
		fileName = name
	}
	if err := Services.ValidateBackendLocaleFile(fileName, content); err != nil {
		return nil, err
	}
	return content, nil
}

func UploadLocale(c *gin.Context, db *sql.DB) {
	humanName := strings.TrimSpace(c.PostForm("human_name"))
	code := strings.TrimSpace(c.PostForm("code"))
	if humanName == "" || len(humanName) > 100 {
		abortLocaleRequest(c, http.StatusBadRequest, "human_name is required and must be at most 100 characters")
		return
	}
	if !localeCodePattern.MatchString(code) {
		abortLocaleRequest(c, http.StatusBadRequest, "code must be a language tag such as es-ES")
		return
	}
	tsFile, err := c.FormFile("frontend_file")
	if err != nil {
		abortLocaleRequest(c, http.StatusBadRequest, "frontend_file (.ts) is required")
		return
	}
	jsonFile, err := c.FormFile("backend_file")
	if err != nil {
		abortLocaleRequest(c, http.StatusBadRequest, "backend_file (.json) is required")
		return
	}

	tsName, frontend, err := readFrontendLocaleUpload(tsFile)
	if err != nil {
		abortLocaleRequest(c, http.StatusBadRequest, err.Error())
		return
	}
	backend, err := readBackendLocaleUpload(jsonFile, "")
	if err != nil {
		abortLocaleRequest(c, http.StatusBadRequest, err.Error())
		return
	}
	jsonName := jsonFile.Filename
	if strings.TrimSuffix(tsName, ".ts") != strings.TrimSuffix(jsonName, ".json") {
		abortLocaleRequest(c, http.StatusBadRequest, "frontend and backend files must have the same base name")
		return
	}

	id, err := Services.CreateLocale(db, Services.LocaleUpload{
		HumanName: humanName, Code: code, FrontEndFileName: tsName, BackEndFileName: jsonName,
		Frontend: frontend, Backend: backend,
	})
	if err != nil {
		failLocale(c, err, "save locale")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "front_end_file_name": tsName, "back_end_file_name": jsonName})
}

// ReuploadLocaleFiles replaces the forum's frontend strings, backend messages, or both. The file
// names stay those the locale was uploaded with.
func ReuploadLocaleFiles(c *gin.Context, db *sql.DB) {
	id, ok := localeIDParam(c)
	if !ok {
		return
	}
	tsFile, tsErr := c.FormFile("frontend_file")
	jsonFile, jsonErr := c.FormFile("backend_file")
	if tsErr != nil && jsonErr != nil {
		abortLocaleRequest(c, http.StatusBadRequest, "At least one of frontend_file or backend_file is required")
		return
	}

	var frontend map[string]string
	if tsErr == nil {
		var err error
		if _, frontend, err = readFrontendLocaleUpload(tsFile); err != nil {
			abortLocaleRequest(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	var backend []byte
	if jsonErr == nil {
		locale, err := Services.GetLocale(db, id)
		if err != nil {
			failLocale(c, err, "load locale")
			return
		}
		if backend, err = readBackendLocaleUpload(jsonFile, locale.BackEndFileName); err != nil {
			abortLocaleRequest(c, http.StatusBadRequest, err.Error())
			return
		}
	}

	if err := Services.UpdateLocaleTranslations(db, id, frontend, backend); err != nil {
		failLocale(c, err, "update locale")
		return
	}
	c.JSON(http.StatusOK, gin.H{"updated": id})
}

// InstallLocale makes a locale available in the language pickers. The frontend loads its strings at
// runtime, so it takes effect on the next page load.
func InstallLocale(c *gin.Context, db *sql.DB) {
	setLocaleInstalled(c, db, true)
}

func UninstallLocale(c *gin.Context, db *sql.DB) {
	setLocaleInstalled(c, db, false)
}

func setLocaleInstalled(c *gin.Context, db *sql.DB, installed bool) {
	id, ok := localeIDParam(c)
	if !ok {
		return
	}
	locale, err := Services.SetLocaleInstalled(db, id, installed)
	if err != nil {
		failLocale(c, err, "update locale")
		return
	}
	if installed {
		c.JSON(http.StatusOK, gin.H{"installed": locale.Code})
		return
	}
	c.JSON(http.StatusOK, gin.H{"uninstalled": locale.Code})
}

func DeleteLocale(c *gin.Context, db *sql.DB) {
	id, ok := localeIDParam(c)
	if !ok {
		return
	}
	locale, err := Services.DeleteLocale(db, id)
	if err != nil {
		failLocale(c, err, "delete locale")
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": locale.Code})
}

// GetLocalesScript serves window.__cuentoLocales, the forum's installed languages, which the
// frontend reads before it starts. Public, cached like the runtime templates script.
func GetLocalesScript(c *gin.Context, db *sql.DB) {
	script, err := Services.GetLocalesScript(db)
	if err != nil {
		failLocale(c, err, "load locales")
		return
	}
	serveCachedPayload(c, script, "text/javascript; charset=utf-8")
}

// GetLocaleTranslations serves the frontend strings of an installed locale. Public: guests see
// translated pages too.
func GetLocaleTranslations(c *gin.Context, db *sql.DB) {
	code := c.Param("code")
	if !localeCodePattern.MatchString(code) {
		failLocale(c, Services.ErrLocaleNotFound, "load translations")
		return
	}
	payload, err := Services.GetLocaleTranslations(db, code)
	if err != nil {
		failLocale(c, err, "load translations")
		return
	}
	serveCachedPayload(c, payload, "application/json; charset=utf-8")
}
