package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/assets/domain"
)

// fakeFS is an in-memory repository filesystem.
type fakeFS struct {
	files        map[string][]byte
	dirs         map[string]bool
	symlinks     map[string]string
	modes        map[string]uint32
	tempSeq      int
	renameErr    error
	createdTemps []string
}

func newFakeFS() *fakeFS {
	return &fakeFS{
		files:    map[string][]byte{},
		dirs:     map[string]bool{},
		symlinks: map[string]string{},
		modes:    map[string]uint32{},
	}
}

func (f *fakeFS) ReadFile(path string) ([]byte, error) {
	data, ok := f.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

func (f *fakeFS) WriteFile(path string, data []byte, _ uint32) error {
	f.files[path] = append([]byte(nil), data...)
	return nil
}

func (f *fakeFS) MkdirAll(path string) error {
	f.dirs[path] = true
	return nil
}

func (f *fakeFS) Rename(oldPath, newPath string) error {
	if f.renameErr != nil {
		return f.renameErr
	}
	data, ok := f.files[oldPath]
	if !ok {
		return os.ErrNotExist
	}
	f.files[newPath] = data
	if m, ok := f.modes[oldPath]; ok {
		f.modes[newPath] = m
		delete(f.modes, oldPath)
	}
	delete(f.files, oldPath)
	return nil
}

func (f *fakeFS) Remove(path string) error {
	delete(f.files, path)
	delete(f.modes, path)
	return nil
}

func (f *fakeFS) Stat(path string) (FileInfo, bool, error) {
	if _, ok := f.symlinks[path]; ok {
		return FileInfo{IsSymlink: true}, true, nil
	}
	if f.dirs[path] {
		return FileInfo{IsDir: true}, true, nil
	}
	if _, ok := f.files[path]; ok {
		return FileInfo{}, true, nil
	}
	return FileInfo{}, false, nil
}

func (f *fakeFS) Open(path string) (io.ReadCloser, error) {
	data, ok := f.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (f *fakeFS) HashFile(path string) (string, int64, error) {
	data, ok := f.files[path]
	if !ok {
		return "", 0, os.ErrNotExist
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data)), nil
}

type fakeTempFile struct {
	fs     *fakeFS
	name   string
	buf    bytes.Buffer
	synced bool
	mode   uint32
	closed bool
}

func (t *fakeTempFile) Write(p []byte) (int, error) {
	return t.buf.Write(p)
}

func (t *fakeTempFile) Sync() error {
	t.synced = true
	return nil
}

func (t *fakeTempFile) Chmod(perm uint32) error {
	t.mode = perm
	return nil
}

func (t *fakeTempFile) Close() error {
	if t.closed {
		return nil
	}
	t.closed = true
	t.fs.files[t.name] = append([]byte(nil), t.buf.Bytes()...)
	t.fs.modes[t.name] = t.mode
	return nil
}

func (t *fakeTempFile) Name() string { return t.name }

func (f *fakeFS) CreateTemp(dir, pattern string) (TempFile, error) {
	f.tempSeq++
	name := filepath.Join(dir, strings.ReplaceAll(pattern, "*", fmt.Sprintf("%d", f.tempSeq)))
	f.files[name] = nil
	f.createdTemps = append(f.createdTemps, name)
	return &fakeTempFile{fs: f, name: name}, nil
}

func (f *fakeFS) EvalSymlinks(path string) (string, error) {
	if target, ok := f.symlinks[path]; ok {
		return target, nil
	}
	if f.dirs[path] {
		return path, nil
	}
	if _, ok := f.files[path]; ok {
		return path, nil
	}
	return "", os.ErrNotExist
}

// fakeStore is an in-memory object store.
type fakeStore struct {
	objects map[string][]byte
	puts    int
}

func newFakeStore() *fakeStore {
	return &fakeStore{objects: map[string][]byte{}}
}

func (s *fakeStore) Put(_ context.Context, sha256 string, r io.Reader, _ int64, _, _ string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.objects[sha256] = data
	s.puts++
	return nil
}

func (s *fakeStore) Get(_ context.Context, sha256 string) (io.ReadCloser, error) {
	data, ok := s.objects[sha256]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *fakeStore) Exists(_ context.Context, sha256 string) (bool, error) {
	_, ok := s.objects[sha256]
	return ok, nil
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func newService(fs *fakeFS, store *fakeStore) *Service {
	return &Service{FS: fs, R2: store, Out: io.Discard}
}

func TestAddUploadsAndWritesManifest(t *testing.T) {
	ctx := context.Background()
	fs := newFakeFS()
	payload := []byte("pdf-bytes")
	fs.files[filepath.Join("/repo", "docs", "a.pdf")] = payload
	store := newFakeStore()

	obj, err := newService(fs, store).Add(ctx, "/repo", "docs/a.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if obj.Object.Size != int64(len(payload)) {
		t.Fatalf("size=%d", obj.Object.Size)
	}
	if _, ok := store.objects[obj.Object.SHA256]; !ok {
		t.Fatal("object not uploaded")
	}
	m, err := newService(fs, store).LoadManifest("/repo")
	if err != nil {
		t.Fatal(err)
	}
	found, ok := m.Find("docs/a.pdf")
	if !ok || found.SHA256 != obj.Object.SHA256 {
		t.Fatalf("manifest: %+v", m)
	}
	gitignore := string(fs.files[filepath.Join("/repo", ".gitignore")])
	if !strings.Contains(gitignore, "docs/a.pdf") {
		t.Fatalf("gitignore: %s", gitignore)
	}
}

func TestAddSkipsUploadWhenHashExists(t *testing.T) {
	ctx := context.Background()
	fs := newFakeFS()
	fs.files[filepath.Join("/repo", "a.bin")] = []byte("same")
	store := newFakeStore()
	svc := newService(fs, store)

	first, err := svc.Add(ctx, "/repo", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	store.puts = 0
	second, err := svc.Add(ctx, "/repo", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	if first.Object.SHA256 != second.Object.SHA256 {
		t.Fatalf("%s vs %s", first.Object.SHA256, second.Object.SHA256)
	}
	if store.puts != 0 {
		t.Fatalf("unexpected put count %d", store.puts)
	}
}

func TestAddWarnsForSmallFiles(t *testing.T) {
	fs := newFakeFS()
	fs.files[filepath.Join("/repo", "icon.png")] = []byte("png")
	res, err := newService(fs, newFakeStore()).Add(context.Background(), "/repo", "icon.png")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Small {
		t.Error("small file not flagged")
	}
}

func TestPullRestoresMissingFile(t *testing.T) {
	ctx := context.Background()
	fs := newFakeFS()
	store := newFakeStore()
	payload := []byte("png")
	store.objects[hashOf(payload)] = payload
	if err := (newService(fs, store)).SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
		Path: "n.png", SHA256: hashOf(payload), Size: int64(len(payload)),
	}}}); err != nil {
		t.Fatal(err)
	}

	res, err := newService(fs, store).Pull(ctx, "/ws", []string{"repo"}, PullOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Repositories) != 1 || res.Repositories[0] != "repo" {
		t.Fatalf("repositories = %v", res.Repositories)
	}
	got := fs.files[filepath.Join("/ws", "repo", "n.png")]
	if string(got) != "png" {
		t.Fatalf("got %q", got)
	}
}

