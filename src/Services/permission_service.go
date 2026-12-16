package Services

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Router"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

type PermissionType int

const (
	EndpointPermission PermissionType = 0
	SubforumPermission PermissionType = 1
	FrontendPermission PermissionType = 2
	BackendPermission  PermissionType = 3
)

// FrontendPermissions is the authoritative static list of all frontend permission keys.
var FrontendPermissions = map[string]string{
	"show_admin_page":                  "permission.show_admin_page",
	"show_add_immunity_button":         "permission.show_add_immunity_button",
	"show_character_sheet_admin_block": "permission.show_character_sheet_admin_block",
	"show_ai_chat_navlink":             "permission.show_ai_chat_navlink",
	"can_create_story_arc":             "permission.can_create_story_arc",
}

var BackendPermissions = map[string]string{
	"edit_others_user_data": "permission.edit_others_user_data",
	"see_associations":      "permission.see_associations",
}

var SubforumPermissions = map[string]string{
	"subforum_read":                          "permission.subforum_read",
	"subforum_create_general_topic":          "permission.subforum_create_general_topic",
	"subforum_create_episode_topic":          "permission.subforum_create_episode_topic",
	"subforum_create_character_topic":        "permission.subforum_create_character_topic",
	"subforum_create_wanted_character_topic": "permission.subforum_create_wanted_character_topic",
	"subforum_create_lore_topic":             "permission.subforum_create_lore_topic",
	"subforum_post":                          "permission.subforum_post",
	"subforum_delete_topic":                  "permission.subforum_delete_topic",
	"subforum_delete_others_topic":           "permission.subforum_delete_others_topic",
	"subforum_edit_others_post":              "permission.subforum_edit_others_post",
	"subforum_edit_own_post":                 "permission.subforum_edit_own_post",
	"subforum_edit_others_topic":             "permission.subforum_edit_others_topic",
	"subforum_edit_own_topic":                "permission.subforum_edit_own_topic",
	"subforum_delete_own_post":               "permission.subforum_delete_own_post",
	"subforum_delete_others_post":            "permission.subforum_delete_others_post",
}

// subforumPermissionOrder is the order the admin page lists subforum permissions in.
var subforumPermissionOrder = []string{
	"subforum_read",
	"subforum_create_general_topic",
	"subforum_create_episode_topic",
	"subforum_create_character_topic",
	"subforum_create_wanted_character_topic",
	"subforum_create_lore_topic",
	"subforum_post",
	"subforum_delete_topic",
	"subforum_delete_others_topic",
	"subforum_edit_others_post",
	"subforum_edit_own_post",
	"subforum_edit_others_topic",
	"subforum_edit_own_topic",
	"subforum_delete_own_post",
	"subforum_delete_others_post",
}

type PermissionMatrixObject struct {
	Roles           map[int]string          `json:"roles"`
	Permissions     map[string]string       `json:"permissions"`
	Matrix          map[string]map[int]bool `json:"matrix"`
	PermissionOrder []string                `json:"permission_order"`
	// Subforums is set only on the subforum matrix: its permissions and permission_order hold the
	// bare keys (subforum_post) and its matrix the per-subforum ones (subforum_post:5).
	Subforums []SubforumRef `json:"subforums,omitempty"`
}

// SubforumRef names one subforum in the subforum permission matrix.
type SubforumRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func GetEndpointPermissionMatrix(db *sql.DB, lang string) (PermissionMatrixObject, error) {
	// 1. Fetch all roles
	roleRows, err := db.Query("SELECT id, name FROM roles")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer roleRows.Close()

	roleMap := make(map[int]string)
	for roleRows.Next() {
		var role Entities.Role
		if err := roleRows.Scan(&role.Id, &role.Name); err != nil {
			return PermissionMatrixObject{}, err
		}
		roleMap[role.Id] = role.Name
	}

	// 2. Fetch all existing role-permission relationships
	permRows, err := db.Query("SELECT role_id, permission FROM role_permission WHERE type = 0")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer permRows.Close()

	existingPerms := make(map[string]map[int]bool) // permission -> roleID -> true
	for permRows.Next() {
		var roleID int
		var permission string
		if err := permRows.Scan(&roleID, &permission); err != nil {
			continue
		}
		if _, ok := roleMap[roleID]; ok {
			if _, ok := existingPerms[permission]; !ok {
				existingPerms[permission] = make(map[int]bool)
			}
			existingPerms[permission][roleID] = true
		}
	}

	// 3. Build the full matrix, permissions map, and ordered list of keys
	permissionMatrix := make(map[string]map[int]bool)
	permissionsMap := make(map[string]string)
	permissionOrder := make([]string, len(Router.ProtectedRoutes))

	localizer := NewLocalizer(db, lang)
	for i, route := range Router.ProtectedRoutes {
		permission := route.Path
		permissionOrder[i] = permission
		permissionsMap[permission] = T(localizer, route.Definition)
		permissionMatrix[permission] = make(map[int]bool)
		for roleID := range roleMap {
			if rolesWithPerm, ok := existingPerms[permission]; ok {
				permissionMatrix[permission][roleID] = rolesWithPerm[roleID]
			} else {
				permissionMatrix[permission][roleID] = false
			}
		}
	}

	return PermissionMatrixObject{
		Roles:           roleMap,
		Permissions:     permissionsMap,
		Matrix:          permissionMatrix,
		PermissionOrder: permissionOrder,
	}, nil
}

