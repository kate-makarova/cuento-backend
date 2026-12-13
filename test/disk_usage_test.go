package test

import (
	"cuento-backend/src/Services"
	"encoding/json"
	"net/http"
	"testing"
)

func TestDatabaseSize_CountsOwnTables(t *testing.T) {
	f := newFixture(t)
	dataDir, size, err := Services.DatabaseSize(f.db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dataDir == "" {
		t.Error("data directory is empty")
	}
	if size == 0 {
		t.Error("size = 0, want the schema's tables counted")
	}
}

func TestGetDiskUsage_Permissions(t *testing.T) {
	f := newFixture(t)
	Services.RefreshDiskUsage()
	tests := []struct {
		name   string
		userID int
		want   int
	}{
		{"unauthenticated", 0, http.StatusUnauthorized},
		{"guest role", f.guestUser, http.StatusForbidden},
		{"member role", f.member, http.StatusForbidden},
		{"admin", f.admin, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			expectStatus(t, f.do(t, http.MethodGet, "/admin/disk-usage", tc.userID, nil), tc.want)
		})
	}
}

func TestGetDiskUsage_ReturnsSlicesEndingWithFree(t *testing.T) {
	f := newFixture(t)
	Services.RefreshDiskUsage()
	w := f.do(t, http.MethodGet, "/admin/disk-usage", f.admin, nil)
	expectStatus(t, w, http.StatusOK)

	var body struct {
		MeasuredAt *string `json:"measured_at"`
		Total      uint64  `json:"total"`
		Slices     []Services.DiskSlice
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	if body.MeasuredAt == nil || *body.MeasuredAt == "" {
		t.Error("measured_at is empty, want a localized time")
	}
	if body.Total == 0 || len(body.Slices) == 0 {
		t.Fatalf("total %d, %d slices: want a measured disk", body.Total, len(body.Slices))
	}
	if last := body.Slices[len(body.Slices)-1]; last.Key != Services.DiskFree {
		t.Errorf("last slice = %q, want free", last.Key)
	}
	var sum uint64
	for _, s := range body.Slices {
		sum += s.Bytes
	}
	if sum < body.Total*9/10 || sum > body.Total*11/10 {
		t.Errorf("slices add up to %d, want about the total %d", sum, body.Total)
	}
}
