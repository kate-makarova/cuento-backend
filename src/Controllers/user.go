package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Features"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// Credentials holds the username/password pair for login.
type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// RefreshTokenRequest is the payload for token refresh.
type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

// UserProfileResponse is the public profile payload returned by GetUserProfile.
type UserProfileResponse struct {
	UserId                    int                        `json:"user_id"`
	Username                  string                     `json:"username"`
	Avatar                    *string                    `json:"avatar"`
	RegistrationDate          time.Time                  `json:"registration_date"`
	RegistrationDateLocalized string                     `json:"registration_date_localized"`
	TotalPosts                int                        `json:"total_posts"`
	TotalGeneralPosts         int                        `json:"total_general_posts"`
	Characters                []CharacterProfileListItem `json:"characters"`
	Masks                     []MaskProfileListItem      `json:"masks"`
	CurrencyAmount            *int                       `json:"currency_amount"`
	UserStatus                Entities.UserStatus        `json:"user_status"`
	ArchiveDate               *time.Time                 `json:"archive_date"`
	ArchiveReason             *string                    `json:"archive_reason"`
	// What the viewer may edit on this profile.
	CanEditUserData          bool    `json:"can_edit_user_data"`
	CanEditMasks             bool    `json:"can_edit_masks"`
	CanEditCharacterProfiles bool    `json:"can_edit_character_profiles"`
	Signature                *string `json:"signature,omitempty"` // only sent with CanEditUserData
}

// MaskProfileListItem is a summary of a mask shown on the user profile page.
type MaskProfileListItem struct {
	Id                    int        `json:"id"`
	Name                  *string    `json:"name"`
	Avatar                *string    `json:"avatar"`
	TotalEpisodes         int        `json:"total_episodes"`
	TotalPosts            int        `json:"total_posts"`
	DateLastPost          *time.Time `json:"date_last_post"`
	DateLastPostLocalized *string    `json:"date_last_post_localized,omitempty"`
}

// CharacterProfileListItem is a summary of a character shown on the user profile page.
type CharacterProfileListItem struct {
	Id                    int                      `json:"id"`
	Name                  string                   `json:"name"`
	TotalEpisodes         int                      `json:"total_episodes"`
	TotalPosts            int                      `json:"total_posts"`
	LastPostDate          *time.Time               `json:"last_post_date"`
	LastPostDateLocalized *string                  `json:"last_post_date_localized,omitempty"`
	CharacterStatus       Entities.CharacterStatus `json:"character_status"`
	Factions              []Entities.Faction       `json:"factions"`
}

// UpdateSettingsRequest is the payload for the user settings update endpoint.
type UpdateSettingsRequest struct {
	Avatar          *string        `json:"avatar"`
	Timezone        *string        `json:"interface_timezone"`
	Language        *string        `json:"interface_language"`
	FontSize        *float64       `json:"interface_font_size"`
	Password        *string        `json:"password"`
	InterfaceDesign NullableString `json:"interface_design"`
	Signature       NullableString `json:"signature"`
	EditorType      *int           `json:"editor_type"`
	DoNotBlur       *bool          `json:"do_not_blur"`
}

// CreateUserRequest is the payload for admin-created user accounts.
type CreateUserRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	Language string `json:"interface_language,omitempty"`
}

// UserListItem is a user entry in the user-facing list, including active characters.
type UserListItem struct {
	Id            int                       `json:"id"`
	Username      string                    `json:"username"`
	Characters    []Entities.ShortCharacter `json:"characters"`
	UserStatus    Entities.UserStatus       `json:"user_status"`
	ArchiveDate   *time.Time                `json:"archive_date"`
	ArchiveReason *string                   `json:"archive_reason"`
}

// Register creates a new user account via the self-registration form.
// Hashes the password, inserts the user, and assigns the default "user" role.
func Register(c *gin.Context, db *sql.DB) {
	var user Entities.User
	if err := c.ShouldBindJSON(&user); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	if err := user.HashPassword(user.Password); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to hash password: "+err.Error())
		c.Abort()
		return
	}

	defaultLang := "en-US"
	if user.InterfaceLanguage != nil && *user.InterfaceLanguage != "" {
		defaultLang = *user.InterfaceLanguage
	}
	defaultTZ := "Europe/London"
	if user.InterfaceTimezone != nil && *user.InterfaceTimezone != "" {
		defaultTZ = *user.InterfaceTimezone
	}

	query := "INSERT INTO users (username, password, date_registered, interface_language, interface_timezone) VALUES (?, ?, ?, ?, ?)"
	res, err := db.Exec(query, user.Username, user.Password, time.Now(), defaultLang, defaultTZ)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to create user: "+err.Error())
		c.Abort()
		return
	}

	id, err := res.LastInsertId()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get user Id: "+err.Error())
		c.Abort()
		return
	}
	user.Id = int(id)
	user.InterfaceLanguage = &defaultLang
	user.InterfaceTimezone = &defaultTZ

	var defaultRoleID int
	err = db.QueryRow("SELECT id FROM roles WHERE name = ?", "user").Scan(&defaultRoleID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get default role: "+err.Error())
		c.Abort()
		return
	}

	_, err = db.Exec("INSERT INTO user_role (user_id, role_id) VALUES (?, ?)", user.Id, defaultRoleID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to assign role to user: "+err.Error())
		c.Abort()
		return
	}

	user.Password = ""
	user.Roles = []Entities.Role{{Id: defaultRoleID, Name: "user"}}

	Events.Publish(db, Events.UserRegistered, Events.UserRegisteredEvent{
		UserID:   user.Id,
		Username: user.Username,
	})

	c.JSON(http.StatusCreated, gin.H{"user": user})
}

// CreateUser creates a user account on behalf of an admin, skipping the self-registration flow.
func CreateUser(c *gin.Context, db *sql.DB) {
	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	var user Entities.User
	user.Username = req.Username
	user.Password = req.Password
	if err := user.HashPassword(user.Password); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to hash password: "+err.Error())
		c.Abort()
		return
	}

	defaultLang := "en-US"
	if req.Language != "" {
		defaultLang = req.Language
	}
	defaultTZ := "Europe/London"

	res, err := db.Exec("INSERT INTO users (username, password, date_registered, interface_language, interface_timezone) VALUES (?, ?, ?, ?, ?)",
		user.Username, user.Password, time.Now(), defaultLang, defaultTZ)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to create user: "+err.Error())
		c.Abort()
		return
	}

	id, err := res.LastInsertId()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get user ID: "+err.Error())
		c.Abort()
		return
	}

	var defaultRoleID int
	err = db.QueryRow("SELECT id FROM roles WHERE name = ?", "user").Scan(&defaultRoleID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get default role: "+err.Error())
		c.Abort()
		return
	}

	_, err = db.Exec("INSERT INTO user_role (user_id, role_id) VALUES (?, ?)", id, defaultRoleID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to assign role to user: "+err.Error())
		c.Abort()
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"id":       id,
		"username": user.Username,
	})
}

