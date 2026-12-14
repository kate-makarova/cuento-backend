package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
)

// entityPermissionsSeededSetting is the global_settings prefix marking an entity type whose
// role grants were set up; the type name follows it.
const entityPermissionsSeededSetting = "entity_permissions_seeded_"

// InitEntityPermissions gives each entity type its starting role grants, once per forum: from
// the legacy type-3 permissions where the forum has them, otherwise the defaults. A type is
// marked in global_settings when done, so grants an admin removed later are not restored.
// It runs at startup, before the site serves requests.
func InitEntityPermissions(db *sql.DB) error {
	for _, def := range EntityCatalogue {
		if err := initEntityType(db, def.Type); err != nil {
			return err
		}
	}
	return nil
}

func initEntityType(db *sql.DB, entityType string) error {
	marker := entityPermissionsSeededSetting + entityType
	var value string
	err := db.QueryRow("SELECT setting_value FROM global_settings WHERE setting_name = ?", marker).Scan(&value)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("checking %s: %w", marker, err)
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting %s permission setup: %w", entityType, err)
	}
	defer tx.Rollback()

	grants, legacyKeys, err := startingEntityGrants(tx, entityType)
	if err != nil {
		return err
	}
	roleIDs, err := loadRoleIDs(tx)
	if err != nil {
		return err
	}
	if err := insertRoleEntityGrants(tx, grants, roleIDs); err != nil {
		return err
	}
	for _, key := range legacyKeys {
		if _, err := tx.Exec("DELETE FROM role_permission WHERE type = 3 AND permission = ?", key); err != nil {
			return fmt.Errorf("removing legacy permission %s: %w", key, err)
		}
	}
	if _, err := tx.Exec("INSERT INTO global_settings (setting_name, setting_value) VALUES (?, '1')", marker); err != nil {
		return fmt.Errorf("marking %s: %w", marker, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing %s permission setup: %w", entityType, err)
	}
	return nil
}

// startingEntityGrants returns the defaults of entityType, where every legacy key the forum still
// holds replaces the default grants it covers by grants to the roles holding it. It also returns
// the type-3 legacy keys found, to be removed (subforum permissions stay).
func startingEntityGrants(tx *sql.Tx, entityType string) ([]RoleEntityGrant, []string, error) {
	legacyHolders := map[string][]int{}
	var keys []string
	for _, legacy := range legacyEntityPermissions[entityType] {
		var roles []int
		var err error
		if legacy.fromSubforums() {
			roles, err = rolesHoldingSubforumPermission(tx, legacy.Key, legacy.TopicType)
		} else {
			roles, err = rolesHoldingBackendPermission(tx, legacy.Key)
		}
		if err != nil {
			return nil, nil, err
		}
		if len(roles) == 0 {
			continue
		}
		legacyHolders[legacy.Key] = roles
		if !legacy.fromSubforums() {
			keys = append(keys, legacy.Key)
		}
	}
	return MergeLegacyEntityGrants(defaultEntityGrants(entityType), entityType, legacyHolders), keys, nil
}

// rolesHoldingSubforumPermission returns the roles holding key (e.g. subforum_edit_own_topic) on
// any subforum that has topics of topicType.
func rolesHoldingSubforumPermission(tx *sql.Tx, key string, topicType Entities.TopicType) ([]int, error) {
	rows, err := tx.Query(`SELECT DISTINCT rp.role_id FROM role_permission rp
		WHERE rp.type = 1 AND rp.permission IN (
			SELECT DISTINCT CONCAT(?, ':', t.subforum_id) FROM topics t WHERE t.type = ? AND t.subforum_id IS NOT NULL)`,
		key, topicType)
	if err != nil {
		return nil, fmt.Errorf("loading roles holding %s for topic type %d: %w", key, topicType, err)
	}
	defer rows.Close()
	var roles []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning roles holding %s: %w", key, err)
		}
		roles = append(roles, id)
	}
	return roles, rows.Err()
}

// MergeLegacyEntityGrants replaces the default grants covered by each held legacy key (its
// actions with its scope) by grants of the same to the roles that held the key.
func MergeLegacyEntityGrants(defaults []RoleEntityGrant, entityType string, legacyHolders map[string][]int) []RoleEntityGrant {
	covered := map[[2]string]bool{}
	var fromLegacy []RoleEntityGrant
	for _, legacy := range legacyEntityPermissions[entityType] {
		roles, held := legacyHolders[legacy.Key]
		if !held {
			continue
		}
		for _, action := range legacy.Actions {
			covered[[2]string{action, legacy.Scope}] = true
			for _, role := range roles {
				fromLegacy = append(fromLegacy, RoleEntityGrant{RoleID: role, EntityType: entityType, Action: action, Scope: legacy.Scope})
			}
		}
	}
	var out []RoleEntityGrant
	for _, g := range defaults {
		if !covered[[2]string{g.Action, g.Scope}] {
			out = append(out, g)
		}
	}
	return append(out, fromLegacy...)
}

func rolesHoldingBackendPermission(tx *sql.Tx, key string) ([]int, error) {
	rows, err := tx.Query("SELECT role_id FROM role_permission WHERE type = 3 AND permission = ?", key)
	if err != nil {
		return nil, fmt.Errorf("loading roles holding %s: %w", key, err)
	}
	defer rows.Close()
	var roles []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning roles holding %s: %w", key, err)
		}
		roles = append(roles, id)
	}
	return roles, rows.Err()
}
