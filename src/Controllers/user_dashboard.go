package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

var dashboardEpisodeGroups = map[string]Entities.EpisodeStatus{
	"active":   Entities.ActiveEpisode,
	"finished": Entities.FinishedEpisode,
	"inactive": Entities.InactiveEpisode,
}

// GetDashboardTabs lists the current user's active characters and their masks in active scenes.
func GetDashboardTabs(c *gin.Context, db *sql.DB) {
	tabs, err := Services.ListDashboardTabs(Services.GetUserIdFromContext(c), db)
	if err != nil {
		failDashboard(c, err, "Failed to list dashboard tabs")
		return
	}
	c.JSON(http.StatusOK, tabs)
}

// GetDashboardCreatePermissions lists, per subforum, which kinds of topics the current user may create there.
func GetDashboardCreatePermissions(c *gin.Context, db *sql.DB) {
	list, err := Services.ListSubforumCreatePermissions(Services.GetUserIdFromContext(c), db)
	if err != nil {
		failDashboard(c, err, "Failed to load create permissions")
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetDashboardEpisodes returns a page of the active, finished or inactive scenes of the current user's
// character or mask.
func GetDashboardEpisodes(c *gin.Context, db *sql.DB) {
	kind := Entities.DashboardTabKind(c.Param("kind"))
	status, okGroup := dashboardEpisodeGroups[c.Param("group")]
	if (kind != Entities.DashboardCharacterTab && kind != Entities.DashboardMaskTab) || !okGroup {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid kind or group")
		c.Abort()
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	userID := Services.GetUserIdFromContext(c)
	if err := Services.CheckDashboardOwner(kind, id, userID, db); err != nil {
		failDashboard(c, err, "Failed to check owner")
		return
	}
	items, hasMore, err := Services.ListDashboardEpisodes(kind, id, status, userID, pageQuery(c), db)
	if err != nil {
		failDashboard(c, err, "Failed to list scenes")
		return
	}
	localizeDashboardEpisodes(c, items)
	c.JSON(http.StatusOK, gin.H{"episodes": items, "has_more": hasMore})
}

// GetDashboardFactions returns the factions of the current user's character with their new scenes and
// linked topics.
func GetDashboardFactions(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "character_id")
	if !ok {
		return
	}
	userID := Services.GetUserIdFromContext(c)
	if err := Services.CheckDashboardOwner(Entities.DashboardCharacterTab, id, userID, db); err != nil {
		failDashboard(c, err, "Failed to check owner")
		return
	}
	factions, err := Services.ListDashboardFactions(id, userID, db)
	if err != nil {
		failDashboard(c, err, "Failed to list factions")
		return
	}
	for i := range factions {
		localizeDashboardEpisodes(c, factions[i].NewEpisodes)
		for j := range factions[i].Topics {
			factions[i].Topics[j].DateLastPostLocalized = localizeOptionalTime(c, factions[i].Topics[j].DateLastPost)
		}
	}
	c.JSON(http.StatusOK, factions)
}

func localizeDashboardEpisodes(c *gin.Context, items []Entities.DashboardEpisode) {
	for i := range items {
		items[i].DateLastPostLocalized = localizeOptionalTime(c, items[i].DateLastPost)
	}
}

func localizeOptionalTime(c *gin.Context, t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := Services.LocalizeTime(c, *t)
	return &s
}

// failDashboard answers 403 when the character or mask is not the user's, 500 otherwise.
func failDashboard(c *gin.Context, err error, action string) {
	if errors.Is(err, Services.ErrDashboardNotOwner) {
		Middlewares.Fail(c, http.StatusForbidden, Services.T(Services.GetUserLocaleFromContext(c).Localizer(), "user_dashboard.error.not_owner"))
	} else {
		Middlewares.Fail(c, http.StatusInternalServerError, action+": "+err.Error())
	}
	c.Abort()
}
