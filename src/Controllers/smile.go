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

	c.JSON(http.StatusOK, gin.H{"message": "Smile category updated"})
}

type SmileCategoryWithSmiles struct {
	Id       int              `json:"id"`
	Name     string           `json:"name"`
	Position int              `json:"position"`
	Smiles   []Entities.Smile `json:"smiles"`
}

type SmileTreeResponse struct {
	Categories []SmileCategoryWithSmiles `json:"categories"`
	Uploaded   []Entities.Smile          `json:"uploaded"`
}

// GetSmileTree returns the admin smile categories plus the current user's own uploaded smiles.
func GetSmileTree(c *gin.Context, db *sql.DB) {
	categories, err := loadSmileCategoryTree(db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get smiles: "+err.Error())
		c.Abort()
		return
	}

	uploaded := []Entities.Smile{}
	if userID := Services.GetUserIdFromContext(c); userID != 0 {
		uploaded, err = loadUserSmiles(db, userID)
		if err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get uploaded smiles: "+err.Error())
			c.Abort()
			return
		}
	}

	c.JSON(http.StatusOK, SmileTreeResponse{Categories: categories, Uploaded: uploaded})
}

func loadSmileCategoryTree(db *sql.DB) ([]SmileCategoryWithSmiles, error) {
	rows, err := db.Query(`
		SELECT sc.id, sc.name, sc.position, s.id, s.text_form, s.url
		FROM smile_category sc
		LEFT JOIN smiles s ON s.category_id = sc.id AND s.user_id IS NULL
		ORDER BY sc.position, sc.name, s.id`)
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
	rows, err := db.Query("SELECT id, url FROM smiles WHERE user_id = ? ORDER BY id", userID)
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

	c.JSON(http.StatusOK, Entities.Smile{Id: int(id), URL: result.URL})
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

	result, err := db.Exec("DELETE FROM smiles WHERE id = ? AND user_id = ?", id, Services.GetUserIdFromContext(c))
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

	c.JSON(http.StatusOK, gin.H{"message": "Smile deleted"})
}
