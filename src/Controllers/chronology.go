package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

type ChronologyRequest struct {
	Title                   string `json:"title"`
	FactionId               *int   `json:"faction_id"`
	FreeFormatDateId        int    `json:"free_format_date_id"`
	EpisodeDateField        string `json:"episode_date_field"`
	EpisodeDescriptionField string `json:"episode_description_field"`
}

func (r ChronologyRequest) input() Services.ChronologyInput {
	return Services.ChronologyInput{
		Title:                   r.Title,
		FactionId:               r.FactionId,
		FreeFormatDateId:        r.FreeFormatDateId,
		EpisodeDateField:        r.EpisodeDateField,
		EpisodeDescriptionField: r.EpisodeDescriptionField,
	}
}

type ChronologyEventRequest struct {
	EpisodeId           *int64                 `json:"episode_id"`
	Title               string                 `json:"title"`
	Date                map[string]interface{} `json:"date"`
	Description         string                 `json:"description"`
	CharacterIds        []int                  `json:"character_ids"`
	OverrideDescription bool                   `json:"override_description"`
	IsEventGroup        bool                   `json:"is_event_group"`
	ParentEventGroup    *int64                 `json:"parent_event_group"`
}

func (r ChronologyEventRequest) input() Services.ChronologyEventInput {
	return Services.ChronologyEventInput{
		EpisodeId:           r.EpisodeId,
		Title:               r.Title,
		Date:                r.Date,
		Description:         r.Description,
		CharacterIds:        r.CharacterIds,
		OverrideDescription: r.OverrideDescription,
		IsEventGroup:        r.IsEventGroup,
		ParentEventGroup:    r.ParentEventGroup,
	}
}

// chronologyErrors maps service errors to a status and a backend locale key.
var chronologyErrors = []struct {
	err    error
	status int
	key    string
}{
	{Services.ErrChronologyNotFound, http.StatusNotFound, "chronology.error.not_found"},
	{Services.ErrChronologyEventNotFound, http.StatusNotFound, "chronology.error.event_not_found"},
	{Services.ErrFactionNotFound, http.StatusNotFound, "chronology.error.faction_not_found"},
	{Services.ErrChronologyTitleLength, http.StatusBadRequest, "chronology.error.title_length"},
	{Services.ErrChronologyCalendarNotFound, http.StatusBadRequest, "chronology.error.calendar_not_found"},
	{Services.ErrChronologyFactionNotFound, http.StatusBadRequest, "chronology.error.faction_not_found"},
	{Services.ErrChronologyEpisodeDateField, http.StatusBadRequest, "chronology.error.episode_date_field"},
	{Services.ErrChronologyEpisodeDescField, http.StatusBadRequest, "chronology.error.episode_description_field"},
	{Services.ErrChronologyCalendarLocked, http.StatusConflict, "chronology.error.calendar_locked"},
	{Services.ErrEventTitleLength, http.StatusBadRequest, "chronology.error.event_title_length"},
	{Services.ErrEventDateRequired, http.StatusBadRequest, "chronology.error.event_date_required"},
	{Services.ErrEventDescriptionRequired, http.StatusBadRequest, "chronology.error.event_description_required"},
	{Services.ErrEventEpisodeNotFound, http.StatusBadRequest, "chronology.error.episode_not_found"},
	{Services.ErrEventEpisodeForbidden, http.StatusForbidden, "chronology.error.episode_forbidden"},
	{Services.ErrEventEpisodeLinked, http.StatusConflict, "chronology.error.episode_linked"},
	{Services.ErrEventCharacterNotFound, http.StatusBadRequest, "chronology.error.character_not_found"},
	{Services.ErrEventGroupEpisode, http.StatusBadRequest, "chronology.error.group_episode"},
	{Services.ErrEventParentNotFound, http.StatusBadRequest, "chronology.error.parent_not_found"},
	{Services.ErrEventParentNotGroup, http.StatusBadRequest, "chronology.error.parent_not_group"},
	{Services.ErrEventParentCycle, http.StatusBadRequest, "chronology.error.parent_cycle"},
	{Services.ErrEventTooDeep, http.StatusBadRequest, "chronology.error.too_deep"},
	{Services.ErrEventGroupHasEvents, http.StatusConflict, "chronology.error.group_has_events"},
}