func TestPullMismatchWithoutForceErrors(t *testing.T) {
	fs := newFakeFS()
	store := newFakeStore()
	payload := []byte("png")
	store.objects[hashOf(payload)] = payload
	fs.files[filepath.Join("/ws", "repo", "n.png")] = []byte("changed")
	if err := (newService(fs, store)).SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
		Path: "n.png", SHA256: hashOf(payload), Size: int64(len(payload)),
	}}}); err != nil {
		t.Fatal(err)
	}

	err := (newService(fs, store)).pullRepo(context.Background(), "/ws/repo", PullOptions{})
	if !errors.Is(err, domain.ErrHashMismatch) {
		t.Fatalf("err=%v", err)
	}
}

func TestStatusReportsMissing(t *testing.T) {
	fs := newFakeFS()
	if err := (newService(fs, newFakeStore())).SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
		Path: "gone.pdf", SHA256: "abc", Size: 1,
	}}}); err != nil {
		t.Fatal(err)
	}
	res, err := newService(fs, newFakeStore()).Status(context.Background(), "/ws", []string{"repo"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Problems != 1 {
		t.Fatalf("problems=%d", res.Problems)
	}
	if len(res.Repositories) != 1 || len(res.Repositories[0].Files) != 1 {
		t.Fatalf("%+v", res)
	}
	if res.Repositories[0].Files[0].State != domain.FileMissing {
		t.Fatalf("%+v", res.Repositories[0].Files[0])
	}
}

func TestManifestMissingReturnsEmpty(t *testing.T) {
	m, err := newService(newFakeFS(), newFakeStore()).LoadManifest("/repo")
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if m.Version != 1 || len(m.Objects) != 0 {
		t.Fatalf("manifest: %+v", m)
	}
}

func TestEnsureGitignoreAddsPathOnce(t *testing.T) {
	fs := newFakeFS()
	svc := newService(fs, newFakeStore())
	if err := svc.ensureGitignore("/repo", "docs/a.pdf"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ensureGitignore("/repo", "docs/a.pdf"); err != nil {
		t.Fatal(err)
	}
	content := string(fs.files[filepath.Join("/repo", ".gitignore")])
	if strings.Count(content, "docs/a.pdf") != 1 {
		t.Fatalf("duplicated path: %s", content)
	}
}

func TestPushUploadsOnlyMissingObjects(t *testing.T) {
	ctx := context.Background()
	fs := newFakeFS()
	store := newFakeStore()
	payload := []byte("payload")
	fs.files[filepath.Join("/ws", "repo", "a.bin")] = payload
	if err := (newService(fs, store)).SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
		Path: "a.bin", SHA256: hashOf(payload), Size: int64(len(payload)),
	}}}); err != nil {
		t.Fatal(err)
	}

	res, err := newService(fs, store).Push(ctx, "/ws", []string{"repo"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Repositories) != 1 {
		t.Fatalf("repositories = %v", res.Repositories)
	}
	if _, ok := store.objects[hashOf(payload)]; !ok {
		t.Fatal("object not uploaded")
	}

	store.puts = 0
	if _, err := newService(fs, store).Push(ctx, "/ws", []string{"repo"}); err != nil {
		t.Fatal(err)
	}
	if store.puts != 0 {
		t.Fatalf("existing object uploaded again: %d puts", store.puts)
	}
}

