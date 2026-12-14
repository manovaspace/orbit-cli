package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type countingWorkspace struct {
	calls int
	repos []Repo
}

func (w *countingWorkspace) Repos(_, _ string) ([]Repo, error) {
	w.calls++
	return w.repos, nil
}

type countingFiles struct {
	root   string
	reads  map[string]int
	exists map[string]bool
}

func (f *countingFiles) ReadFile(path string) ([]byte, error) {
	if f.reads == nil {
		f.reads = map[string]int{}
	}
	f.reads[filepath.ToSlash(path)]++
	return nil, os.ErrNotExist
}

func (f *countingFiles) Exists(path string) bool {
	return f.exists[path]
}

func (f *countingFiles) WalkFiles(_ string, _ func(string) error) error { return nil }
func (f *countingFiles) WalkAll(_ string, _ func(string) error) error   { return nil }
func (f *countingFiles) InstalledExports(_, _, _ string) (string, bool) {
	return "", false
}

func TestAllReusesScanAndManifestLoads(t *testing.T) {
	root := t.TempDir()
	repoDir := filepath.Join(root, "orbit", "demo")
	ws := &countingWorkspace{
		repos: []Repo{{Name: "demo", Path: "orbit/demo", Dir: repoDir, DefaultBranch: "main"}},
	}
	files := &countingFiles{
		root:   root,
		exists: map[string]bool{repoDir: true},
	}

	svc := &Service{
		Root:      root,
		Workspace: ws,
		Files:     files,
	}

	_ = svc.All(context.Background(), false)

	if ws.calls != 1 {
		t.Errorf("Workspace.Repos calls = %d, want 1", ws.calls)
	}
	acceptedPath := filepath.ToSlash(filepath.Join(root, filepath.FromSlash(AcceptedPath)))
	if got := files.reads[acceptedPath]; got != 1 {
		t.Errorf("audit-accepted.yaml reads = %d, want 1", got)
	}
	exceptionsPath := filepath.ToSlash(filepath.Join(root, filepath.FromSlash(ExceptionsPath)))
	if got := files.reads[exceptionsPath]; got != 1 {
		t.Errorf("version-exceptions.yaml reads = %d, want 1", got)
	}
}
