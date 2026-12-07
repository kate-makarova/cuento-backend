package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

func UploadImage(c *gin.Context, db *sql.DB) {
	if val, _ := Services.GetGlobalSetting("use_image_uploading", db); val != "y" {
		Middlewares.Fail(c, http.StatusForbidden, "Image uploading is disabled")
		c.Abort()
		return
	}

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

	userID := Services.GetUserIdFromContext(c)

	_, err = db.Exec(
		"INSERT INTO images (url, thumbnail_url, user_id, delete_url) VALUES (?, ?, ?, ?)",
		result.URL, result.ThumbnailURL, userID, result.DeleteURL,
	)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to save image: "+err.Error())
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"url":           result.URL,
		"thumbnail_url": result.ThumbnailURL,
	})
}

// readUploadedFile reads the multipart "file" field; on failure it writes the error response and returns false.
func readUploadedFile(c *gin.Context) ([]byte, bool) {
	file, _, err := c.Request.FormFile("file")
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "file field is required")
		c.Abort()
		return nil, false
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to read file")
		c.Abort()
		return nil, false
	}
	return data, true
}