type failingReader struct {
	prefix []byte
	read   bool
	err    error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.read && len(r.prefix) > 0 {
		r.read = true
		n := copy(p, r.prefix)
		return n, nil
	}
	return 0, r.err
}

func (r *failingReader) Close() error { return nil }

type errGetStore struct {
	fakeStore
	getRC io.ReadCloser
}

func (s *errGetStore) Get(_ context.Context, _ string) (io.ReadCloser, error) {
	return s.getRC, nil
}

func TestResolveAssetPathRejectsTraversalAndGit(t *testing.T) {
	badPaths := []string{
		"",
		".",
		"..",
		"../escape",
		"docs/../../escape",
		"/etc/passwd",
		"//etc/passwd",
		`C:foo`,
		`C:\Windows\System32\cmd.exe`,
		`docs\a.pdf`,
		"docs/./a.pdf",
		"docs/",
		"docs//a.pdf",
		".git",
		".git/hooks/pre-commit",
		".GIT/config",
		"sub/.Git/hooks/post-checkout",
		"bad\x00name",
	}

	ctx := context.Background()
	for _, p := range badPaths {
		t.Run(fmt.Sprintf("%q", p), func(t *testing.T) {
			fs := newFakeFS()
			store := newFakeStore()
			validSum := hashOf([]byte("x"))
			store.objects[validSum] = []byte("x")
			svc := newService(fs, store)

			if _, err := svc.Add(ctx, "/ws/repo", p); err == nil {
				t.Errorf("Add accepted invalid path %q", p)
			}
			if err := svc.pullOne(ctx, "/ws/repo", domain.Object{Path: p, SHA256: validSum, Size: 1}, true); err == nil {
				t.Errorf("pullOne accepted invalid path %q", p)
			}
			if err := svc.SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
				Path: p, SHA256: validSum, Size: 1,
			}}}); err != nil {
				t.Fatal(err)
			}
			if err := svc.pushRepo(ctx, "/ws/repo"); err == nil {
				t.Errorf("pushRepo accepted invalid path %q", p)
			}
			if store.puts != 0 {
				t.Errorf("pushRepo uploaded for invalid path %q", p)
			}
			statuses, err := svc.statusRepo("/ws/repo")
			if err != nil {
				t.Fatal(err)
			}
			if len(statuses) != 1 || statuses[0].State != domain.FileMismatch {
				t.Errorf("statusRepo(%q) = %+v, want mismatch", p, statuses)
			}
		})
	}
}

