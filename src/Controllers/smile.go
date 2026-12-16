package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

func GetSmileCategoryList(c *gin.Context, db *sql.DB) {
	rows, err := db.Query("SELECT id, name, position FROM smile_category ORDER BY position, name")
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get smile categories: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var list []Entities.SmileCategory
	for rows.Next() {
		var cat Entities.SmileCategory
		if err := rows.Scan(&cat.Id, &cat.Name, &cat.Position); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan smile category: "+err.Error())
			c.Abort()
			return
		}
		list = append(list, cat)
	}

	if list == nil {
		list = []Entities.SmileCategory{}
	}

	c.JSON(http.StatusOK, list)
}

type SmileCategoryRequest struct {
	Name     string `json:"name" binding:"required"`
	Position int    `json:"position"`
}

func CreateSmileCategory(c *gin.Context, db *sql.DB) {
	var req SmileCategoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "name is required")
		c.Abort()
		return
	}

	res, err := db.Exec("INSERT INTO smile_category (name, position) VALUES (?, ?)", req.Name, req.Position)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to create smile category: "+err.Error())
		c.Abort()
		return
	}

	bumpSmilesVersion(db)
	id, _ := res.LastInsertId()
	c.JSON(http.StatusOK, Entities.SmileCategory{Id: int(id), Name: req.Name, Position: req.Position})
}

func UpdateSmileCategory(c *gin.Context, db *sql.DB) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid ID")
		c.Abort()
		return
	}

	var req SmileCategoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "name is required")
		c.Abort()
		return
	}

	result, err := db.Exec("UPDATE smile_category SET name = ?, position = ? WHERE id = ?", req.Name, req.Position, id)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update smile category: "+err.Error())
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Smile category not found")
		c.Abort()
		return
	}

	bumpSmilesVersion(db)
	c.JSON(http.StatusOK, Entities.SmileCategory{Id: id, Name: req.Name, Position: req.Position})
}

func DeleteSmileCategory(c *gin.Context, db *sql.DB) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid ID")
		c.Abort()
		return
	}

	result, err := db.Exec("DELETE FROM smile_category WHERE id = ?", id)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to delete smile category: "+err.Error())
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Smile category not found")
		c.Abort()
		return
	}

	bumpSmilesVersion(db)
	c.JSON(http.StatusOK, gin.H{"message": "Smile category deleted"})
}

func DeleteSmile(c *gin.Context, db *sql.DB) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid ID")
		c.Abort()
		return
	}

	result, err := db.Exec("DELETE FROM smiles WHERE id = ?", id)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to delete smile: "+err.Error())
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Smile not found")
		c.Abort()
		return
	}

	bumpSmilesVersion(db)
	c.JSON(http.StatusOK, gin.H{"message": "Smile deleted"})
}

type UpdateSmileCategoryRequest struct {
	CategoryId *int `json:"category_id"`
}

func UpdateCategoryId(c *gin.Context, db *sql.DB) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid ID")
		c.Abort()
		return
	}

	var req UpdateSmileCategoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body")
		c.Abort()
		return
	}

	result, err := db.Exec("UPDATE smiles SET category_id = ? WHERE id = ? AND user_id IS NULL", req.CategoryId, id)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update smile category: "+err.Error())
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Smile not found")
		c.Abort()
		return
	}

	bumpSmilesVersion(db)
	c.JSON(http.StatusOK, gin.H{"message": "Smile category updated"})
}

type SmileCategoryWithSmiles struct {
	Id       int              `json:"id"`
	Name     string           `json:"name"`
	Position int              `json:"position"`
	Smiles   []Entities.Smile `json:"smiles"`
}

type SmileTreeResponse struct {
	Version    string                    `json:"version"`
	Categories []SmileCategoryWithSmiles `json:"categories"`
	Uploaded   []Entities.Smile          `json:"uploaded"`
}

type SmileVersionResponse struct {
	Version string `json:"version"`
}