// Login authenticates a username/password pair and returns JWT access and refresh tokens.
// Returns 401 with error "password_reset_required" if the account is pending an admin reset.
func Login(c *gin.Context, db *sql.DB) {
	var creds Credentials
	if err := c.ShouldBindJSON(&creds); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	var user Entities.User
	query := "SELECT id, username, avatar, password, interface_language, interface_timezone, interface_font_size, user_status, interface_design, archive_reason, signature, editor_type, do_not_blur FROM users WHERE username = ?"
	err := db.QueryRow(query, creds.Username).Scan(&user.Id, &user.Username, &user.Avatar, &user.Password, &user.InterfaceLanguage, &user.InterfaceTimezone, &user.InterfaceFontSize, &user.UserStatus, &user.InterfaceDesign, &user.ArchiveReason, &user.Signature, &user.EditorType, &user.DoNotBlur)
	if err != nil {
		if err == sql.ErrNoRows {
			Middlewares.Fail(c, http.StatusUnauthorized, "Invalid credentials")
		} else {
			Middlewares.Fail(c, http.StatusInternalServerError, "Database error: "+err.Error())
		}
		c.Abort()
		return
	}

	if user.Password == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password_reset_required"})
		c.Abort()
		return
	}

	if err := user.CheckPassword(creds.Password); err != nil {
		Middlewares.Fail(c, http.StatusUnauthorized, "Invalid credentials")
		c.Abort()
		return
	}

	if user.UserStatus == Entities.ArchivedUser {
		c.JSON(http.StatusForbidden, gin.H{"error": "User is archived", "archive_reason": user.ArchiveReason})
		c.Abort()
		return
	}

	// The dashboard's "new since last login" only degrades if this fails, so the login goes on.
	if err := Services.RecordLogin(user.Id, db); err != nil {
		Logging.Errorf(Services.InstanceOf(db), "%v", err)
	}

	rolesQuery := `
		SELECT r.id, r.name
		FROM roles r
		INNER JOIN user_role ur ON r.id = ur.role_id
		WHERE ur.user_id = ?`
	rows, err := db.Query(rolesQuery, user.Id)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch user roles: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	user.Roles = []Entities.Role{}
	for rows.Next() {
		var role Entities.Role
		if err := rows.Scan(&role.Id, &role.Name); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan role: "+err.Error())
			c.Abort()
			return
		}
		role.Permissions = Services.GetRoleFrontendPermissions(role.Id, db)
		user.Roles = append(user.Roles, role)
	}
	if Services.SiteFrom(c).IsSuperuserID(user.Id) {
		user.Roles = append(user.Roles, Entities.Role{Id: 0, Name: "superadmin", Permissions: []string{"show_admin_backup", "show_admin_ai_models"}})
		user.IsSuperuser = true
	}

	if err := rows.Err(); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Error iterating roles: "+err.Error())
		c.Abort()
		return
	}

	expirationTime := time.Now().Add(24 * time.Hour)
	claims := &Middlewares.Claims{
		Username: user.Username,
		UserID:   user.Id,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expirationTime),
			Issuer:    "cuento-backend",
		},
	}

	tokenString, err := Middlewares.SignToken(c, claims)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to generate token")
		c.Abort()
		return
	}

	refreshExpirationTime := time.Now().Add(7 * 24 * time.Hour)
	refreshClaims := &Middlewares.Claims{
		Username: user.Username,
		UserID:   user.Id,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(refreshExpirationTime),
			Issuer:    "cuento-backend",
		},
	}
	refreshTokenString, err := Middlewares.SignToken(c, refreshClaims)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to generate refresh token")
		c.Abort()
		return
	}

	user.Password = ""

	user.NotificationSettings = []Entities.UserNotificationSetting{}
	settingsRows, err := db.Query(
		"SELECT notification_type, disable_toast, disable_sound, disable_all FROM user_notification_setting WHERE user_id = ?",
		user.Id,
	)
	if err == nil {
		defer settingsRows.Close()
		for settingsRows.Next() {
			var s Entities.UserNotificationSetting
			if err := settingsRows.Scan(&s.NotificationType, &s.DisableToast, &s.DisableSound, &s.DisableAll); err == nil {
				user.NotificationSettings = append(user.NotificationSettings, s)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token":  tokenString,
		"refresh_token": refreshTokenString,
		"user":          user,
	})
}