func GetFrontendPermissionMatrix(db *sql.DB, lang string) (PermissionMatrixObject, error) {
	roleRows, err := db.Query("SELECT id, name FROM roles")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer roleRows.Close()

	roleMap := make(map[int]string)
	for roleRows.Next() {
		var role Entities.Role
		if err := roleRows.Scan(&role.Id, &role.Name); err != nil {
			return PermissionMatrixObject{}, err
		}
		roleMap[role.Id] = role.Name
	}

	permRows, err := db.Query("SELECT role_id, permission FROM role_permission WHERE type = 2")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer permRows.Close()

	existingPerms := make(map[string]map[int]bool)
	for permRows.Next() {
		var roleID int
		var permission string
		if err := permRows.Scan(&roleID, &permission); err != nil {
			continue
		}
		if _, ok := roleMap[roleID]; ok {
			if _, ok := existingPerms[permission]; !ok {
				existingPerms[permission] = make(map[int]bool)
			}
			existingPerms[permission][roleID] = true
		}
	}

	permissionMatrix := make(map[string]map[int]bool)
	permissionsMap := make(map[string]string)
	permissionOrder := make([]string, 0, len(FrontendPermissions))

	localizer := NewLocalizer(db, lang)
	for permKey, permDef := range FrontendPermissions {
		permissionOrder = append(permissionOrder, permKey)
		permissionsMap[permKey] = T(localizer, permDef)
		permissionMatrix[permKey] = make(map[int]bool)
		for roleID := range roleMap {
			if rolesWithPerm, ok := existingPerms[permKey]; ok {
				permissionMatrix[permKey][roleID] = rolesWithPerm[roleID]
			} else {
				permissionMatrix[permKey][roleID] = false
			}
		}
	}

	return PermissionMatrixObject{
		Roles:           roleMap,
		Permissions:     permissionsMap,
		Matrix:          permissionMatrix,
		PermissionOrder: permissionOrder,
	}, nil
}

func GetBackendPermissionMatrix(db *sql.DB, lang string) (PermissionMatrixObject, error) {
	roleRows, err := db.Query("SELECT id, name FROM roles")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer roleRows.Close()

	roleMap := make(map[int]string)
	for roleRows.Next() {
		var role Entities.Role
		if err := roleRows.Scan(&role.Id, &role.Name); err != nil {
			return PermissionMatrixObject{}, err
		}
		roleMap[role.Id] = role.Name
	}

	permRows, err := db.Query("SELECT role_id, permission FROM role_permission WHERE type = 3")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer permRows.Close()

	existingPerms := make(map[string]map[int]bool)
	for permRows.Next() {
		var roleID int
		var permission string
		if err := permRows.Scan(&roleID, &permission); err != nil {
			continue
		}
		if _, ok := roleMap[roleID]; ok {
			if _, ok := existingPerms[permission]; !ok {
				existingPerms[permission] = make(map[int]bool)
			}
			existingPerms[permission][roleID] = true
		}
	}

	permissionMatrix := make(map[string]map[int]bool)
	permissionsMap := make(map[string]string)
	permissionOrder := make([]string, 0, len(BackendPermissions))

	localizer := NewLocalizer(db, lang)
	for permKey, permDef := range BackendPermissions {
		permissionOrder = append(permissionOrder, permKey)
		permissionsMap[permKey] = T(localizer, permDef)
		permissionMatrix[permKey] = make(map[int]bool)
		for roleID := range roleMap {
			if rolesWithPerm, ok := existingPerms[permKey]; ok {
				permissionMatrix[permKey][roleID] = rolesWithPerm[roleID]
			} else {
				permissionMatrix[permKey][roleID] = false
			}
		}
	}

	return PermissionMatrixObject{
		Roles:           roleMap,
		Permissions:     permissionsMap,
		Matrix:          permissionMatrix,
		PermissionOrder: permissionOrder,
	}, nil
}