// UserSmileResponse is a freshly uploaded smile plus the user's smiles version after the upload.
type UserSmileResponse struct {
	Entities.Smile
	Version string `json:"version"`
}

// GetSmileTree returns the admin smile categories plus the current user's own uploaded smiles,
// each section in the user's saved order, with the version the client caches the tree under.
func GetSmileTree(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	// Read the version before the tree: a write in between leaves the cache with an older version, so it is refetched.
	version, err := loadSmilesVersion(db, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get smiles version: "+err.Error())
		c.Abort()
		return
	}

	categories, err := loadSmileCategoryTree(db, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get smiles: "+err.Error())
		c.Abort()
		return
	}

	uploaded := []Entities.Smile{}
	if userID != 0 {
		uploaded, err = loadUserSmiles(db, userID)
		if err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get uploaded smiles: "+err.Error())
			c.Abort()
			return
		}
	}

	c.JSON(http.StatusOK, SmileTreeResponse{Version: version, Categories: categories, Uploaded: uploaded})
}

// GetSmileVersion returns the version of the current user's smile tree, so a client can tell whether its cached tree is stale.
func GetSmileVersion(c *gin.Context, db *sql.DB) {
	version, err := loadSmilesVersion(db, Services.GetUserIdFromContext(c))
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get smiles version: "+err.Error())
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, SmileVersionResponse{Version: version})
}

// loadSmilesVersion combines the forum-wide smiles_version (bumped by admin smile changes) with the user's own
// smiles_version (bumped by their uploads, deletes and reorders).
func loadSmilesVersion(db *sql.DB, userID int) (string, error) {
	var global sql.NullString
	var own sql.NullInt64
	err := db.QueryRow(`
		SELECT (SELECT setting_value FROM global_settings WHERE setting_name = 'smiles_version'),
		       (SELECT smiles_version FROM users WHERE id = ?)`, userID).Scan(&global, &own)
	if err != nil {
		return "", fmt.Errorf("loading smiles version of user %d: %w", userID, err)
	}
	return fmt.Sprintf("%s.%d", global.String, own.Int64), nil
}

// currentSmilesVersion is the user's smiles version after a successful write; on a read error it logs and returns "",
// which never matches a cached version, so clients refetch instead of the write failing.
func currentSmilesVersion(db *sql.DB, userID int) string {
	version, err := loadSmilesVersion(db, userID)
	if err != nil {
		Services.LogDBError(db, "reading smiles version", err)
		return ""
	}
	return version
}

// bumpSmilesVersion invalidates every user's cached smile tree after an admin smile or category change.
func bumpSmilesVersion(db *sql.DB) {
	_, err := db.Exec(`
		INSERT INTO global_settings (setting_name, setting_value, needs_superuser) VALUES ('smiles_version', '1', 0)
		ON DUPLICATE KEY UPDATE setting_value = CAST(setting_value AS UNSIGNED) + 1`)
	if err != nil {
		Services.LogDBError(db, "bumping smiles_version", err)
	}
}

// bumpUserSmilesVersion invalidates the user's cached smile tree on their other devices.
func bumpUserSmilesVersion(db *sql.DB, userID int) {
	if _, err := db.Exec("UPDATE users SET smiles_version = smiles_version + 1 WHERE id = ?", userID); err != nil {
		Services.LogDBError(db, fmt.Sprintf("bumping smiles_version of user %d", userID), err)
	}
}