// RefreshToken exchanges a valid refresh token for new access and refresh tokens,
// re-fetching the user's current roles and status.
func RefreshToken(c *gin.Context, db *sql.DB) {
	var req RefreshTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	claims, err := Middlewares.ParseToken(c, req.RefreshToken)
	if err != nil {
		Middlewares.Fail(c, http.StatusUnauthorized, "Invalid refresh token")
		c.Abort()
		return
	}

	var user Entities.User
	query := "SELECT id, username, avatar, interface_language, interface_timezone, interface_font_size, user_status, total_posts, total_general_posts, interface_design, signature, editor_type, do_not_blur FROM users WHERE id = ?"
	err = db.QueryRow(query, claims.UserID).Scan(&user.Id, &user.Username, &user.Avatar, &user.InterfaceLanguage, &user.InterfaceTimezone, &user.InterfaceFontSize, &user.UserStatus, &user.TotalPosts, &user.TotalGeneralPosts, &user.InterfaceDesign, &user.Signature, &user.EditorType, &user.DoNotBlur)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch user details")
		c.Abort()
		return
	}

	if user.UserStatus == Entities.ArchivedUser {
		Middlewares.Fail(c, http.StatusForbidden, "User is archived")
		c.Abort()
		return
	}

	rolesQuery := `
		SELECT r.id, r.name
		FROM roles r
		INNER JOIN user_role ur ON r.id = ur.role_id
		WHERE ur.user_id = ?`
	rows, err := db.Query(rolesQuery, user.Id)
	if err == nil {
		defer rows.Close()
		user.Roles = []Entities.Role{}
		for rows.Next() {
			var role Entities.Role
			if err := rows.Scan(&role.Id, &role.Name); err == nil {
				role.Permissions = Services.GetRoleFrontendPermissions(role.Id, db)
				user.Roles = append(user.Roles, role)
			}
		}
		if Services.SiteFrom(c).IsSuperuserID(user.Id) {
			user.Roles = append(user.Roles, Entities.Role{Id: 0, Name: "superadmin", Permissions: []string{"show_admin_backup", "show_admin_ai_models"}})
			user.IsSuperuser = true
		}
	}

	expirationTime := time.Now().Add(24 * time.Hour)
	newClaims := &Middlewares.Claims{
		Username: user.Username,
		UserID:   user.Id,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expirationTime),
			Issuer:    "cuento-backend",
		},
	}

	newTokenString, err := Middlewares.SignToken(c, newClaims)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to generate new access token")
		c.Abort()
		return
	}

	refreshExpirationTime := time.Now().Add(7 * 24 * time.Hour)
	newRefreshClaims := &Middlewares.Claims{
		Username: user.Username,
		UserID:   user.Id,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(refreshExpirationTime),
			Issuer:    "cuento-backend",
		},
	}
	newRefreshTokenString, err := Middlewares.SignToken(c, newRefreshClaims)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to generate new refresh token")
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token":  newTokenString,
		"refresh_token": newRefreshTokenString,
		"user":          user,
	})
}

// GetUsersByPage returns the list of authenticated users currently browsing a given page.
func GetUsersByPage(c *gin.Context, db *sql.DB) {
	pageType := c.Param("page_type")
	pageId := c.Param("page_id")

	activeUsers := Services.SiteFor(db).Activity.GetUsersOnPage(pageType, pageId)

	var shortUsers []Entities.ShortUser
	for _, u := range activeUsers {
		shortUsers = append(shortUsers, Entities.ShortUser{
			Id:       u.UserID,
			Username: u.Username,
		})
	}

	if shortUsers == nil {
		shortUsers = []Entities.ShortUser{}
	}

	c.JSON(http.StatusOK, shortUsers)
}

// GetUserProfile returns public profile data for a user, including characters, masks,
// and optional currency balance. Registration date is localized to the viewer's timezone.
func GetUserProfile(c *gin.Context, db *sql.DB) {
	userIDStr := c.Param("userID")
	userID, err := strconv.Atoi(userIDStr)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid user ID")
		c.Abort()
		return
	}

	var profile UserProfileResponse
	err = db.QueryRow("SELECT id, username, avatar, date_registered, total_posts, total_general_posts, user_status, archive_date, archive_reason FROM users WHERE id = ?", userID).Scan(&profile.UserId, &profile.Username, &profile.Avatar, &profile.RegistrationDate, &profile.TotalPosts, &profile.TotalGeneralPosts, &profile.UserStatus, &profile.ArchiveDate, &profile.ArchiveReason)
	if err != nil {
		if err == sql.ErrNoRows {
			Middlewares.Fail(c, http.StatusNotFound, "User not found")
		} else {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get user details: "+err.Error())
		}
		c.Abort()
		return
	}

	profile.RegistrationDateLocalized = Services.LocalizeDateOnly(c, profile.RegistrationDate)

	charRows, err := db.Query("SELECT cb.id, cb.name, cb.total_episodes, cb.total_posts, cb.date_last_post, cb.character_status FROM character_base cb LEFT JOIN topics t ON cb.topic_id = t.id WHERE cb.user_id = ? AND (cb.topic_id IS NULL OR t.status != ?)", userID, Entities.DeletedTopic)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get user characters: "+err.Error())
		c.Abort()
		return
	}
	defer charRows.Close()

	for charRows.Next() {
		var char CharacterProfileListItem
		if err := charRows.Scan(&char.Id, &char.Name, &char.TotalEpisodes, &char.TotalPosts, &char.LastPostDate, &char.CharacterStatus); err != nil {
			continue
		}
		if char.LastPostDate != nil {
			s := Services.LocalizeTime(c, *char.LastPostDate)
			char.LastPostDateLocalized = &s
		}

		factionRows, err := db.Query("SELECT f.id, f.name FROM factions f JOIN character_faction cf ON f.id = cf.faction_id WHERE cf.character_id = ? AND f.level = 0", char.Id)
		if err == nil {
			var factions []Entities.Faction
			for factionRows.Next() {
				var faction Entities.Faction
				if err := factionRows.Scan(&faction.Id, &faction.Name); err == nil {
					factions = append(factions, faction)
				}
			}
			char.Factions = factions
			factionRows.Close()
		}

		profile.Characters = append(profile.Characters, char)
	}

	if profile.Characters == nil {
		profile.Characters = []CharacterProfileListItem{}
	}

	// mask_stats is keyed per user (not per mask), so stats are computed from source tables.
	maskRows, err := db.Query(`
		SELECT
			cpb.id,
			cpb.mask_name,
			cpb.avatar,
			(SELECT COUNT(*) FROM episode_mask em WHERE em.mask_id = cpb.id) AS total_episodes,
			(SELECT COUNT(*) FROM posts p
				WHERE p.character_profile_id = cpb.id
				  AND (p.is_deleted IS NULL OR p.is_deleted != 1)) AS total_posts,
			(SELECT MAX(p.date_created) FROM posts p
				WHERE p.character_profile_id = cpb.id
				  AND (p.is_deleted IS NULL OR p.is_deleted != 1)) AS date_last_post
		FROM character_profile_base cpb
		WHERE cpb.user_id = ? AND cpb.is_mask = 1
		  AND (cpb.is_archived IS NULL OR cpb.is_archived = 0)
	`, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get user masks: "+err.Error())
		c.Abort()
		return
	}
	defer maskRows.Close()

	for maskRows.Next() {
		var mask MaskProfileListItem
		if err := maskRows.Scan(&mask.Id, &mask.Name, &mask.Avatar, &mask.TotalEpisodes, &mask.TotalPosts, &mask.DateLastPost); err != nil {
			continue
		}
		if mask.DateLastPost != nil {
			s := Services.LocalizeTime(c, *mask.DateLastPost)
			mask.DateLastPostLocalized = &s
		}
		profile.Masks = append(profile.Masks, mask)
	}

	if profile.Masks == nil {
		profile.Masks = []MaskProfileListItem{}
	}

	if Features.IsCurrencyActive(db) {
		var amount int
		err := db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", userID).Scan(&amount)
		if err == nil {
			profile.CurrencyAmount = &amount
		} else if err == sql.ErrNoRows {
			zero := 0
			profile.CurrencyAmount = &zero
		}
	}

	if err := fillProfileEditFlags(&profile, Services.GetUserIdFromContext(c), db); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, profile)
}

