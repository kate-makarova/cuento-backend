package Services

import (
	"database/sql"
	"fmt"
)

// EntityActionView is one action of an entity type in the admin matrix.
type EntityActionView struct {
	Action string   `json:"action"`
	Label  string   `json:"label"`
	Scopes []string `json:"scopes"` // scopes a role grant may use: all, and own when the type has owners
}

// EntityTypeView is one entity type in the admin matrix.
type EntityTypeView struct {
	Type    string             `json:"type"`
	Label   string             `json:"label"`
	Actions []EntityActionView `json:"actions"`
}

// EntityPermissionMatrix is the entity section of the admin permission page: the catalogue and
// the role grants with scope all or own.
type EntityPermissionMatrix struct {
	Types  []EntityTypeView  `json:"types"`
	Grants []RoleEntityGrant `json:"grants"`
}

// EntityTypeViews returns the catalogue with localized labels.
func EntityTypeViews(db *sql.DB, lang string) []EntityTypeView {
	localizer := NewLocalizer(db, lang)
	views := make([]EntityTypeView, 0, len(EntityCatalogue))
	for _, def := range EntityCatalogue {
		view := EntityTypeView{Type: def.Type, Label: T(localizer, EntityTypeLabelKey(def.Type))}
		for _, action := range def.Actions {
			scopes := []string{ScopeAll}
			if def.ValidScope(action, ScopeOwn) {
				scopes = append(scopes, ScopeOwn)
			}
			view.Actions = append(view.Actions, EntityActionView{Action: action, Label: T(localizer, EntityActionLabelKey(action)), Scopes: scopes})
		}
		views = append(views, view)
	}
	return views
}

// GetEntityPermissionMatrix returns the catalogue and every role grant with scope all or own.
func GetEntityPermissionMatrix(db *sql.DB, lang string) (EntityPermissionMatrix, error) {
	m := EntityPermissionMatrix{Types: EntityTypeViews(db, lang), Grants: []RoleEntityGrant{}}
	rows, err := db.Query(`SELECT subject_id, entity_type, action, scope FROM entity_permissions
		WHERE subject_type = 'role' AND scope IN ('all', 'own')`)
	if err != nil {
		return m, fmt.Errorf("loading role entity grants: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var g RoleEntityGrant
		if err := rows.Scan(&g.RoleID, &g.EntityType, &g.Action, &g.Scope); err != nil {
			return m, fmt.Errorf("scanning role entity grants: %w", err)
		}
		m.Grants = append(m.Grants, g)
	}
	if err := rows.Err(); err != nil {
		return m, fmt.Errorf("reading role entity grants: %w", err)
	}
	return m, nil
}

// ValidRoleEntityGrant reports whether g fits the catalogue. Role existence is not checked here.
func ValidRoleEntityGrant(g RoleEntityGrant) bool {
	def, ok := EntityTypeByName(g.EntityType)
	return ok && g.Scope != ScopeOne && def.ValidScope(g.Action, g.Scope)
}

// ReplaceRoleEntityGrants replaces every role grant with scope all or own by grants, inside tx.
// One-off grants are kept. Grants that don't fit the catalogue or name an unknown role are skipped.
func ReplaceRoleEntityGrants(tx *sql.Tx, grants []RoleEntityGrant, roleIDs map[int]bool) error {
	if _, err := tx.Exec("DELETE FROM entity_permissions WHERE subject_type = 'role' AND scope IN ('all', 'own')"); err != nil {
		return fmt.Errorf("clearing role entity grants: %w", err)
	}
	return insertRoleEntityGrants(tx, grants, roleIDs)
}

func insertRoleEntityGrants(tx *sql.Tx, grants []RoleEntityGrant, roleIDs map[int]bool) error {
	for _, g := range grants {
		if !roleIDs[g.RoleID] || !ValidRoleEntityGrant(g) {
			continue
		}
		if _, err := tx.Exec(`INSERT IGNORE INTO entity_permissions
			(subject_type, subject_id, entity_type, action, scope, entity_id) VALUES ('role', ?, ?, ?, ?, 0)`,
			g.RoleID, g.EntityType, g.Action, g.Scope); err != nil {
			return fmt.Errorf("granting %s %s (%s) to role %d: %w", g.EntityType, g.Action, g.Scope, g.RoleID, err)
		}
	}
	return nil
}

func loadRoleIDs(q interface {
	Query(string, ...interface{}) (*sql.Rows, error)
}) (map[int]bool, error) {
	rows, err := q.Query("SELECT id FROM roles")
	if err != nil {
		return nil, fmt.Errorf("loading roles: %w", err)
	}
	defer rows.Close()
	ids := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning roles: %w", err)
		}
		ids[id] = true
	}
	return ids, rows.Err()
}