// loadSmileCategoryTree returns admin smiles by category; smiles the user has ordered come first in that order,
// the rest (never ordered, or added later) follow by id.
func loadSmileCategoryTree(db *sql.DB, userID int) ([]SmileCategoryWithSmiles, error) {
	rows, err := db.Query(`
		SELECT sc.id, sc.name, sc.position, s.id, s.text_form, s.url
		FROM smile_category sc
		LEFT JOIN smiles s ON s.category_id = sc.id AND s.user_id IS NULL
		LEFT JOIN user_smile_order uso ON uso.smile_id = s.id AND uso.user_id = ?
		ORDER BY sc.position, sc.name, sc.id, uso.position IS NULL, uso.position, s.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("querying smile categories: %w", err)
	}
	defer rows.Close()

	tree := []SmileCategoryWithSmiles{}
	indexMap := map[int]int{}

	for rows.Next() {
		var catId, catPosition int
		var catName string
		var smileId sql.NullInt64
		var textForm sql.NullString
		var url sql.NullString

		if err := rows.Scan(&catId, &catName, &catPosition, &smileId, &textForm, &url); err != nil {
			return nil, fmt.Errorf("scanning smile row: %w", err)
		}

		idx, exists := indexMap[catId]
		if !exists {
			tree = append(tree, SmileCategoryWithSmiles{Id: catId, Name: catName, Position: catPosition, Smiles: []Entities.Smile{}})
			idx = len(tree) - 1
			indexMap[catId] = idx
		}

		if smileId.Valid {
			tree[idx].Smiles = append(tree[idx].Smiles, Entities.Smile{
				Id:       int(smileId.Int64),
				TextForm: textForm.String,
				URL:      url.String,
			})
		}
	}
	return tree, rows.Err()
}

func loadUserSmiles(db *sql.DB, userID int) ([]Entities.Smile, error) {
	rows, err := db.Query(`
		SELECT s.id, s.url
		FROM smiles s
		LEFT JOIN user_smile_order uso ON uso.smile_id = s.id AND uso.user_id = s.user_id
		WHERE s.user_id = ?
		ORDER BY uso.position IS NULL, uso.position, s.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("querying smiles of user %d: %w", userID, err)
	}
	defer rows.Close()

	list := []Entities.Smile{}
	for rows.Next() {
		var sm Entities.Smile
		if err := rows.Scan(&sm.Id, &sm.URL); err != nil {
			return nil, fmt.Errorf("scanning smile of user %d: %w", userID, err)
		}
		list = append(list, sm)
	}
	return list, rows.Err()
}

func GetSmileList(c *gin.Context, db *sql.DB) {
	rows, err := db.Query(`
		SELECT s.id, s.text_form, s.url, sc.id, sc.name
		FROM smiles s
		LEFT JOIN smile_category sc ON sc.id = s.category_id
		WHERE s.user_id IS NULL
		ORDER BY sc.position, sc.name, s.id`)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get smiles: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var list []Entities.Smile
	for rows.Next() {
		var s Entities.Smile
		var textForm sql.NullString
		var catId sql.NullInt64
		var catName sql.NullString
		if err := rows.Scan(&s.Id, &textForm, &s.URL, &catId, &catName); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan smile: "+err.Error())
			c.Abort()
			return
		}
		s.TextForm = textForm.String
		if catId.Valid {
			s.Category = &Entities.SmileCategory{Id: int(catId.Int64), Name: catName.String}
		}
		list = append(list, s)
	}

	if list == nil {
		list = []Entities.Smile{}
	}

	c.JSON(http.StatusOK, list)
}

func BulkUploadSmiles(c *gin.Context, db *sql.DB) {
	file, _, err := c.Request.FormFile("file")
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "file field is required")
		c.Abort()
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "failed to read zip")
		c.Abort()
		return
	}

	tmpDir, err := extractZipToTemp(data, "smiles")
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, err.Error())
		c.Abort()
		return
	}
	defer os.RemoveAll(tmpDir)

	var categoryId *int
	if v := c.PostForm("category_id"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			categoryId = &parsed
		}
	}

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")

	results, _ := Services.ImgbbClient{}.BulkUpload(tmpDir, db, func(completed, total int) {
		c.SSEvent("progress", gin.H{"completed": completed, "total": total})
		c.Writer.Flush()
	})

	for _, r := range results {
		if r.Err == nil && r.Result != nil {
			if _, err := insertSmile(db, nil, r.Result.URL, categoryId, nil); err != nil {
				Services.LogDBError(db, "inserting into smiles", err)
			}
		}
	}

	bumpSmilesVersion(db)
	c.SSEvent("done", gin.H{"total": len(results)})
	c.Writer.Flush()
}