// fillProfileEditFlags sets what viewerID may edit on the profile. User data is edited
// through settings by the user themselves, so that flag is only for other users.
func fillProfileEditFlags(profile *UserProfileResponse, viewerID int, db *sql.DB) error {
	if viewerID == 0 {
		return nil
	}
	isOwner := viewerID == profile.UserId
	canEditOthersData, _ := Services.HasPermission(viewerID, "edit_others_user_data", db)
	profileRights, err := Services.LoadEntityRights(db, viewerID, Services.EntityCharacterProfile)
	if err != nil {
		return fmt.Errorf("loading character profile rights of user %d: %w", viewerID, err)
	}
	maskRights, err := Services.LoadEntityRights(db, viewerID, Services.EntityMask)
	if err != nil {
		return fmt.Errorf("loading mask rights of user %d: %w", viewerID, err)
	}
	profile.CanEditUserData = !isOwner && canEditOthersData
	// Entity id 0 matches no one-off grant: these flags are about all of the user's profiles/masks.
	profile.CanEditMasks = maskRights.Can(Services.ActionEdit, 0, profile.UserId)
	profile.CanEditCharacterProfiles = profileRights.Can(Services.ActionEdit, 0, profile.UserId)
	if profile.CanEditUserData {
		if err := db.QueryRow("SELECT signature FROM users WHERE id = ?", profile.UserId).Scan(&profile.Signature); err != nil {
			return fmt.Errorf("loading signature of user %d: %w", profile.UserId, err)
		}
	}
	return nil
}

// UploadUserAvatar saves a new avatar image for the authenticated user.
func UploadUserAvatar(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}
	saveUploadedUserAvatar(c, db, userID)
}

// saveUploadedUserAvatar stores the request's "avatar" file as the user's avatar and writes
// the response. It returns true on success.
func saveUploadedUserAvatar(c *gin.Context, db *sql.DB, userID int) bool {
	file, _, err := c.Request.FormFile("avatar")
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "avatar file is required")
		c.Abort()
		return false
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to read uploaded file")
		c.Abort()
		return false
	}

	avatarURL, err := Services.SaveUserAvatar(data, userID, db)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, err.Error())
		c.Abort()
		return false
	}

	if _, err := db.Exec("UPDATE users SET avatar = ? WHERE id = ?", avatarURL, userID); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to save avatar")
		c.Abort()
		return false
	}

	c.JSON(http.StatusOK, gin.H{"avatar": avatarURL})
	return true
}

// UpdateSettings applies partial updates to the authenticated user's profile and preferences.
// Returns the full updated user object including roles.
func UpdateSettings(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	var req UpdateSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	var updates []string
	var args []interface{}

	if req.Avatar != nil {
		updates = append(updates, "avatar = ?")
		args = append(args, *req.Avatar)
	}
	if req.Timezone != nil {
		updates = append(updates, "interface_timezone = ?")
		args = append(args, *req.Timezone)
	}
	if req.Language != nil {
		updates = append(updates, "interface_language = ?")
		args = append(args, *req.Language)
	}
	if req.FontSize != nil {
		updates = append(updates, "interface_font_size = ?")
		args = append(args, *req.FontSize)
	}
	if req.InterfaceDesign.IsSet {
		updates = append(updates, "interface_design = ?")
		args = append(args, req.InterfaceDesign.Value)
	}
	if req.Signature.IsSet {
		updates = append(updates, "signature = ?")
		args = append(args, req.Signature.Value)
	}
	if req.EditorType != nil {
		updates = append(updates, "editor_type = ?")
		args = append(args, *req.EditorType)
	}
	if req.DoNotBlur != nil {
		updates = append(updates, "do_not_blur = ?")
		args = append(args, *req.DoNotBlur)
	}
	if req.Password != nil {
		dummyUser := Entities.User{}
		if err := dummyUser.HashPassword(*req.Password); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to hash password")
			c.Abort()
			return
		}
		updates = append(updates, "password = ?")
		args = append(args, dummyUser.Password)
	}

	if len(updates) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "No changes to update"})
		return
	}

	query := fmt.Sprintf("UPDATE users SET %s WHERE id = ?", strings.Join(updates, ", "))
	args = append(args, userID)

	_, err := db.Exec(query, args...)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update settings: "+err.Error())
		c.Abort()
		return
	}

	var user Entities.User
	err = db.QueryRow("SELECT id, username, avatar, interface_language, interface_timezone, interface_font_size, user_status, total_posts, total_general_posts, interface_design, signature, editor_type, do_not_blur FROM users WHERE id = ?", userID).Scan(&user.Id, &user.Username, &user.Avatar, &user.InterfaceLanguage, &user.InterfaceTimezone, &user.InterfaceFontSize, &user.UserStatus, &user.TotalPosts, &user.TotalGeneralPosts, &user.InterfaceDesign, &user.Signature, &user.EditorType, &user.DoNotBlur)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch updated user details")
		c.Abort()
		return
	}

	rolesQuery := `
		SELECT r.id, r.name
		FROM roles r
		INNER JOIN user_role ur ON r.id = ur.role_id
		WHERE ur.user_id = ?`
	rows, err := db.Query(rolesQuery, user.Id)
	if err == nil {
		defer rows.Close()
		user.Roles = []Entities.Role{}
		for rows.Next() {
			var role Entities.Role
			if err := rows.Scan(&role.Id, &role.Name); err == nil {
				role.Permissions = Services.GetRoleFrontendPermissions(role.Id, db)
				user.Roles = append(user.Roles, role)
			}
		}
		if Services.SiteFrom(c).IsSuperuserID(user.Id) {
			user.Roles = append(user.Roles, Entities.Role{Id: 0, Name: "superadmin", Permissions: []string{"show_admin_backup", "show_admin_ai_models"}})
			user.IsSuperuser = true
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Settings updated successfully",
		"user":    user,
	})
}