// failChronology answers a service error with its status and localized message, or 500.
func failChronology(c *gin.Context, err error, action string) {
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	for _, e := range chronologyErrors {
		if errors.Is(err, e.err) {
			Middlewares.Fail(c, e.status, Services.T(localizer, e.key))
			c.Abort()
			return
		}
	}
	Middlewares.Fail(c, http.StatusInternalServerError, action+": "+err.Error())
	c.Abort()
}

func failChronologyForbidden(c *gin.Context) {
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	Middlewares.Fail(c, http.StatusForbidden, Services.T(localizer, "chronology.error.forbidden"))
	c.Abort()
}

func intParam(c *gin.Context, name string) (int, bool) {
	id, err := strconv.Atoi(c.Param(name))
	if err != nil || id <= 0 {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid "+name)
		c.Abort()
		return 0, false
	}
	return id, true
}

func pageQuery(c *gin.Context) int {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func bindJSON(c *gin.Context, req interface{}) bool {
	if err := c.ShouldBindJSON(req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return false
	}
	return true
}

// loadEditableChronology loads a chronology and checks that the caller may edit it. It
// answers the request itself and returns false when the caller cannot go on.
func loadEditableChronology(c *gin.Context, id int, db *sql.DB) (Entities.Chronology, bool) {
	return loadChronologyFor(c, id, Services.ActionEdit, db)
}

// loadChronologyFor loads a chronology and checks that the caller may perform action on it.
func loadChronologyFor(c *gin.Context, id int, action string, db *sql.DB) (Entities.Chronology, bool) {
	ch, err := Services.GetChronology(id, db)
	if err != nil {
		failChronology(c, err, "Failed to load chronology")
		return ch, false
	}
	rights, err := Services.LoadEntityRights(db, Services.GetUserIdFromContext(c), Services.EntityChronology)
	if err != nil {
		failChronology(c, err, "Failed to check permissions")
		return ch, false
	}
	if !rights.Can(action, ch.Id, ch.CreatedBy) {
		failChronologyForbidden(c)
		return ch, false
	}
	return ch, true
}

// loadEditableEventChronology finds the chronology of an event and checks that the caller may edit it.
func loadEditableEventChronology(c *gin.Context, db *sql.DB) (Entities.Chronology, int64, bool) {
	eventID, ok := intParam(c, "id")
	if !ok {
		return Entities.Chronology{}, 0, false
	}
	chronologyID, err := Services.GetEventChronologyId(int64(eventID), db)
	if err != nil {
		failChronology(c, err, "Failed to load event")
		return Entities.Chronology{}, 0, false
	}
	ch, ok := loadEditableChronology(c, chronologyID, db)
	return ch, int64(eventID), ok
}

// ListChronologies returns a page of chronologies, optionally of one faction (?faction_id=).
func ListChronologies(c *gin.Context, db *sql.DB) {
	var factionID *int
	if raw := c.Query("faction_id"); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil {
			Middlewares.Fail(c, http.StatusBadRequest, "Invalid faction_id")
			c.Abort()
			return
		}
		factionID = &id
	}
	items, hasMore, err := Services.ListChronologies(factionID, pageQuery(c), db)
	if err != nil {
		failChronology(c, err, "Failed to list chronologies")
		return
	}
	canCreate, err := canCreateEntity(c, db, Services.EntityChronology)
	if err != nil {
		failChronology(c, err, "Failed to check permissions")
		return
	}
	c.JSON(http.StatusOK, gin.H{"chronologies": items, "has_more": hasMore, "can_create": canCreate})
}

func GetChronology(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ch, err := Services.GetChronology(id, db)
	if err != nil {
		failChronology(c, err, "Failed to load chronology")
		return
	}
	rights, err := Services.LoadEntityRights(db, Services.GetUserIdFromContext(c), Services.EntityChronology)
	if err != nil {
		failChronology(c, err, "Failed to check permissions")
		return
	}
	ch.EntityAccessFlags = rights.Flags(ch.Id, ch.CreatedBy)
	c.JSON(http.StatusOK, ch)
}

