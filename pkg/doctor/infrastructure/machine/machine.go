// Package machine implements the diagnostics host port with the os package.
package machine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/manovaspace/orbit-cli/pkg/doctor/application"
	"github.com/manovaspace/orbit-cli/pkg/doctor/domain"
	"github.com/manovaspace/orbit-cli/pkg/host"
)

// Host is the real local machine.
type Host struct{}

// New builds a Host.
func New() *Host { return &Host{} }

// Report evaluates the live host against Orbit constraints.
func (h *Host) Report() host.Report { return host.Live() }

// Resources reads free space on "/" and on the volume holding the workspace,
// plus MemAvailable on Linux. Unreadable or unsupported values stay zero so
// nothing is claimed.
func (h *Host) Resources() domain.Resources {
	var resources domain.Resources
	paths := []string{"/"}
	if cwd, err := os.Getwd(); err == nil && cwd != "/" {
		paths = append(paths, cwd)
	}
	resources.Disks = collectDisks(paths, statVolume)
	if runtime.GOOS == "linux" {
		resources.MemAvailableBytes = memAvailable("/proc/meminfo")
	}
	return resources
}

func collectDisks(paths []string, probe func(string) (free uint64, devID string, ok bool)) []domain.Volume {
	var disks []domain.Volume
	seen := map[string]bool{}
	for _, path := range paths {
		free, devID, ok := probe(path)
		if !ok {
			continue
		}
		// Deduplicate by filesystem/device ID so distinct disks with identical
		// free space are both reported while shared filesystems appear once.
		if devID != "" {
			if seen[devID] {
				continue
			}
			seen[devID] = true
		}
		disks = append(disks, domain.Volume{Path: path, FreeBytes: free})
	}
	return disks
}

func statVolume(path string) (uint64, string, bool) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, "", false
	}
	free := uint64(stat.Bavail) * uint64(stat.Bsize)
	if info, err := os.Stat(path); err == nil {
		if sys, ok := info.Sys().(*syscall.Stat_t); ok {
			return free, fmt.Sprintf("dev:%d", sys.Dev), true
		}
	}
	return free, fmt.Sprintf("fsid:%v", stat.Fsid), true
}

// LookPath resolves an external program on PATH.
func (h *Host) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Getwd returns the current working directory.
func (h *Host) Getwd() (string, error) { return os.Getwd() }

// ReadFile reads path.
func (h *Host) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

// Stat reports file metadata.
func (h *Host) Stat(path string) (application.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return application.FileInfo{}, err
	}
	return application.FileInfo{IsDir: info.IsDir()}, nil
}

// Lstat reports file metadata without following a final symlink.
func (h *Host) Lstat(path string) (application.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return application.FileInfo{}, err
	}
	return application.FileInfo{IsDir: info.IsDir()}, nil
}

// Getenv reads one environment variable.
func (h *Host) Getenv(name string) string { return os.Getenv(name) }

// memAvailable reads the MemAvailable line of /proc/meminfo in bytes.
func memAvailable(path string) uint64 {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "MemAvailable:" {
			continue
		}
		if fields[1] == "" {
			continue
		}
		kilobytes, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0
		}
		return kilobytes * 1024
	}
	return 0
}