// SetDoNotBlurRequest is the payload for toggling the NSFW blur preference.
type SetDoNotBlurRequest struct {
	DoNotBlur bool `json:"do_not_blur"`
}

// SetDoNotBlur updates the NSFW image blur preference for the authenticated user.
func SetDoNotBlur(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	var req SetDoNotBlurRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	if _, err := db.Exec("UPDATE users SET do_not_blur = ? WHERE id = ?", req.DoNotBlur, userID); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update setting: "+err.Error())
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"do_not_blur": req.DoNotBlur})
}

// AdminUserListItem is a user entry in the admin user list, including activity stats.
type AdminUserListItem struct {
	Id                        int        `json:"id"`
	Username                  string     `json:"username"`
	UserStatus                int        `json:"user_status"`
	DateRegistered            *time.Time `json:"date_registered"`
	DateLastVisit             *time.Time `json:"date_last_visit"`
	CharacterCount            int        `json:"character_count"`
	LastGamePostDate          *time.Time `json:"last_game_post_date"`
	ArchiveDate               *time.Time `json:"archive_date"`
	ArchiveReason             *string    `json:"archive_reason"`
	DateRegisteredLocalized   *string    `json:"date_registered_localized,omitempty"`
	DateLastVisitLocalized    *string    `json:"date_last_visit_localized,omitempty"`
	LastGamePostDateLocalized *string    `json:"last_game_post_date_localized,omitempty"`
}

// GetAdminUserList returns all users with registration date, last visit, character count,
// and archive status. Excludes the system user (id = 1).
func GetAdminUserList(c *gin.Context, db *sql.DB) {
	rows, err := db.Query(`
		SELECT
			u.id,
			u.username,
			u.user_status,
			u.date_registered,
			u.date_last_visit,
			COUNT(c.id) AS character_count,
			MAX(c.date_last_post) AS last_game_post_date,
			u.archive_date,
			u.archive_reason
		FROM users u
		LEFT JOIN character_base c ON c.user_id = u.id
		WHERE u.id > 1
		GROUP BY u.id, u.username, u.user_status, u.date_registered, u.date_last_visit, u.archive_date, u.archive_reason
		ORDER BY u.username ASC
	`)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get users: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	users := []AdminUserListItem{}
	for rows.Next() {
		var u AdminUserListItem
		if err := rows.Scan(&u.Id, &u.Username, &u.UserStatus, &u.DateRegistered, &u.DateLastVisit, &u.CharacterCount, &u.LastGamePostDate, &u.ArchiveDate, &u.ArchiveReason); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan user: "+err.Error())
			c.Abort()
			return
		}
		if u.DateRegistered != nil {
			s := Services.LocalizeTime(c, *u.DateRegistered)
			u.DateRegisteredLocalized = &s
		}
		if u.DateLastVisit != nil {
			s := Services.LocalizeTime(c, *u.DateLastVisit)
			u.DateLastVisitLocalized = &s
		}
		if u.LastGamePostDate != nil {
			s := Services.LocalizeTime(c, *u.LastGamePostDate)
			u.LastGamePostDateLocalized = &s
		}
		users = append(users, u)
	}

	c.JSON(http.StatusOK, users)
}

// GetUserList returns users ordered alphabetically, each with their active characters.
// Archived users (self-archived or banned) are included only with ?include_archived=true.
func GetUserList(c *gin.Context, db *sql.DB) {
	statuses := []interface{}{Entities.ActiveUser}
	if c.Query("include_archived") == "true" {
		statuses = append(statuses, Entities.ArchivedUser)
	}

	users, err := queryUserList(db, statuses)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}
	if err := attachActiveCharacters(db, users); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, users)
}

