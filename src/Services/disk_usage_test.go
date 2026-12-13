package Services

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiskUsage_OtherAndSlices(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		usage     DiskUsage
		wantOther uint64
		want      []DiskSlice
	}{
		{
			name: "owners, other and free",
			usage: DiskUsage{Total: 1000, Free: 400,
				Sites:  []SiteDiskUsage{{Database: 100, Files: 50}, {Database: 20, Files: 30}},
				Shared: map[string]uint64{DiskLogs: 10, DiskSearch: 40}},
			wantOther: 350,
			want: []DiskSlice{{DiskDatabase, 120}, {DiskFiles, 80}, {DiskLogs, 10}, {DiskSearch, 40},
				{DiskOther, 350}, {DiskFree, 400}},
		},
		{
			name: "owners larger than used space leave no other",
			usage: DiskUsage{Total: 1000, Free: 900,
				Sites: []SiteDiskUsage{{Database: 300}}, Shared: map[string]uint64{}},
			wantOther: 0,
			want:      []DiskSlice{{DiskDatabase, 300}, {DiskFree, 900}},
		},
		{
			name:      "free above total",
			usage:     DiskUsage{Total: 100, Free: 200, Shared: map[string]uint64{}},
			wantOther: 0,
			want:      []DiskSlice{{DiskFree, 200}},
		},
		{
			name:      "nothing owned",
			usage:     DiskUsage{Total: 100, Free: 30, Shared: map[string]uint64{}},
			wantOther: 70,
			want:      []DiskSlice{{DiskOther, 70}, {DiskFree, 30}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.usage.Other(); got != tc.wantOther {
				t.Errorf("Other() = %d, want %d", got, tc.wantOther)
			}
			if got := tc.usage.Slices(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Slices() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDiskUsage_SlicesWithKeepsCallerOwners(t *testing.T) {
	t.Parallel()
	usage := DiskUsage{Total: 100, Free: 50, Sites: []SiteDiskUsage{{Name: "f2", Database: 20}},
		Shared: map[string]uint64{DiskBackups: 10}}
	owners := make([]DiskSlice, 1, 10)
	owners[0] = DiskSlice{"forum", 20}
	got := usage.SlicesWith(owners)
	want := []DiskSlice{{"forum", 20}, {DiskBackups, 10}, {DiskOther, 20}, {DiskFree, 50}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if len(owners) != 1 || owners[:2][1] != (DiskSlice{}) {
		t.Errorf("caller's slice was modified: %v", owners[:2])
	}
}

func TestOutermostDirs_DropsNestedEmptyAndDuplicates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"nested", []string{"/a/b", "/a"}, []string{"/a"}},
		{"sibling with shared prefix", []string{"/a", "/ab"}, []string{"/a", "/ab"}},
		{"duplicates and empty", []string{"/a", "", "/a"}, []string{"/a"}},
		{"none", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := outermostDirs(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDirsBytes_CountsFilesOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "one.bin"), 100_000)
	writeFile(t, filepath.Join(root, "a", "sub", "two.bin"), 50_000)
	writeFile(t, filepath.Join(root, "b", "three.bin"), 30_000)
	dev, ok := deviceOf(root)
	if !ok {
		t.Fatal("no device for temp dir")
	}
	a, sub, b := filepath.Join(root, "a"), filepath.Join(root, "a", "sub"), filepath.Join(root, "b")

	onlyA := DirsBytes(dev, a)
	if onlyA < 150_000 {
		t.Errorf("a = %d, want at least the 150000 bytes written", onlyA)
	}
	if got := DirsBytes(dev, a, sub); got != onlyA {
		t.Errorf("a + a/sub = %d, want %d (nested dir counted once)", got, onlyA)
	}
	if got := DirsBytes(dev, a, b); got <= onlyA {
		t.Errorf("a + b = %d, want more than a alone (%d)", got, onlyA)
	}
	if got := DirsBytes(dev, filepath.Join(root, "missing")); got != 0 {
		t.Errorf("missing dir = %d, want 0", got)
	}
	if got := DirsBytes(dev+1, a); got != 0 {
		t.Errorf("dir on another device = %d, want 0", got)
	}
}

func TestMeasureDiskUsage_SharedDirsAndFilesystem(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "logs", "app.log"), 20_000)
	usage, err := MeasureDiskUsage(root, nil, map[string][]string{DiskLogs: {filepath.Join(root, "logs")}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if usage.Total == 0 || usage.Free > usage.Total {
		t.Errorf("total %d, free %d: want total > 0 and free <= total", usage.Total, usage.Free)
	}
	if usage.Shared[DiskLogs] < 20_000 {
		t.Errorf("logs = %d, want at least 20000", usage.Shared[DiskLogs])
	}
	if usage.MeasuredAt.IsZero() {
		t.Error("MeasuredAt not set")
	}
	if _, err := MeasureDiskUsage(filepath.Join(root, "missing"), nil, nil); err == nil {
		t.Error("missing root: expected an error")
	}
}