// GetUserRoleNames returns the names of userID's roles, ordered by role id.
func GetUserRoleNames(db *sql.DB, userID int) ([]string, error) {
	rows, err := db.Query(`
		SELECT r.name
		FROM user_role ur
		JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ?
		ORDER BY r.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("loading roles of user %d: %w", userID, err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name sql.NullString
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning roles of user %d: %w", userID, err)
		}
		names = append(names, name.String)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading roles of user %d: %w", userID, err)
	}
	return names, nil
}

// GetRoleFrontendPermissions returns the list of frontend permission keys granted to a given role.
// RoleHolderIDs returns the existing users that have at least one role.
func RoleHolderIDs(db *sql.DB) ([]int, error) {
	ids, err := queryInts(db, "SELECT DISTINCT ur.user_id FROM user_role ur JOIN users u ON u.id = ur.user_id")
	if err != nil {
		return nil, fmt.Errorf("loading role holders: %w", err)
	}
	return ids, nil
}

func GetRoleFrontendPermissions(roleID int, db *sql.DB) []string {
	rows, err := db.Query(
		"SELECT permission FROM role_permission WHERE type = 2 AND role_id = ?",
		roleID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var perms []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err == nil {
			if _, valid := FrontendPermissions[p]; valid {
				perms = append(perms, p)
			}
		}
	}
	return perms
}

func GetSubforumPermissionMatrix(db *sql.DB, lang string) (PermissionMatrixObject, error) {
	// 1. Fetch all roles
	roleRows, err := db.Query("SELECT id, name FROM roles")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer roleRows.Close()

	roleMap := make(map[int]string)
	for roleRows.Next() {
		var role Entities.Role
		if err := roleRows.Scan(&role.Id, &role.Name); err != nil {
			return PermissionMatrixObject{}, err
		}
		roleMap[role.Id] = role.Name
	}

	// 2. Fetch all subforums
	subforumRows, err := db.Query("SELECT id, name FROM subforums ORDER BY id")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer subforumRows.Close()

	subforums := []SubforumRef{}
	for subforumRows.Next() {
		var sub SubforumRef
		if err := subforumRows.Scan(&sub.ID, &sub.Name); err != nil {
			return PermissionMatrixObject{}, err
		}
		subforums = append(subforums, sub)
	}

	// 3. Fetch all existing subforum role-permission relationships
	permRows, err := db.Query("SELECT role_id, permission FROM role_permission WHERE type = 1")
	if err != nil {
		return PermissionMatrixObject{}, err
	}
	defer permRows.Close()

	existingPerms := make(map[string]map[int]bool) // permission -> roleID -> true
	for permRows.Next() {
		var roleID int
		var permission string
		if err := permRows.Scan(&roleID, &permission); err != nil {
			continue
		}
		if _, ok := roleMap[roleID]; ok {
			if _, ok := existingPerms[permission]; !ok {
				existingPerms[permission] = make(map[int]bool)
			}
			existingPerms[permission][roleID] = true
		}
	}

	// 4. Build the matrix (per-subforum keys) and the bare permission labels and order
	permissionMatrix := make(map[string]map[int]bool)
	labels := make(map[string]string, len(subforumPermissionOrder))
	localizer := NewLocalizer(db, lang)
	for _, permKey := range subforumPermissionOrder {
		labels[permKey] = T(localizer, SubforumPermissions[permKey])
	}
	for _, sub := range subforums {
		for _, permKey := range subforumPermissionOrder {
			permissionString := fmt.Sprintf("%s:%d", permKey, sub.ID)
			permissionMatrix[permissionString] = make(map[int]bool)
			for roleID := range roleMap {
				permissionMatrix[permissionString][roleID] = existingPerms[permissionString][roleID]
			}
		}
	}

	return PermissionMatrixObject{
		Roles:           roleMap,
		Permissions:     labels,
		Matrix:          permissionMatrix,
		PermissionOrder: subforumPermissionOrder,
		Subforums:       subforums,
	}, nil
}

func UpdatePermissionMatrix(permissions []string, entityGrants []RoleEntityGrant, db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to start transaction: %w", err)
	}
	defer tx.Rollback() // Rollback on error

	// 1. Get all roles to map names to IDs
	roleRows, err := tx.Query("SELECT id, name FROM roles")
	if err != nil {
		return fmt.Errorf("failed to fetch roles: %w", err)
	}
	defer roleRows.Close()

	roleNameToID := make(map[string]int)
	for roleRows.Next() {
		var role Entities.Role
		if err := roleRows.Scan(&role.Id, &role.Name); err != nil {
			return fmt.Errorf("failed to scan role: %w", err)
		}
		roleNameToID[role.Name] = role.Id
	}

	// 2. Wipe all old permissions
	if _, err := tx.Exec("DELETE FROM role_permission"); err != nil {
		return fmt.Errorf("failed to delete old permissions: %w", err)
	}

	// 3. Prepare for bulk insert
	stmt, err := tx.Prepare("INSERT INTO role_permission (type, role_id, permission) VALUES (?, ?, ?)")
	if err != nil {
		return fmt.Errorf("failed to prepare insert statement: %w", err)
	}
	defer stmt.Close()

	// 4. Parse and insert new permissions
	for _, p := range permissions {
		parts := strings.SplitN(p, ".", 3)
		if len(parts) != 3 {
			continue // Skip malformed strings
		}

		permType, err := strconv.Atoi(parts[0])
		if err != nil {
			continue // Skip if type is not a number
		}

		roleName := parts[1]
		roleID, ok := roleNameToID[roleName]
		if !ok {
			continue // Skip if role name is invalid
		}

		permission := parts[2]

		if _, err := stmt.Exec(permType, roleID, permission); err != nil {
			return fmt.Errorf("failed to insert permission '%s': %w", p, err)
		}
	}

	// 5. Replace the role entity grants
	if entityGrants != nil {
		roleIDs := make(map[int]bool, len(roleNameToID))
		for _, id := range roleNameToID {
			roleIDs[id] = true
		}
		if err := ReplaceRoleEntityGrants(tx, entityGrants, roleIDs); err != nil {
			return err
		}
	}

	// 6. Commit the transaction
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// privateSubforumGrantedPerms are the permissions automatically granted to users
// listed in private_subforum_users (standard member access, no moderation).
var privateSubforumGrantedPerms = map[string]bool{
	"subforum_read":                 true,
	"subforum_post":                 true,
	"subforum_create_general_topic": true,
	"subforum_create_episode_topic": true,
	"subforum_create_lore_topic":    true,
	"subforum_edit_own_post":        true,
	"subforum_edit_own_topic":       true,
	"subforum_delete_own_post":      true,
	"subforum_delete_topic":         true,
}

func HasPermission(userID int, permission string, db *sql.DB) (bool, error) {
	// For subforum permissions on private subforums, access is controlled exclusively
	// via private_subforum_users. Users listed there get standard member permissions;
	// users not listed are denied regardless of role.
	if parts := strings.SplitN(permission, ":", 2); len(parts) == 2 && strings.HasPrefix(parts[0], "subforum_") {
		subforumID, err := strconv.Atoi(parts[1])
		if err == nil {
			var isPrivate sql.NullBool
			if scanErr := db.QueryRow("SELECT is_private FROM subforums WHERE id = ?", subforumID).Scan(&isPrivate); scanErr == nil && isPrivate.Valid && isPrivate.Bool {
				if userID == 0 {
					return false, nil
				}
				var inList int
				if err := db.QueryRow("SELECT COUNT(*) FROM private_subforum_users WHERE subforum_id = ? AND user_id = ?", subforumID, userID).Scan(&inList); err != nil {
					LogDBError(db, "querying private_subforum_users", err)
				}
				if inList == 0 {
					return false, nil
				}
				// User has private access — grant standard permissions directly,
				// fall through to role check for admin-level permissions (delete/edit others').
				if privateSubforumGrantedPerms[parts[0]] {
					return true, nil
				}
			}
		}
	}

	if userID > 0 {
		var count int
		err := db.QueryRow(`
			SELECT COUNT(*)
			FROM role_permission rp
			JOIN user_role ur ON rp.role_id = ur.role_id
			WHERE ur.user_id = ? AND rp.permission = ?
		`, userID, permission).Scan(&count)
		if err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}

	// Fall back to guest role
	var count int
	err := db.QueryRow(`
		SELECT COUNT(*)
		FROM role_permission rp
		JOIN roles r ON rp.role_id = r.id
		WHERE r.name = 'guest' AND rp.permission = ?
	`, permission).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func GetVisibleSubforums(userID int, permission string, db *sql.DB) ([]int, error) {
	var roleIDs []int
	if userID > 0 {
		rows, err := db.Query("SELECT role_id FROM user_role WHERE user_id = ?", userID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var rID int
			if err := rows.Scan(&rID); err == nil {
				roleIDs = append(roleIDs, rID)
			}
		}
	}

	if len(roleIDs) == 0 {
		var guestID int
		err := db.QueryRow("SELECT id FROM roles WHERE name = 'guest'").Scan(&guestID)
		if err == nil {
			roleIDs = append(roleIDs, guestID)
		}
	}

	if len(roleIDs) == 0 {
		return []int{}, nil
	}

	placeholders := strings.Repeat("?,", len(roleIDs)-1) + "?"
	query := fmt.Sprintf("SELECT permission FROM role_permission WHERE type = 1 AND role_id IN (%s) AND permission LIKE ?", placeholders)

	args := []interface{}{}
	for _, id := range roleIDs {
		args = append(args, id)
	}
	args = append(args, permission+":%")

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seenSubforums := make(map[int]bool)
	var subforumIDs []int
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err == nil {
			parts := strings.Split(p, ":")
			if len(parts) == 2 {
				if id, err := strconv.Atoi(parts[1]); err == nil {
					if !seenSubforums[id] {
						subforumIDs = append(subforumIDs, id)
						seenSubforums[id] = true
					}
				}
			}
		}
	}

	// Add private subforums the user is explicitly listed in (they have no role permissions)
	if userID > 0 {
		listedRows, err := db.Query(
			"SELECT subforum_id FROM private_subforum_users WHERE user_id = ?", userID,
		)
		if err == nil {
			defer listedRows.Close()
			for listedRows.Next() {
				var id int
				if listedRows.Scan(&id) == nil && !seenSubforums[id] {
					subforumIDs = append(subforumIDs, id)
					seenSubforums[id] = true
				}
			}
		}
	}

	if len(subforumIDs) == 0 {
		return subforumIDs, nil
	}

	// Filter out private subforums the user is not explicitly listed in
	ph := strings.Repeat("?,", len(subforumIDs)-1) + "?"
	args2 := make([]interface{}, len(subforumIDs))
	for i, id := range subforumIDs {
		args2[i] = id
	}

	var privateRows *sql.Rows
	if userID > 0 {
		privateRows, err = db.Query(
			"SELECT id FROM subforums WHERE id IN ("+ph+") AND is_private = 1 AND id NOT IN (SELECT subforum_id FROM private_subforum_users WHERE user_id = ?)",
			append(args2, userID)...,
		)
	} else {
		privateRows, err = db.Query(
			"SELECT id FROM subforums WHERE id IN ("+ph+") AND is_private = 1",
			args2...,
		)
	}
	if err != nil {
		return nil, err
	}
	defer privateRows.Close()

	blocked := make(map[int]bool)
	for privateRows.Next() {
		var id int
		if privateRows.Scan(&id) == nil {
			blocked[id] = true
		}
	}

	if len(blocked) == 0 {
		return subforumIDs, nil
	}

	filtered := subforumIDs[:0]
	for _, id := range subforumIDs {
		if !blocked[id] {
			filtered = append(filtered, id)
		}
	}
	return filtered, nil
}

// ApplyPrivateSubforumPermissions grants standard member permissions on private subforums
// to users explicitly listed in private_subforum_users. Safe to call on non-private subforums.
func ApplyPrivateSubforumPermissions(permissions *Entities.SubforumPermissions, userID int, subforumID int, db *sql.DB) {
	if userID == 0 {
		return
	}
	var isPrivate sql.NullBool
	if err := db.QueryRow("SELECT is_private FROM subforums WHERE id = ?", subforumID).Scan(&isPrivate); err != nil || !isPrivate.Valid || !isPrivate.Bool {
		return
	}
	var inList int
	if err := db.QueryRow("SELECT COUNT(*) FROM private_subforum_users WHERE subforum_id = ? AND user_id = ?", subforumID, userID).Scan(&inList); err != nil {
		LogDBError(db, "querying private_subforum_users", err)
	}
	if inList == 0 {
		return
	}
	permissions.SubforumCreateGeneralTopic = true
	permissions.SubforumCreateEpisodeTopic = true
	permissions.SubforumCreateLoreTopic = true
	permissions.SubforumPost = true
	permissions.SubforumDeleteOwnTopic = true
	permissions.SubforumEditOwnPost = true
	permissions.SubforumEditOwnTopic = true
	permissions.SubforumDeleteOwnPost = true
}

func GetSubforumPermissions(userID int, subforumID int, db *sql.DB) (*Entities.SubforumPermissions, error) {
	var roleIDs []int
	if userID > 0 {
		rows, err := db.Query("SELECT role_id FROM user_role WHERE user_id = ?", userID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var rID int
				if err := rows.Scan(&rID); err == nil {
					roleIDs = append(roleIDs, rID)
				}
			}
		}
	}

	if len(roleIDs) == 0 {
		var guestID int
		err := db.QueryRow("SELECT id FROM roles WHERE name = 'guest'").Scan(&guestID)
		if err == nil {
			roleIDs = append(roleIDs, guestID)
		}
	}

	permissions := &Entities.SubforumPermissions{}
	ApplyPrivateSubforumPermissions(permissions, userID, subforumID, db)

	if len(roleIDs) == 0 {
		return permissions, nil
	}

	permMap := map[string]*bool{
		fmt.Sprintf("subforum_create_general_topic:%d", subforumID):          &permissions.SubforumCreateGeneralTopic,
		fmt.Sprintf("subforum_create_episode_topic:%d", subforumID):          &permissions.SubforumCreateEpisodeTopic,
		fmt.Sprintf("subforum_create_character_topic:%d", subforumID):        &permissions.SubforumCreateCharacterTopic,
		fmt.Sprintf("subforum_create_wanted_character_topic:%d", subforumID): &permissions.SubforumCreateWantedCharacterTopic,
		fmt.Sprintf("subforum_create_lore_topic:%d", subforumID):             &permissions.SubforumCreateLoreTopic,
		fmt.Sprintf("subforum_post:%d", subforumID):                          &permissions.SubforumPost,
		fmt.Sprintf("subforum_delete_topic:%d", subforumID):                  &permissions.SubforumDeleteOwnTopic,
		fmt.Sprintf("subforum_delete_others_topic:%d", subforumID):           &permissions.SubforumDeleteOthersTopic,
		fmt.Sprintf("subforum_edit_others_post:%d", subforumID):              &permissions.SubforumEditOthersPost,
		fmt.Sprintf("subforum_edit_own_post:%d", subforumID):                 &permissions.SubforumEditOwnPost,
		fmt.Sprintf("subforum_edit_own_topic:%d", subforumID):                &permissions.SubforumEditOwnTopic,
		fmt.Sprintf("subforum_edit_others_topic:%d", subforumID):             &permissions.SubforumEditOthersTopic,
		fmt.Sprintf("subforum_delete_own_post:%d", subforumID):               &permissions.SubforumDeleteOwnPost,
		fmt.Sprintf("subforum_delete_others_post:%d", subforumID):            &permissions.SubforumDeleteOthersPost,
	}

	var permStrings []string
	var args []interface{}
	for p := range permMap {
		permStrings = append(permStrings, p)
	}

	placeholders := func(n int) string {
		if n <= 0 {
			return ""
		}
		return strings.Repeat("?,", n-1) + "?"
	}

	query := fmt.Sprintf("SELECT permission FROM role_permission WHERE type = 1 AND role_id IN (%s) AND permission IN (%s)",
		placeholders(len(roleIDs)),
		placeholders(len(permStrings)))

	for _, rID := range roleIDs {
		args = append(args, rID)
	}
	for _, p := range permStrings {
		args = append(args, p)
	}

	rows, err := db.Query(query, args...)
	if err != nil {
		return permissions, err
	}
	defer rows.Close()

	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err == nil {
			if val, ok := permMap[p]; ok {
				*val = true
			}
		}
	}

	return permissions, nil
}