func queryUserList(db *sql.DB, statuses []interface{}) ([]UserListItem, error) {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",")
	rows, err := db.Query("SELECT id, username, user_status, archive_date, archive_reason FROM users WHERE user_status IN ("+placeholders+") AND id > 1 ORDER BY username ASC", statuses...)
	if err != nil {
		return nil, fmt.Errorf("fetching users: %w", err)
	}
	defer rows.Close()

	users := []UserListItem{}
	for rows.Next() {
		user := UserListItem{Characters: []Entities.ShortCharacter{}}
		if err := rows.Scan(&user.Id, &user.Username, &user.UserStatus, &user.ArchiveDate, &user.ArchiveReason); err != nil {
			return nil, fmt.Errorf("scanning user: %w", err)
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// attachActiveCharacters loads the active characters of all listed users in one query.
func attachActiveCharacters(db *sql.DB, users []UserListItem) error {
	if len(users) == 0 {
		return nil
	}
	index := make(map[int]int, len(users))
	ids := make([]interface{}, len(users))
	for i, u := range users {
		index[u.Id] = i
		ids[i] = u.Id
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := append([]interface{}{Entities.ActiveCharacter}, ids...)
	rows, err := db.Query("SELECT user_id, id, name FROM character_base WHERE character_status = ? AND user_id IN ("+placeholders+") ORDER BY name ASC", args...)
	if err != nil {
		return fmt.Errorf("fetching user list characters: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var userID int
		var char Entities.ShortCharacter
		if err := rows.Scan(&userID, &char.Id, &char.Name); err != nil {
			return fmt.Errorf("scanning user list character: %w", err)
		}
		if i, ok := index[userID]; ok {
			users[i].Characters = append(users[i].Characters, char)
		}
	}
	return rows.Err()
}

// GetRecentActiveUsers returns users who visited within the last 24 hours, ordered alphabetically.
func GetRecentActiveUsers(c *gin.Context, db *sql.DB) {
	rows, err := db.Query(`
		SELECT id, username FROM users
		WHERE user_status = 0 AND id > 1
		AND date_last_visit >= NOW() - INTERVAL 24 HOUR
		ORDER BY username ASC
	`)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch recent users: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	users := []Entities.ShortUser{}
	for rows.Next() {
		var u Entities.ShortUser
		if err := rows.Scan(&u.Id, &u.Username); err != nil {
			continue
		}
		users = append(users, u)
	}

	c.JSON(http.StatusOK, users)
}

// GetRecentActiveCharacters returns characters whose owners visited within the last 24 hours.
func GetRecentActiveCharacters(c *gin.Context, db *sql.DB) {
	rows, err := db.Query(`
		SELECT c.id, c.name FROM character_base c
		JOIN users u ON u.id = c.user_id
		WHERE c.character_status = 0 AND u.user_status = 0 AND u.id > 1
		AND u.date_last_visit >= NOW() - INTERVAL 24 HOUR
		ORDER BY c.name ASC
	`)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch recent characters: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	characters := []Entities.ShortCharacter{}
	for rows.Next() {
		var ch Entities.ShortCharacter
		if err := rows.Scan(&ch.Id, &ch.Name); err != nil {
			continue
		}
		characters = append(characters, ch)
	}

	c.JSON(http.StatusOK, characters)
}

// ActiveUserInfo is one entry in the active-users activity list.
type ActiveUserInfo struct {
	UserID              int     `json:"user_id"`
	Username            string  `json:"username"`
	IsGuest             bool    `json:"is_guest,omitempty"`
	IsBot               bool    `json:"is_bot,omitempty"`
	BotName             string  `json:"bot_name,omitempty"`
	CurrentPageType     string  `json:"current_page_type"`
	CurrentPageId       *string `json:"current_page_id"`
	CurrentPageName     *string `json:"current_page_name"`
	LastActiveLocalized string  `json:"last_active"`
}

// buildActiveUserActivity assembles the active-user list for forUserID, applying subforum
// visibility rules so users cannot see who is reading subforums they cannot access.
// Topic names are only included when the viewer has read access to that subforum.
func buildActiveUserActivity(forUserID int, db *sql.DB) []ActiveUserInfo {
	locale := Services.GetUserLocale(forUserID, db)
	activeUsers := Services.SiteFor(db).Activity.GetActiveUsers()
	result := make([]ActiveUserInfo, 0, len(activeUsers))

	visibleSubforums, err := Services.GetVisibleSubforums(forUserID, "subforum_read", db)
	if err != nil {
		// With no visible subforums, topic names stay hidden: the safe fallback.
		Services.LogDBError(db, "loading visible subforums for active users", err)
	}
	visibleSubforumSet := make(map[int]bool, len(visibleSubforums))
	for _, id := range visibleSubforums {
		visibleSubforumSet[id] = true
	}

	guests := Services.SiteFor(db).Guests.GetActiveGuests()
	topics := loadActiveTopics(db, activeTopicIDs(activeUsers, guests))

	for _, u := range activeUsers {
		info := ActiveUserInfo{
			UserID:              u.UserID,
			Username:            u.Username,
			CurrentPageType:     u.CurrentPageType,
			LastActiveLocalized: Services.LocalizeTimeForUser(u.LastActive, locale),
		}

		switch u.CurrentPageType {
		case "direct-chat":
			// never reveal chat id
		case "topic":
			if t, ok := topics[u.CurrentPageId]; ok && visibleSubforumSet[t.subforumID] {
				info.CurrentPageId = &u.CurrentPageId
				info.CurrentPageName = &t.name
			}
		default:
			info.CurrentPageId = &u.CurrentPageId
		}

		result = append(result, info)
	}

	for _, g := range guests {
		info := ActiveUserInfo{
			IsGuest:             true,
			Username:            "#" + g.ShortID,
			IsBot:               g.Bot.IsBot,
			BotName:             g.Bot.Name,
			CurrentPageType:     g.CurrentPageType,
			LastActiveLocalized: Services.LocalizeTimeForUser(g.LastActive, locale),
		}
		if g.CurrentPageType == "topic" && g.CurrentPageId != "" {
			if t, ok := topics[g.CurrentPageId]; ok && visibleSubforumSet[t.subforumID] {
				info.CurrentPageId = &g.CurrentPageId
				info.CurrentPageName = &t.name
			}
		} else if g.CurrentPageType != "" && g.CurrentPageId != "" {
			info.CurrentPageId = &g.CurrentPageId
		}
		result = append(result, info)
	}

	return result
}

type activeTopic struct {
	subforumID int
	name       string
}

// activeTopicIDs returns the distinct topic ids that active users and guests are viewing.
func activeTopicIDs(users []*Services.UserActivity, guests []Services.GuestEntry) []string {
	seen := make(map[string]bool)
	ids := make([]string, 0)
	add := func(pageType, pageID string) {
		if pageType == "topic" && pageID != "" && !seen[pageID] {
			seen[pageID] = true
			ids = append(ids, pageID)
		}
	}
	for _, u := range users {
		add(u.CurrentPageType, u.CurrentPageId)
	}
	for _, g := range guests {
		add(g.CurrentPageType, g.CurrentPageId)
	}
	return ids
}

// loadActiveTopics loads subforum and name for the given topic ids in one query,
// keyed by the id as the activity storage reports it.
func loadActiveTopics(db *sql.DB, ids []string) map[string]activeTopic {
	topics := make(map[string]activeTopic, len(ids))
	if len(ids) == 0 {
		return topics
	}
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.Repeat("?,", len(ids)-1) + "?"
	rows, err := db.Query("SELECT id, subforum_id, name FROM topics WHERE id IN ("+placeholders+")", args...)
	if err != nil {
		Services.LogDBError(db, "loading topics for active users", err)
		return topics
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var t activeTopic
		if err := rows.Scan(&id, &t.subforumID, &t.name); err != nil {
			Services.LogDBError(db, "scanning topics for active users", err)
			return topics
		}
		topics[strconv.Itoa(id)] = t
	}
	Services.LogDBError(db, "iterating topics for active users", rows.Err())
	return topics
}

// BroadcastActiveUserActivity pushes updated activity data via WebSocket to every user
// currently viewing the active-users page.
func BroadcastActiveUserActivity(db *sql.DB) {
	viewers := Services.SiteFor(db).Activity.GetUsersOnPageType("active-users")
	if len(viewers) == 0 {
		return
	}
	for _, v := range viewers {
		Services.SiteFor(db).Hub.SendNotification(v.UserID, map[string]interface{}{
			"type": "active_users_activity_update",
			"data": buildActiveUserActivity(v.UserID, db),
		})
	}
}

// GetActiveUserActivity returns the current active-user activity list for the caller.
func GetActiveUserActivity(c *gin.Context, db *sql.DB) {
	currentUserID := Services.GetUserIdFromContext(c)
	c.JSON(http.StatusOK, buildActiveUserActivity(currentUserID, db))
}

// UpdateGuestLocation records a guest's current page for the active-users display
// and broadcasts the updated list to all viewers.
func UpdateGuestLocation(c *gin.Context, db *sql.DB) {
	var req struct {
		PageType string `json:"page_type" binding:"required"`
		PageId   string `json:"page_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	fingerprint := Services.GuestFingerprint(c.Request)
	bot := Services.DetectBot(c.Request.UserAgent())
	Services.SiteFor(db).Guests.UpdateLocation(fingerprint, req.PageType, req.PageId, bot)
	go BroadcastActiveUserActivity(db)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GetUserRoles returns all roles assigned to a given user.
func GetUserRoles(c *gin.Context, db *sql.DB) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid user ID")
		c.Abort()
		return
	}

	rows, err := db.Query(`SELECT r.id, r.name FROM roles r INNER JOIN user_role ur ON r.id = ur.role_id WHERE ur.user_id = ?`, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get user roles: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	roles := []Entities.Role{}
	for rows.Next() {
		var r Entities.Role
		if err := rows.Scan(&r.Id, &r.Name); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan role: "+err.Error())
			c.Abort()
			return
		}
		roles = append(roles, r)
	}

	c.JSON(http.StatusOK, roles)
}

// UpdateUserRoles replaces all role assignments for a user in a single transaction
// and forces a token refresh so the new permissions take effect immediately.
func UpdateUserRoles(c *gin.Context, db *sql.DB) {
	var req struct {
		UserID  int   `json:"user_id" binding:"required"`
		RoleIDs []int `json:"role_ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to start transaction: "+err.Error())
		c.Abort()
		return
	}

	if _, err := tx.Exec("DELETE FROM user_role WHERE user_id = ?", req.UserID); err != nil {
		tx.Rollback()
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to clear user roles: "+err.Error())
		c.Abort()
		return
	}

	for _, roleID := range req.RoleIDs {
		if _, err := tx.Exec("INSERT INTO user_role (user_id, role_id) VALUES (?, ?)", req.UserID, roleID); err != nil {
			tx.Rollback()
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to assign role: "+err.Error())
			c.Abort()
			return
		}
	}

	if err := tx.Commit(); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to commit transaction: "+err.Error())
		c.Abort()
		return
	}

	Services.NotifyUserRefresh(req.UserID, db)
	c.JSON(http.StatusOK, gin.H{"message": "User roles updated"})
}

// lockUserStatus reads and locks the user's row inside tx. It writes the error
// response itself and returns false when the user is missing or the query failed.
func lockUserStatus(c *gin.Context, tx *sql.Tx, userID int) (Entities.UserStatus, bool) {
	var status Entities.UserStatus
	err := tx.QueryRow("SELECT user_status FROM users WHERE id = ? FOR UPDATE", userID).Scan(&status)
	if err == sql.ErrNoRows {
		Middlewares.Fail(c, http.StatusNotFound, "User not found")
		c.Abort()
		return status, false
	}
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, fmt.Sprintf("loading status of user %d: %v", userID, err))
		c.Abort()
		return status, false
	}
	return status, true
}

