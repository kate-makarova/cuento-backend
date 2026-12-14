package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

type PlaylistRequest struct {
	Name string `json:"name"`
}

type PlaylistEntryRequest struct {
	Title      string `json:"title"`
	Url        string `json:"url"`
	SourceSite string `json:"source_site"`
}

func (r PlaylistEntryRequest) input() Services.PlaylistEntryInput {
	return Services.PlaylistEntryInput{Title: r.Title, Url: r.Url, SourceSite: r.SourceSite}
}

// PlaylistEntriesRequest adds several tracks at once, all from one source.
type PlaylistEntriesRequest struct {
	SourceSite string `json:"source_site"`
	Entries    []struct {
		Title string `json:"title"`
		Url   string `json:"url"`
	} `json:"entries"`
}

func (r PlaylistEntriesRequest) rows() []Services.PlaylistEntryInput {
	rows := make([]Services.PlaylistEntryInput, len(r.Entries))
	for i, e := range r.Entries {
		rows[i] = Services.PlaylistEntryInput{Title: e.Title, Url: e.Url}
	}
	return rows
}

type PlaylistEntryMoveRequest struct {
	Direction string `json:"direction"`
}

type AssociationRequest struct {
	PlaylistId int    `json:"playlist_id"`
	EntityType string `json:"entity_type"`
	EntityId   int    `json:"entity_id"`
}

// playlistErrors maps service errors to a status and a backend locale key.
var playlistErrors = []struct {
	err    error
	status int
	key    string
}{
	{Services.ErrPlaylistNotFound, http.StatusNotFound, "playlist.error.not_found"},
	{Services.ErrPlaylistEntryNotFound, http.StatusNotFound, "playlist.error.entry_not_found"},
	{Services.ErrPlaylistNameLength, http.StatusBadRequest, "playlist.error.name_length"},
	{Services.ErrPlaylistEntryTitle, http.StatusBadRequest, "playlist.error.entry_title"},
	{Services.ErrPlaylistEntryURL, http.StatusBadRequest, "playlist.error.entry_url"},
	{Services.ErrPlaylistFull, http.StatusBadRequest, "playlist.error.full"},
	{Services.ErrPlaylistMoveDirection, http.StatusBadRequest, "playlist.error.move_direction"},
	{Services.ErrPlaylistNoEntries, http.StatusBadRequest, "playlist.error.no_entries"},
	{Services.ErrAssociationNotFound, http.StatusNotFound, "playlist.error.association_not_found"},
	{Services.ErrAssociationTargetType, http.StatusBadRequest, "playlist.error.target_type"},
	{Services.ErrAssociationTarget, http.StatusNotFound, "playlist.error.target_not_found"},
	{Services.ErrAssociationExists, http.StatusConflict, "playlist.error.association_exists"},
	{Services.ErrAssociationNotPending, http.StatusConflict, "playlist.error.association_not_pending"},
	{Services.ErrPlaylistForbidden, http.StatusForbidden, "playlist.error.forbidden"},
	{Services.ErrAssociationNoApprover, http.StatusBadRequest, "playlist.error.no_approver"},
}

// playlistRowErrorKeys are the messages naming a row of a batch add, by the row's error.
var playlistRowErrorKeys = map[error]string{
	Services.ErrPlaylistEntryTitle: "playlist.error.entry_title_row",
	Services.ErrPlaylistEntryURL:   "playlist.error.entry_url_row",
}

// failPlaylist answers a service error with its status and localized message, or 500.
func failPlaylist(c *gin.Context, err error, action string) {
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	var rowErr *Services.PlaylistRowError
	if errors.As(err, &rowErr) {
		if key, ok := playlistRowErrorKeys[rowErr.Err]; ok {
			Middlewares.Fail(c, http.StatusBadRequest, Services.TData(localizer, key, map[string]interface{}{"Row": rowErr.Row}))
			c.Abort()
			return
		}
	}
	for _, e := range playlistErrors {
		if errors.Is(err, e.err) {
			Middlewares.Fail(c, e.status, Services.T(localizer, e.key))
			c.Abort()
			return
		}
	}
	Middlewares.Fail(c, http.StatusInternalServerError, action+": "+err.Error())
	c.Abort()
}