func UploadSmile(c *gin.Context, db *sql.DB) {
	imageData, ok := readUploadedFile(c)
	if !ok {
		return
	}

	result, err := Services.UploadImageToImgbb(imageData, db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to upload image: "+err.Error())
		c.Abort()
		return
	}

	var textForm *string
	if v := c.PostForm("text_form"); v != "" {
		textForm = &v
	}
	var categoryId *int
	if v := c.PostForm("category_id"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			categoryId = &parsed
		}
	}

	id, err := insertSmile(db, textForm, result.URL, categoryId, nil)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to save smile: "+err.Error())
		c.Abort()
		return
	}

	bumpSmilesVersion(db)
	smile := Entities.Smile{Id: int(id), URL: result.URL}
	if textForm != nil {
		smile.TextForm = *textForm
	}
	if categoryId != nil {
		var cat Entities.SmileCategory
		if err := db.QueryRow("SELECT id, name FROM smile_category WHERE id = ?", *categoryId).Scan(&cat.Id, &cat.Name); err == nil {
			smile.Category = &cat
		}
	}

	c.JSON(http.StatusOK, smile)
}

// insertSmile stores a smile row; userID is nil for admin smiles and set for a user's own uploaded smile.
func insertSmile(db *sql.DB, textForm *string, url string, categoryID *int, userID *int) (int64, error) {
	res, err := db.Exec(
		"INSERT INTO smiles (text_form, url, category_id, user_id) VALUES (?, ?, ?, ?)",
		textForm, url, categoryID, userID,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting smile: %w", err)
	}
	return res.LastInsertId()
}

const (
	MaxUserSmileBytes = 512 * 1024
	MaxUserSmiles     = 100
)

// UploadUserSmile uploads an image to the image host and stores it as the current user's own smile.
func UploadUserSmile(c *gin.Context, db *sql.DB) {
	if !userSmileUploadsAllowed(db) {
		Middlewares.Fail(c, http.StatusForbidden, "Uploading custom smiles is disabled")
		c.Abort()
		return
	}

	imageData, ok := readUploadedFile(c)
	if !ok {
		return
	}
	imageData, err := resizeUserSmileIfEnabled(imageData, db)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, err.Error())
		c.Abort()
		return
	}
	if msg := validateUserSmileImage(imageData); msg != "" {
		Middlewares.Fail(c, http.StatusBadRequest, msg)
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM smiles WHERE user_id = ?", userID).Scan(&count); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to count smiles: "+err.Error())
		c.Abort()
		return
	}
	if count >= MaxUserSmiles {
		Middlewares.Fail(c, http.StatusConflict, fmt.Sprintf("You can upload at most %d smiles", MaxUserSmiles))
		c.Abort()
		return
	}

	result, err := Services.UploadImageToImgbb(imageData, db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to upload image: "+err.Error())
		c.Abort()
		return
	}

	id, err := insertSmile(db, nil, result.URL, nil, &userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to save smile: "+err.Error())
		c.Abort()
		return
	}
	bumpUserSmilesVersion(db, userID)
	c.JSON(http.StatusOK, UserSmileResponse{Smile: Entities.Smile{Id: int(id), URL: result.URL}, Version: currentSmilesVersion(db, userID)})
}

// userSmileUploadsAllowed reports whether members may upload their own smiles: both image uploading and custom user smiles must be on.
func userSmileUploadsAllowed(db *sql.DB) bool {
	imageUploads, _ := Services.GetGlobalSetting("use_image_uploading", db)
	userSmiles, _ := Services.GetGlobalSetting("allow_custom_user_smiles", db)
	return imageUploads == "y" && userSmiles == "y"
}