// publishUserStatusChanged publishes UserStatusChanged when the status really changed.
func publishUserStatusChanged(db *sql.DB, userID int, oldStatus, newStatus Entities.UserStatus) {
	if oldStatus == newStatus {
		return
	}
	Events.Publish(db, Events.UserStatusChanged, Events.UserStatusChangedEvent{UserID: userID, OldStatus: oldStatus, NewStatus: newStatus})
}

// ArchiveAccount archives the authenticated user's own account and deactivates all characters.
func ArchiveAccount(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)

	tx, err := db.Begin()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to start transaction")
		c.Abort()
		return
	}
	defer tx.Rollback()

	oldStatus, ok := lockUserStatus(c, tx, userID)
	if !ok {
		return
	}
	if _, err := tx.Exec(
		"UPDATE users SET user_status = ?, archive_date = ?, archive_reason = ? WHERE id = ?",
		Entities.ArchivedUser, time.Now(), "User's decision", userID,
	); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to archive account: "+err.Error())
		c.Abort()
		return
	}

	archiveChangedChars, err := charactersLeavingStatus(db, userID, Entities.InactiveCharacter)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to load characters: "+err.Error())
		c.Abort()
		return
	}

	_, err = tx.Exec("UPDATE character_base SET character_status = ? WHERE user_id = ?", Entities.InactiveCharacter, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to deactivate characters: "+err.Error())
		c.Abort()
		return
	}

	if err := tx.Commit(); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to commit transaction")
		c.Abort()
		return
	}

	publishUserStatusChanged(db, userID, oldStatus, Entities.ArchivedUser)
	for _, ch := range archiveChangedChars {
		Events.Publish(db, Events.CharacterStatusChanged, Events.CharacterStatusChangedEvent{
			CharacterID: ch.id,
			UserID:      userID,
			OldStatus:   ch.oldStatus,
			NewStatus:   Entities.InactiveCharacter,
		})
	}

	c.JSON(http.StatusOK, gin.H{"user_status": Entities.ArchivedUser})
}

// ReactivateUser clears archive status and reactivates a user. Admin only.
func ReactivateUser(c *gin.Context, db *sql.DB) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid user ID")
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to start transaction")
		c.Abort()
		return
	}
	defer tx.Rollback()

	oldStatus, ok := lockUserStatus(c, tx, userID)
	if !ok {
		return
	}
	if _, err := tx.Exec(
		"UPDATE users SET user_status = ?, archive_date = NULL, archive_reason = NULL WHERE id = ?",
		Entities.ActiveUser, userID,
	); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to reactivate user: "+err.Error())
		c.Abort()
		return
	}
	if err := tx.Commit(); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to commit transaction")
		c.Abort()
		return
	}

	publishUserStatusChanged(db, userID, oldStatus, Entities.ActiveUser)
	c.JSON(http.StatusOK, gin.H{"user_status": Entities.ActiveUser})
}

