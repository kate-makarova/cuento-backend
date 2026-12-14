package test

import (
	"bufio"
	"cuento-backend/src/Services"
	"os"
	"strings"
	"testing"
)

// endpointPermissionPaths reads the endpoint (type 0) paths of permissions.csv.
func endpointPermissionPaths(t *testing.T) map[string]bool {
	t.Helper()
	file, err := os.Open("../src/Install/permissions.csv")
	if err != nil {
		t.Fatalf("opening permissions.csv: %v", err)
	}
	defer file.Close()
	paths := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		parts := strings.SplitN(strings.TrimSpace(scanner.Text()), ",", 3)
		if len(parts) == 3 && parts[1] == "0" {
			paths[parts[2]] = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("reading permissions.csv: %v", err)
	}
	return paths
}

// The page ticks these endpoints along: each must be a real endpoint permission, and each key a
// real subforum permission or entity action, or the dependency silently does nothing.
func TestPermissionDependencies_Valid(t *testing.T) {
	t.Parallel()
	endpoints := endpointPermissionPaths(t)
	deps := Services.GetPermissionDependencies()

	for permission, paths := range deps.Subforum {
		if _, ok := Services.SubforumPermissions[permission]; !ok {
			t.Errorf("subforum dependency on unknown permission %q", permission)
		}
		for _, path := range paths {
			if !endpoints[path] {
				t.Errorf("%s needs %s, which is not an endpoint permission in permissions.csv", permission, path)
			}
		}
	}
	for entityType, actions := range deps.Entity {
		def, ok := Services.EntityTypeByName(entityType)
		if !ok {
			t.Errorf("dependency on unknown entity type %q", entityType)
			continue
		}
		for action, paths := range actions {
			if !def.ValidScope(action, Services.ScopeAll) {
				t.Errorf("%s dependency on unknown action %q", entityType, action)
			}
			for _, path := range paths {
				if !endpoints[path] {
					t.Errorf("%s.%s needs %s, which is not an endpoint permission in permissions.csv", entityType, action, path)
				}
			}
		}
	}
}

func TestPermissionDependencies_ManageAccessOnEveryType(t *testing.T) {
	t.Parallel()
	deps := Services.GetPermissionDependencies()
	for _, def := range Services.EntityCatalogue {
		if got := deps.Entity[def.Type][Services.ActionManageAccess]; len(got) != 3 {
			t.Errorf("%s manage_access needs %v, want the 3 access panel endpoints", def.Type, got)
		}
	}
}