// requireEditablePlaylist checks that the caller may edit a playlist. It answers the request
// itself and returns false when the caller cannot go on.
func requireEditablePlaylist(c *gin.Context, playlistID int, db *sql.DB) bool {
	return requirePlaylistAction(c, playlistID, Services.ActionEdit, db)
}

// requirePlaylistAction checks that the caller may perform action on a playlist.
func requirePlaylistAction(c *gin.Context, playlistID int, action string, db *sql.DB) bool {
	owner, err := Services.GetPlaylistOwner(playlistID, db)
	if err != nil {
		failPlaylist(c, err, "Failed to load playlist")
		return false
	}
	rights, err := loadPlaylistRights(c, db)
	if err != nil {
		failPlaylist(c, err, "Failed to check permissions")
		return false
	}
	if !rights.Can(action, playlistID, owner) {
		failPlaylist(c, Services.ErrPlaylistForbidden, "")
		return false
	}
	return true
}

// requireEditableEntry checks that the caller may edit the playlist of the track in :id.
func requireEditableEntry(c *gin.Context, db *sql.DB) (int, bool) {
	entryID, ok := intParam(c, "id")
	if !ok {
		return 0, false
	}
	playlistID, err := Services.GetPlaylistEntryPlaylist(entryID, db)
	if err != nil {
		failPlaylist(c, err, "Failed to load track")
		return 0, false
	}
	return entryID, requireEditablePlaylist(c, playlistID, db)
}

// loadReadableTarget loads a target and answers with denied (404 or 403) when the caller may not
// read its subforum.
func loadReadableTarget(c *gin.Context, entityType string, entityID int, denied error, db *sql.DB) (Services.AssociationTarget, bool) {
	target, err := Services.LoadAssociationTarget(entityType, entityID, db)
	if err != nil {
		failPlaylist(c, err, "Failed to load target")
		return target, false
	}
	canRead, err := Services.CanReadAssociationTarget(Services.GetUserIdFromContext(c), target, db)
	if err != nil {
		failPlaylist(c, err, "Failed to check permissions")
		return target, false
	}
	if !canRead {
		failPlaylist(c, denied, "")
		return target, false
	}
	return target, true
}

func loadPlaylistRights(c *gin.Context, db *sql.DB) (Services.EntityRights, error) {
	return Services.LoadEntityRights(db, Services.GetUserIdFromContext(c), Services.EntityPlaylist)
}

func ListMyPlaylists(c *gin.Context, db *sql.DB) {
	items, hasMore, err := Services.ListMyPlaylists(Services.GetUserIdFromContext(c), pageQuery(c), db)
	if err != nil {
		failPlaylist(c, err, "Failed to list playlists")
		return
	}
	c.JSON(http.StatusOK, gin.H{"playlists": items, "has_more": hasMore})
}

func GetPlaylist(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	p, err := Services.GetPlaylist(id, db)
	if err != nil {
		failPlaylist(c, err, "Failed to load playlist")
		return
	}
	rights, err := loadPlaylistRights(c, db)
	if err != nil {
		failPlaylist(c, err, "Failed to check permissions")
		return
	}
	p.EntityAccessFlags = rights.Flags(p.Id, p.CreatedBy)
	c.JSON(http.StatusOK, p)
}