// GetChronologyEvents returns a page of the timeline; ?order=asc puts the oldest first.
func GetChronologyEvents(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ch, err := Services.GetChronology(id, db)
	if err != nil {
		failChronology(c, err, "Failed to load chronology")
		return
	}
	events, hasMore, err := Services.GetChronologyEvents(ch, Services.GetUserIdFromContext(c), c.Query("order") == "asc", pageQuery(c), db)
	if err != nil {
		failChronology(c, err, "Failed to load events")
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": events, "has_more": hasMore})
}

func CreateChronology(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	canCreate, err := canCreateEntity(c, db, Services.EntityChronology)
	if err != nil {
		failChronology(c, err, "Failed to check permissions")
		return
	}
	if !canCreate {
		failChronologyForbidden(c)
		return
	}
	var req ChronologyRequest
	if !bindJSON(c, &req) {
		return
	}
	id, err := Services.CreateChronology(req.input(), userID, db)
	if err != nil {
		failChronology(c, err, "Failed to create chronology")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func UpdateChronology(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ch, ok := loadEditableChronology(c, id, db)
	if !ok {
		return
	}
	var req ChronologyRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := Services.UpdateChronology(ch, req.input(), db); err != nil {
		failChronology(c, err, "Failed to update chronology")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func DeleteChronology(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if _, ok := loadChronologyFor(c, id, Services.ActionDelete, db); !ok {
		return
	}
	if err := Services.DeleteChronology(id, db); err != nil {
		failChronology(c, err, "Failed to delete chronology")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

// GetChronologyEpisodeValues tells the event form which values an episode provides for the
// chronology, so it can ask for the rest.
func GetChronologyEpisodeValues(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	episodeID, ok := intParam(c, "episode_id")
	if !ok {
		return
	}
	ch, ok := loadEditableChronology(c, id, db)
	if !ok {
		return
	}
	values, err := Services.GetEpisodeEventValues(ch, int64(episodeID), Services.GetUserIdFromContext(c), db)
	if err != nil {
		failChronology(c, err, "Failed to load episode")
		return
	}
	c.JSON(http.StatusOK, values)
}

// GetChronologyEventGroups lists the chronology's event groups for the event form's parent picker.
func GetChronologyEventGroups(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if _, ok := loadEditableChronology(c, id, db); !ok {
		return
	}
	groups, err := Services.GetChronologyEventGroups(id, db)
	if err != nil {
		failChronology(c, err, "Failed to load event groups")
		return
	}
	c.JSON(http.StatusOK, gin.H{"groups": groups})
}

func CreateChronologyEvent(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ch, ok := loadEditableChronology(c, id, db)
	if !ok {
		return
	}
	var req ChronologyEventRequest
	if !bindJSON(c, &req) {
		return
	}
	eventID, err := Services.CreateChronologyEvent(ch, req.input(), Services.GetUserIdFromContext(c), db)
	if err != nil {
		failChronology(c, err, "Failed to create event")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": eventID})
}

func UpdateChronologyEvent(c *gin.Context, db *sql.DB) {
	ch, eventID, ok := loadEditableEventChronology(c, db)
	if !ok {
		return
	}
	var req ChronologyEventRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := Services.UpdateChronologyEvent(ch, eventID, req.input(), Services.GetUserIdFromContext(c), db); err != nil {
		failChronology(c, err, "Failed to update event")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": eventID})
}

func DeleteChronologyEvent(c *gin.Context, db *sql.DB) {
	_, eventID, ok := loadEditableEventChronology(c, db)
	if !ok {
		return
	}
	if err := Services.DeleteChronologyEvent(eventID, db); err != nil {
		failChronology(c, err, "Failed to delete event")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": eventID})
}

// loadFactionViewer returns what the caller may do with faction id and whether they may see it
// while it is pending or inactive (only those who may edit or approve it can). It answers the
// request itself and returns false when the check fails.
func loadFactionViewer(c *gin.Context, db *sql.DB, id int) (Entities.EntityAccessFlags, bool, bool) {
	rights, err := Services.LoadEntityRights(db, Services.GetUserIdFromContext(c), Services.EntityFaction)
	if err != nil {
		failChronology(c, err, "Failed to check permissions")
		return Entities.EntityAccessFlags{}, false, false
	}
	access := rights.Flags(id, 0)
	return access, access.CanEdit || rights.Can(Services.ActionApprove, id, 0), true
}

// GetFactionPage returns a faction for its public page and whether the viewer may create
// chronologies. Faction managers also see pending and inactive factions.
func GetFactionPage(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "faction_id")
	if !ok {
		return
	}
	access, manager, ok := loadFactionViewer(c, db, id)
	if !ok {
		return
	}
	faction, err := Services.GetFactionPage(id, manager, db)
	if err != nil {
		failChronology(c, err, "Failed to load faction")
		return
	}
	canCreate, err := canCreateEntity(c, db, Services.EntityChronology)
	if err != nil {
		failChronology(c, err, "Failed to check permissions")
		return
	}
	c.JSON(http.StatusOK, gin.H{"faction": faction, "can_create_chronology": canCreate, "access": access})
}
