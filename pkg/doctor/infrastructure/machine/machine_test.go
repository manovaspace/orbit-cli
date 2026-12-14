package machine

import (
	"path/filepath"
	"testing"
)

func TestCollectDisksDeduplicatesByDeviceNotFreeBytes(t *testing.T) {
	probe := func(path string) (uint64, string, bool) {
		switch path {
		case "/":
			return 1024, "dev:1", true
		case "/mnt/other":
			// Distinct device with identical free bytes must not be dropped.
			return 1024, "dev:2", true
		case "/home/work":
			// Same device as "/" must be deduplicated.
			return 1024, "dev:1", true
		default:
			return 0, "", false
		}
	}

	disks := collectDisks([]string{"/", "/mnt/other", "/home/work", "/missing"}, probe)
	if len(disks) != 2 {
		t.Fatalf("got %d disks, want 2: %+v", len(disks), disks)
	}
	if disks[0].Path != "/" || disks[1].Path != "/mnt/other" {
		t.Errorf("disks = %+v, want / and /mnt/other", disks)
	}
}

func TestMemAvailableMissingFileReturnsZero(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nonexistent-meminfo")
	if got := memAvailable(missing); got != 0 {
		t.Errorf("memAvailable(%q) = %d, want 0", missing, got)
	}
}