func CreatePlaylist(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	rights, err := loadPlaylistRights(c, db)
	if err != nil {
		failPlaylist(c, err, "Failed to check permissions")
		return
	}
	if !rights.Can(Services.ActionCreate, 0, 0) {
		failPlaylist(c, Services.ErrPlaylistForbidden, "")
		return
	}
	var req PlaylistRequest
	if !bindJSON(c, &req) {
		return
	}
	id, err := Services.CreatePlaylist(req.Name, userID, db)
	if err != nil {
		failPlaylist(c, err, "Failed to create playlist")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func UpdatePlaylist(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok || !requireEditablePlaylist(c, id, db) {
		return
	}
	var req PlaylistRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := Services.RenamePlaylist(id, req.Name, db); err != nil {
		failPlaylist(c, err, "Failed to update playlist")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func DeletePlaylist(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok || !requirePlaylistAction(c, id, Services.ActionDelete, db) {
		return
	}
	if err := Services.DeletePlaylist(id, db); err != nil {
		failPlaylist(c, err, "Failed to delete playlist")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func CreatePlaylistEntries(c *gin.Context, db *sql.DB) {
	playlistID, ok := intParam(c, "id")
	if !ok || !requireEditablePlaylist(c, playlistID, db) {
		return
	}
	var req PlaylistEntriesRequest
	if !bindJSON(c, &req) {
		return
	}
	added, err := Services.AddPlaylistEntries(playlistID, req.SourceSite, req.rows(), db)
	if err != nil {
		failPlaylist(c, err, "Failed to add tracks")
		return
	}
	c.JSON(http.StatusOK, gin.H{"added": added})
}

func UpdatePlaylistEntry(c *gin.Context, db *sql.DB) {
	entryID, ok := requireEditableEntry(c, db)
	if !ok {
		return
	}
	var req PlaylistEntryRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := Services.UpdatePlaylistEntry(entryID, req.input(), db); err != nil {
		failPlaylist(c, err, "Failed to update track")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": entryID})
}

func DeletePlaylistEntry(c *gin.Context, db *sql.DB) {
	entryID, ok := requireEditableEntry(c, db)
	if !ok {
		return
	}
	if err := Services.DeletePlaylistEntry(entryID, db); err != nil {
		failPlaylist(c, err, "Failed to delete track")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": entryID})
}

func MovePlaylistEntry(c *gin.Context, db *sql.DB) {
	entryID, ok := requireEditableEntry(c, db)
	if !ok {
		return
	}
	var req PlaylistEntryMoveRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := Services.MovePlaylistEntry(entryID, req.Direction, db); err != nil {
		failPlaylist(c, err, "Failed to move track")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": entryID})
}

// GetTargetAssociations returns the playlists attached to a character, wanted character or
// episode that the caller may see, and whether the caller may attach one.
func GetTargetAssociations(c *gin.Context, db *sql.DB) {
	entityID, ok := intParam(c, "entity_id")
	if !ok {
		return
	}
	target, ok := loadReadableTarget(c, c.Param("entity_type"), entityID, Services.ErrAssociationTarget, db)
	if !ok {
		return
	}
	userID := Services.GetUserIdFromContext(c)
	seeAssociations, err := Services.HasPermission(userID, "see_associations", db)
	if err != nil {
		failPlaylist(c, err, "Failed to check permissions")
		return
	}
	rights, err := loadPlaylistRights(c, db)
	if err != nil {
		failPlaylist(c, err, "Failed to check permissions")
		return
	}
	canAttach := userID != 0 && rights.CanSome(Services.ActionEdit)
	approved, pending, err := Services.ListTargetAssociations(target, userID, seeAssociations, db)
	if err != nil {
		failPlaylist(c, err, "Failed to load associations")
		return
	}
	c.JSON(http.StatusOK, gin.H{"approved": approved, "pending": pending, "can_attach": canAttach})
}

func CreateAssociation(c *gin.Context, db *sql.DB) {
	var req AssociationRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.PlaylistId <= 0 || req.EntityId <= 0 {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid playlist_id or entity_id")
		c.Abort()
		return
	}
	if !requireEditablePlaylist(c, req.PlaylistId, db) {
		return
	}
	target, ok := loadReadableTarget(c, req.EntityType, req.EntityId, Services.ErrPlaylistForbidden, db)
	if !ok {
		return
	}
	id, status, err := Services.AttachPlaylist(req.PlaylistId, target, Services.GetUserIdFromContext(c), db)
	if err != nil {
		failPlaylist(c, err, "Failed to attach playlist")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "status": status})
}

func reviewAssociation(c *gin.Context, db *sql.DB, approve bool) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := Services.ReviewPlaylistAssociation(id, Services.GetUserIdFromContext(c), approve, db); err != nil {
		failPlaylist(c, err, "Failed to review association")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func ApproveAssociation(c *gin.Context, db *sql.DB) { reviewAssociation(c, db, true) }

func DeclineAssociation(c *gin.Context, db *sql.DB) { reviewAssociation(c, db, false) }

func DeleteAssociation(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := Services.RemovePlaylistAssociation(id, Services.GetUserIdFromContext(c), db); err != nil {
		failPlaylist(c, err, "Failed to remove association")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}