// resizeUserSmileIfEnabled shrinks the image to custom_user_smile_size when resize_custom_user_smiles is on.
func resizeUserSmileIfEnabled(data []byte, db *sql.DB) ([]byte, error) {
	if resize, _ := Services.GetGlobalSetting("resize_custom_user_smiles", db); resize != "y" {
		return data, nil
	}
	sizeStr, _ := Services.GetGlobalSetting("custom_user_smile_size", db)
	size, _ := strconv.Atoi(sizeStr)
	return Services.ResizeSmile(data, size)
}

// validateUserSmileImage returns an error message when the data is not an acceptable smile image, or "".
func validateUserSmileImage(data []byte) string {
	if len(data) > MaxUserSmileBytes {
		return fmt.Sprintf("Smile image must be at most %d KB", MaxUserSmileBytes/1024)
	}
	if !strings.HasPrefix(http.DetectContentType(data), "image/") {
		return "File is not an image"
	}
	return ""
}

// DeleteUserSmile deletes one of the current user's own uploaded smiles.
func DeleteUserSmile(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid ID")
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	result, err := db.Exec("DELETE FROM smiles WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to delete smile: "+err.Error())
		c.Abort()
		return
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Smile not found")
		c.Abort()
		return
	}

	bumpUserSmilesVersion(db, userID)
	c.JSON(http.StatusOK, SmileVersionResponse{Version: currentSmilesVersion(db, userID)})
}

type SmileOrderRequest struct {
	SmileIDs []int `json:"smile_ids"`
}

// SetSmileOrder replaces the current user's smile order with the given full list of smile ids.
func SetSmileOrder(c *gin.Context, db *sql.DB) {
	var req SmileOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body")
		c.Abort()
		return
	}
	userID := Services.GetUserIdFromContext(c)

	if msg, err := validateSmileOrder(db, userID, req.SmileIDs); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to check smiles: "+err.Error())
		c.Abort()
		return
	} else if msg != "" {
		Middlewares.Fail(c, http.StatusBadRequest, msg)
		c.Abort()
		return
	}

	if err := saveSmileOrder(db, userID, req.SmileIDs); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to save smile order: "+err.Error())
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, SmileVersionResponse{Version: currentSmilesVersion(db, userID)})
}

// validateSmileOrder returns an error message when the ids hold duplicates or a smile that is neither an admin smile
// nor the user's own, or "".
func validateSmileOrder(db *sql.DB, userID int, ids []int) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	seen := make(map[int]bool, len(ids))
	args := make([]interface{}, 0, len(ids)+1)
	args = append(args, userID)
	for _, id := range ids {
		if seen[id] {
			return fmt.Sprintf("Smile %d is listed twice", id), nil
		}
		seen[id] = true
		args = append(args, id)
	}

	var count int
	query := "SELECT COUNT(*) FROM smiles WHERE (user_id IS NULL OR user_id = ?) AND id IN (" +
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		return "", fmt.Errorf("counting ordered smiles of user %d: %w", userID, err)
	}
	if count != len(ids) {
		return "Unknown smile in the order", nil
	}
	return "", nil
}

// saveSmileOrder rewrites the user's order rows and bumps their smiles version in one transaction.
func saveSmileOrder(db *sql.DB, userID int, ids []int) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM user_smile_order WHERE user_id = ?", userID); err != nil {
		return fmt.Errorf("clearing smile order of user %d: %w", userID, err)
	}
	if len(ids) > 0 {
		args := make([]interface{}, 0, len(ids)*3)
		for position, id := range ids {
			args = append(args, userID, id, position)
		}
		query := "INSERT INTO user_smile_order (user_id, smile_id, position) VALUES " +
			strings.TrimSuffix(strings.Repeat("(?, ?, ?),", len(ids)), ",")
		if _, err := tx.Exec(query, args...); err != nil {
			return fmt.Errorf("inserting smile order of user %d: %w", userID, err)
		}
	}
	if _, err := tx.Exec("UPDATE users SET smiles_version = smiles_version + 1 WHERE id = ?", userID); err != nil {
		return fmt.Errorf("bumping smiles_version of user %d: %w", userID, err)
	}
	return tx.Commit()
}