func TestAssetSymlinkRejected(t *testing.T) {
	ctx := context.Background()
	payload := []byte("secret")
	sum := hashOf(payload)

	cases := []struct {
		name    string
		symlink string
		target  string
		rel     string
	}{
		{name: "target symlink outside", symlink: "/ws/repo/docs/a.pdf", target: "/etc/passwd", rel: "docs/a.pdf"},
		{name: "parent symlink outside", symlink: "/ws/repo/docs", target: "/etc", rel: "docs/passwd"},
		{name: "target symlink inside", symlink: "/ws/repo/docs/a.pdf", target: "/ws/repo/other.pdf", rel: "docs/a.pdf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := newFakeFS()
			fs.dirs["/ws/repo"] = true
			fs.symlinks[tc.symlink] = tc.target
			store := newFakeStore()
			store.objects[sum] = payload
			svc := newService(fs, store)

			if _, err := svc.Add(ctx, "/ws/repo", tc.rel); err == nil {
				t.Fatalf("Add accepted symlink %s", tc.symlink)
			}
			if err := svc.pullOne(ctx, "/ws/repo", domain.Object{Path: tc.rel, SHA256: sum, Size: int64(len(payload))}, true); err == nil {
				t.Fatalf("pullOne accepted symlink %s", tc.symlink)
			}
			if err := svc.SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
				Path: tc.rel, SHA256: sum, Size: int64(len(payload)),
			}}}); err != nil {
				t.Fatal(err)
			}
			if err := svc.pushRepo(ctx, "/ws/repo"); err == nil {
				t.Fatalf("pushRepo accepted symlink %s", tc.symlink)
			}
			if store.puts != 0 {
				t.Fatalf("pushRepo uploaded through symlink %s", tc.symlink)
			}
		})
	}
}

func TestPullCleansUpTempOnFailures(t *testing.T) {
	ctx := context.Background()
	wantPayload := []byte("good-bytes")
	wantSum := hashOf(wantPayload)

	t.Run("hash mismatch", func(t *testing.T) {
		fs := newFakeFS()
		store := newFakeStore()
		store.objects[wantSum] = []byte("corrupted")
		err := newService(fs, store).pullOne(ctx, "/ws/repo", domain.Object{
			Path: "docs/a.pdf", SHA256: wantSum, Size: int64(len(wantPayload)),
		}, true)
		if err == nil || !strings.Contains(err.Error(), "hash") {
			t.Fatalf("err=%v, want hash mismatch", err)
		}
		if len(fs.createdTemps) != 1 {
			t.Fatalf("createdTemps=%v, want 1", fs.createdTemps)
		}
		if _, ok := fs.files[fs.createdTemps[0]]; ok {
			t.Fatalf("temp file %s was not removed", fs.createdTemps[0])
		}
		if _, ok := fs.files["/ws/repo/docs/a.pdf"]; ok {
			t.Fatal("destination should not exist after hash mismatch")
		}
	})

	t.Run("stream read error", func(t *testing.T) {
		fs := newFakeFS()
		store := &errGetStore{getRC: &failingReader{prefix: []byte("part"), err: errors.New("boom")}}
		err := (&Service{FS: fs, R2: store, Out: io.Discard}).pullOne(ctx, "/ws/repo", domain.Object{
			Path: "docs/a.pdf", SHA256: wantSum, Size: int64(len(wantPayload)),
		}, true)
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("err=%v, want boom", err)
		}
		if len(fs.createdTemps) != 1 {
			t.Fatalf("createdTemps=%v, want 1", fs.createdTemps)
		}
		if _, ok := fs.files[fs.createdTemps[0]]; ok {
			t.Fatalf("temp file %s was not removed", fs.createdTemps[0])
		}
	})

	t.Run("rename error", func(t *testing.T) {
		fs := newFakeFS()
		fs.renameErr = errors.New("rename failed")
		store := newFakeStore()
		store.objects[wantSum] = wantPayload
		err := newService(fs, store).pullOne(ctx, "/ws/repo", domain.Object{
			Path: "docs/a.pdf", SHA256: wantSum, Size: int64(len(wantPayload)),
		}, true)
		if err == nil || !strings.Contains(err.Error(), "rename failed") {
			t.Fatalf("err=%v, want rename failed", err)
		}
		if len(fs.createdTemps) != 1 {
			t.Fatalf("createdTemps=%v, want 1", fs.createdTemps)
		}
		if _, ok := fs.files[fs.createdTemps[0]]; ok {
			t.Fatalf("temp file %s was not removed", fs.createdTemps[0])
		}
	})

	t.Run("invalid sha256 rejected before store", func(t *testing.T) {
		fs := newFakeFS()
		store := newFakeStore()
		for _, badHash := range []string{"", "not-a-hash", "../other"} {
			err := newService(fs, store).pullOne(ctx, "/ws/repo", domain.Object{
				Path: "docs/a.pdf", SHA256: badHash, Size: 1,
			}, true)
			if err == nil {
				t.Fatalf("expected error for sha256 %q", badHash)
			}
		}
		if len(fs.createdTemps) != 0 {
			t.Fatalf("temp file created for invalid sha256: %v", fs.createdTemps)
		}
	})
}