// BanUser archives a user with an optional reason, deactivates their characters,
// and forces a token refresh. Admin only.
func BanUser(c *gin.Context, db *sql.DB) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid user ID")
		c.Abort()
		return
	}

	var body struct {
		Reason *string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body)

	tx, err := db.Begin()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to start transaction")
		c.Abort()
		return
	}
	defer tx.Rollback()

	oldStatus, ok := lockUserStatus(c, tx, userID)
	if !ok {
		return
	}
	if _, err := tx.Exec(
		"UPDATE users SET user_status = ?, archive_date = ?, archive_reason = ? WHERE id = ?",
		Entities.ArchivedUser, time.Now(), body.Reason, userID,
	); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to ban user: "+err.Error())
		c.Abort()
		return
	}

	banChangedChars, err := charactersLeavingStatus(db, userID, Entities.InactiveCharacter)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to load characters: "+err.Error())
		c.Abort()
		return
	}

	_, err = tx.Exec("UPDATE character_base SET character_status = ? WHERE user_id = ?", Entities.InactiveCharacter, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to deactivate characters: "+err.Error())
		c.Abort()
		return
	}

	if err := tx.Commit(); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to commit transaction")
		c.Abort()
		return
	}

	publishUserStatusChanged(db, userID, oldStatus, Entities.ArchivedUser)
	for _, ch := range banChangedChars {
		Events.Publish(db, Events.CharacterStatusChanged, Events.CharacterStatusChangedEvent{
			CharacterID: ch.id,
			UserID:      userID,
			OldStatus:   ch.oldStatus,
			NewStatus:   Entities.InactiveCharacter,
		})
	}

	Services.NotifyUserRefresh(userID, db)
	c.JSON(http.StatusOK, gin.H{"user_status": Entities.ArchivedUser})
}

// UpdateUserDataRequest is the payload for editing another user's public data.
type UpdateUserDataRequest struct {
	Username  *string        `json:"username"`
	Avatar    *string        `json:"avatar"`
	Signature NullableString `json:"signature"`
}

// requireEditOthersUserData aborts with 403 unless the caller holds edit_others_user_data.
// It returns true when the request was aborted.
func requireEditOthersUserData(c *gin.Context, db *sql.DB) bool {
	if ok, _ := Services.HasPermission(Services.GetUserIdFromContext(c), "edit_others_user_data", db); ok {
		return false
	}
	Middlewares.Fail(c, http.StatusForbidden, "You do not have permission to edit this user")
	c.Abort()
	return true
}

// UpdateUserData changes another user's username, avatar or signature.
func UpdateUserData(c *gin.Context, db *sql.DB) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid user ID")
		c.Abort()
		return
	}
	if requireEditOthersUserData(c, db) {
		return
	}

	var req UpdateUserDataRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	err = Services.UpdateUserData(userID, Services.UserDataUpdate{
		Username:     req.Username,
		Avatar:       req.Avatar,
		SetSignature: req.Signature.IsSet,
		Signature:    req.Signature.Value,
	}, db)
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	switch {
	case errors.Is(err, Services.ErrUserNotFound):
		Middlewares.Fail(c, http.StatusNotFound, "User not found")
	case errors.Is(err, Services.ErrUsernameLength):
		Middlewares.Fail(c, http.StatusBadRequest, Services.T(localizer, "user.error.username_length"))
	case errors.Is(err, Services.ErrUsernameTaken):
		Middlewares.Fail(c, http.StatusConflict, Services.T(localizer, "user.error.username_taken"))
	case err != nil:
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update user: "+err.Error())
	default:
		c.JSON(http.StatusOK, gin.H{"message": "User updated successfully"})
		return
	}
	c.Abort()
}

// UploadOtherUserAvatar saves a new avatar image for another user.
func UploadOtherUserAvatar(c *gin.Context, db *sql.DB) {
	userID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid user ID")
		c.Abort()
		return
	}
	if requireEditOthersUserData(c, db) {
		return
	}
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE id = ?)", userID).Scan(&exists); err != nil || !exists {
		Middlewares.Fail(c, http.StatusNotFound, "User not found")
		c.Abort()
		return
	}
	if saveUploadedUserAvatar(c, db, userID) {
		Services.NotifyUserRefresh(userID, db)
	}
}

// UserAutocomplete returns up to 10 users matching a username search term.
// If episode_id is provided, results are limited to participants of that episode.
func UserAutocomplete(c *gin.Context, db *sql.DB) {
	term := c.Param("term")

	var rows *sql.Rows
	var err error

	if episodeIDStr := c.Query("episode_id"); episodeIDStr != "" {
		episodeID, convErr := strconv.Atoi(episodeIDStr)
		if convErr != nil {
			Middlewares.Fail(c, http.StatusBadRequest, "Invalid episode_id")
			c.Abort()
			return
		}
		rows, err = db.Query(`
			SELECT DISTINCT u.id, u.username
			FROM users u
			JOIN character_base cb ON cb.user_id = u.id
			JOIN episode_character ec ON ec.character_id = cb.id
			WHERE ec.episode_id = ? AND u.username LIKE ? AND u.user_status = 0
			LIMIT 10`,
			episodeID, "%"+term+"%",
		)
	} else {
		rows, err = db.Query(
			"SELECT id, username FROM users WHERE username LIKE ? AND user_status = 0 LIMIT 10",
			"%"+term+"%",
		)
	}

	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get users: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	users := []Entities.ShortUser{}
	for rows.Next() {
		var u Entities.ShortUser
		if err := rows.Scan(&u.Id, &u.Username); err != nil {
			continue
		}
		users = append(users, u)
	}

	c.JSON(http.StatusOK, users)
}

type characterStatusChange struct {
	id        int
	oldStatus Entities.CharacterStatus
}

// charactersLeavingStatus lists the user's characters whose status differs from newStatus,
// i.e. the ones a bulk update to newStatus will actually change.
func charactersLeavingStatus(db *sql.DB, userID int, newStatus Entities.CharacterStatus) ([]characterStatusChange, error) {
	rows, err := db.Query(
		"SELECT id, character_status FROM character_base WHERE user_id = ? AND character_status != ?",
		userID, newStatus,
	)
	if err != nil {
		return nil, fmt.Errorf("loading characters of user %d: %w", userID, err)
	}
	defer rows.Close()
	var changes []characterStatusChange
	for rows.Next() {
		var ch characterStatusChange
		if err := rows.Scan(&ch.id, &ch.oldStatus); err != nil {
			return nil, fmt.Errorf("reading characters of user %d: %w", userID, err)
		}
		changes = append(changes, ch)
	}
	return changes, rows.Err()
}
