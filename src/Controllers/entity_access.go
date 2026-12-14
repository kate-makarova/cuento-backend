package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

var entityAccessErrors = []struct {
	err    error
	status int
	key    string
}{
	{Services.ErrEntityTypeUnknown, http.StatusNotFound, "entity_access.error.not_found"},
	{Services.ErrEntityNotFound, http.StatusNotFound, "entity_access.error.not_found"},
	{Services.ErrEntityGrantNotFound, http.StatusNotFound, "entity_access.error.not_found"},
	{Services.ErrEntityGrantInvalid, http.StatusBadRequest, "entity_access.error.invalid_action"},
	{Services.ErrEntitySubjectType, http.StatusBadRequest, "entity_access.error.subject_type"},
	{Services.ErrEntitySubjectAbsent, http.StatusBadRequest, "entity_access.error.subject_not_found"},
}

// failEntityAccess answers a service error with its status and localized message, or 500.
func failEntityAccess(c *gin.Context, err error, action string) {
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	for _, e := range entityAccessErrors {
		if errors.Is(err, e.err) {
			Middlewares.Fail(c, e.status, Services.T(localizer, e.key))
			c.Abort()
			return
		}
	}
	Middlewares.Fail(c, http.StatusInternalServerError, action+": "+err.Error())
	c.Abort()
}

// failEntityForbidden answers 403 with the shared localized message.
func failEntityForbidden(c *gin.Context) {
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	Middlewares.Fail(c, http.StatusForbidden, Services.T(localizer, "entity_access.error.forbidden"))
	c.Abort()
}

// requireEntityAction loads one entity and checks that the caller may perform action on it. It
// answers the request itself (404 or 403) and returns false when the caller cannot go on.
func requireEntityAction(c *gin.Context, db *sql.DB, entityType string, id int, action string) (Services.EntityRef, bool) {
	ref, err := Services.LoadEntityRef(db, entityType, id)
	if err != nil {
		failEntityAccess(c, err, "Failed to load "+entityType)
		return ref, false
	}
	ok, err := Services.CanOnEntity(db, Services.GetUserIdFromContext(c), ref, action)
	if err != nil {
		failEntityAccess(c, err, "Failed to check permissions")
		return ref, false
	}
	if !ok {
		failEntityForbidden(c)
		return ref, false
	}
	return ref, true
}

// entityActionAllowed reports whether the caller may perform action on one entity, for the can_*
// flags of a response. A failed check counts as not allowed and is logged.
func entityActionAllowed(c *gin.Context, db *sql.DB, entityType string, id int, action string) bool {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		return false
	}
	ref, err := Services.LoadEntityRef(db, entityType, id)
	if err == nil {
		var ok bool
		if ok, err = Services.CanOnEntity(db, userID, ref, action); err == nil {
			return ok
		}
	}
	Services.LogDBError(db, fmt.Sprintf("checking %s on %s %d", action, entityType, id), err)
	return false
}

// entityAccessFlagsFor returns what the caller may do with one entity, for the can_* flags of a
// response; nothing when the caller cannot read it. A failed check is logged and allows nothing.
func entityAccessFlagsFor(c *gin.Context, db *sql.DB, entityType string, id int) Entities.EntityAccessFlags {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		return Entities.EntityAccessFlags{}
	}
	ref, err := Services.LoadEntityRef(db, entityType, id)
	if err == nil {
		var readable bool
		if readable, err = Services.CanReadEntity(db, userID, ref); err == nil {
			if !readable {
				return Entities.EntityAccessFlags{}
			}
			var rights Services.EntityRights
			if rights, err = Services.LoadEntityRights(db, userID, entityType); err == nil {
				return rights.Flags(id, ref.OwnerID)
			}
		}
	}
	Services.LogDBError(db, fmt.Sprintf("checking access to %s %d", entityType, id), err)
	return Entities.EntityAccessFlags{}
}

// canCreateEntity reports whether the caller may create entities of entityType.
func canCreateEntity(c *gin.Context, db *sql.DB, entityType string) (bool, error) {
	rights, err := Services.LoadEntityRights(db, Services.GetUserIdFromContext(c), entityType)
	if err != nil {
		return false, err
	}
	return rights.Can(Services.ActionCreate, 0, 0), nil
}

// loadManagedEntity reads :type and :id, loads the entity and checks manage_access on it.
func loadManagedEntity(c *gin.Context, db *sql.DB) (Services.EntityRef, bool) {
	id, ok := intParam(c, "id")
	if !ok {
		return Services.EntityRef{}, false
	}
	return requireEntityAction(c, db, c.Param("type"), id, Services.ActionManageAccess)
}

type entityAccessAction struct {
	Action string `json:"action"`
	Label  string `json:"label"`
}

// respondEntityAccess sends the grants on ref and the actions that can be granted on it.
func respondEntityAccess(c *gin.Context, db *sql.DB, ref Services.EntityRef) {
	grants, err := Services.ListEntityGrants(db, ref)
	if err != nil {
		failEntityAccess(c, err, "Failed to list access")
		return
	}
	roles, err := Services.ListGrantableRoles(db)
	if err != nil {
		failEntityAccess(c, err, "Failed to list roles")
		return
	}
	def, _ := Services.EntityTypeByName(ref.Type)
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	actions := []entityAccessAction{}
	for _, a := range def.Actions {
		if def.ValidScope(a, Services.ScopeOne) {
			actions = append(actions, entityAccessAction{Action: a, Label: Services.T(localizer, Services.EntityActionLabelKey(a))})
		}
	}
	c.JSON(http.StatusOK, gin.H{"grants": grants, "actions": actions, "roles": roles})
}

// GetEntityAccess lists the one-off grants on one entity (GET /entity-access/:type/:id).
func GetEntityAccess(c *gin.Context, db *sql.DB) {
	ref, ok := loadManagedEntity(c, db)
	if !ok {
		return
	}
	respondEntityAccess(c, db, ref)
}

type entityGrantRequest struct {
	SubjectType string `json:"subject_type"`
	SubjectID   int    `json:"subject_id"`
	Action      string `json:"action"`
}

// GrantEntityAccess grants one action on one entity to a user, character, faction or role
// (POST /entity-access/:type/:id/grant) and answers with the updated list.
func GrantEntityAccess(c *gin.Context, db *sql.DB) {
	ref, ok := loadManagedEntity(c, db)
	if !ok {
		return
	}
	var req entityGrantRequest
	if !bindJSON(c, &req) {
		return
	}
	in := Services.EntityGrantInput{SubjectType: req.SubjectType, SubjectID: req.SubjectID, Action: req.Action}
	if err := Services.AddEntityGrant(db, ref, in, Services.GetUserIdFromContext(c)); err != nil {
		failEntityAccess(c, err, "Failed to grant access")
		return
	}
	respondEntityAccess(c, db, ref)
}

// RevokeEntityAccess removes a one-off grant (POST /entity-access/delete/:id).
func RevokeEntityAccess(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	grantRef, err := Services.EntityOfGrant(db, id)
	if err != nil {
		failEntityAccess(c, err, "Failed to load grant")
		return
	}
	ref, ok := requireEntityAction(c, db, grantRef.Type, grantRef.ID, Services.ActionManageAccess)
	if !ok {
		return
	}
	if err := Services.DeleteEntityGrant(db, id); err != nil {
		failEntityAccess(c, err, "Failed to revoke access")
		return
	}
	respondEntityAccess(c, db, ref)
}