func TestPushRejectsHashMismatchAndInvalidSHA256(t *testing.T) {
	ctx := context.Background()

	t.Run("hash mismatch", func(t *testing.T) {
		fs := newFakeFS()
		store := newFakeStore()
		expectedSum := hashOf([]byte("expected"))
		fs.files[filepath.Join("/ws", "repo", "a.bin")] = []byte("tampered")
		svc := newService(fs, store)
		if err := svc.SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
			Path: "a.bin", SHA256: expectedSum, Size: int64(len("expected")),
		}}}); err != nil {
			t.Fatal(err)
		}
		err := svc.pushRepo(ctx, "/ws/repo")
		if !errors.Is(err, domain.ErrHashMismatch) {
			t.Fatalf("err=%v, want ErrHashMismatch", err)
		}
		if store.puts != 0 {
			t.Fatalf("R2.Put called %d times on mismatch", store.puts)
		}
	})

	t.Run("empty or invalid sha256", func(t *testing.T) {
		fs := newFakeFS()
		store := newFakeStore()
		fs.files[filepath.Join("/ws", "repo", "a.bin")] = []byte("data")
		svc := newService(fs, store)
		for _, badHash := range []string{"", "abc", "../other"} {
			if err := svc.SaveManifest("/ws/repo", domain.Manifest{Version: 1, Objects: []domain.Object{{
				Path: "a.bin", SHA256: badHash, Size: 4,
			}}}); err != nil {
				t.Fatal(err)
			}
			if err := svc.pushRepo(ctx, "/ws/repo"); err == nil {
				t.Fatalf("pushRepo accepted invalid sha256 %q", badHash)
			}
		}
		if store.puts != 0 {
			t.Fatalf("R2.Put called %d times on invalid sha256", store.puts)
		}
	})
}

func TestPullSetsMode0644WithUniqueTemp(t *testing.T) {
	fs := newFakeFS()
	store := newFakeStore()
	payload := []byte("pdf-data")
	sum := hashOf(payload)
	store.objects[sum] = payload

	if err := newService(fs, store).pullOne(context.Background(), "/ws/repo", domain.Object{
		Path: "docs/a.pdf", SHA256: sum, Size: int64(len(payload)),
	}, false); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join("/ws", "repo", "docs", "a.pdf")
	if string(fs.files[dest]) != string(payload) {
		t.Fatalf("got %q", fs.files[dest])
	}
	if fs.modes[dest] != 0o644 {
		t.Fatalf("mode = %o, want 644", fs.modes[dest])
	}
	if len(fs.createdTemps) != 1 || !strings.Contains(filepath.Base(fs.createdTemps[0]), ".orbit-asset-") {
		t.Fatalf("unexpected temp names: %v", fs.createdTemps)
	}
}
