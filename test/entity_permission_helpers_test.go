package test

import "testing"

// grantEntity adds an entity permission row. entityID is 0 unless scope is "one".
func (f *fixture) grantEntity(t *testing.T, subjectType string, subjectID int, entityType, action, scope string, entityID int) {
	t.Helper()
	f.exec(t, `INSERT INTO entity_permissions (subject_type, subject_id, entity_type, action, scope, entity_id)
		VALUES (?, ?, ?, ?, ?, ?)`, subjectType, subjectID, entityType, action, scope, entityID)
}

// revokeRoleEntity removes a role's grants of actions with scope on entityType.
func (f *fixture) revokeRoleEntity(t *testing.T, roleID int, entityType, scope string, actions ...string) {
	t.Helper()
	for _, a := range actions {
		f.exec(t, `DELETE FROM entity_permissions WHERE subject_type = 'role' AND subject_id = ?
			AND entity_type = ? AND action = ? AND scope = ?`, roleID, entityType, a, scope)
	}
}
