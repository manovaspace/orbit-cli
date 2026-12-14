package osfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/assets/application"
	"github.com/manovaspace/orbit-cli/pkg/assets/domain"
)

func TestHashFileSHA256(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.bin")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, size, err := New().HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if size != 3 {
		t.Fatalf("size=%d", size)
	}
	want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if sum != want {
		t.Fatalf("sha256=%s want %s", sum, want)
	}
}

func TestStatMissing(t *testing.T) {
	_, exists, err := New().Stat(filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if exists {
		t.Fatal("missing path reported as existing")
	}
}

func TestWriteReadRename(t *testing.T) {
	dir := t.TempDir()
	fs := New()
	path := filepath.Join(dir, "a.txt")
	if err := fs.WriteFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(dir, "b.txt")
	if err := fs.Rename(path, renamed); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(renamed)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "one" {
		t.Fatalf("data = %q", data)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".orbit-tmp-") {
			t.Fatalf("leftover temp file: %s", entry.Name())
		}
	}
}

func TestStatDoesNotFollowSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling.txt")
	if err := os.Symlink(filepath.Join(dir, "missing"), dangling); err != nil {
		t.Fatal(err)
	}

	fs := New()
	for _, p := range []string{link, dangling} {
		info, exists, err := fs.Stat(p)
		if err != nil {
			t.Fatalf("Stat(%s): %v", p, err)
		}
		if !exists || !info.IsSymlink {
			t.Fatalf("Stat(%s) = %+v exists=%v, want exists+symlink", p, info, exists)
		}
	}
}

type memStore struct {
	objects map[string][]byte
	puts    int
}

func newMemStore() *memStore { return &memStore{objects: map[string][]byte{}} }

func (s *memStore) Put(_ context.Context, sum string, r io.Reader, _ int64, _, _ string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.objects[sum] = data
	s.puts++
	return nil
}

func (s *memStore) Get(_ context.Context, sum string) (io.ReadCloser, error) {
	data, ok := s.objects[sum]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *memStore) Exists(_ context.Context, sum string) (bool, error) {
	_, ok := s.objects[sum]
	return ok, nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestServiceWithOSFSBlocksTraversalGitAndSymlinks(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	repo := filepath.Join(ws, "repo")
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(repo, "linked-file")); err != nil {
		t.Fatal(err)
	}

	payload := []byte("asset-bytes")
	sum := sha256Hex(payload)
	store := newMemStore()
	store.objects[sum] = payload
	svc := &application.Service{FS: New(), R2: store, Out: io.Discard}

	badPaths := []string{
		"../escape",
		"/etc/passwd",
		".git/hooks/pre-commit",
		"linked-dir/secret.txt",
		"linked-dir/new.txt",
		"linked-file",
	}
	for _, rel := range badPaths {
		t.Run(rel, func(t *testing.T) {
			if _, err := svc.Add(ctx, repo, rel); err == nil {
				t.Fatalf("Add accepted %q", rel)
			}
			if err := svc.SaveManifest(repo, domain.Manifest{Version: 1, Objects: []domain.Object{{
				Path: rel, SHA256: sum, Size: int64(len(payload)),
			}}}); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Pull(ctx, ws, []string{"repo"}, application.PullOptions{Force: true}); err == nil {
				t.Fatalf("Pull accepted %q", rel)
			}
			// Ensure Push hits the local-file check (use a hash not present in store).
			missingSum := sha256Hex([]byte("top-secret"))
			if err := svc.SaveManifest(repo, domain.Manifest{Version: 1, Objects: []domain.Object{{
				Path: rel, SHA256: missingSum, Size: int64(len("top-secret")),
			}}}); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Push(ctx, ws, []string{"repo"}); err == nil {
				t.Fatalf("Push accepted %q", rel)
			}
			if store.puts != 0 {
				t.Fatalf("Push uploaded object for %q", rel)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(ws, "escape")); !os.IsNotExist(err) {
		t.Fatalf("escape file was created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "hooks", "pre-commit")); !os.IsNotExist(err) {
		t.Fatalf("git hook was created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("file written through symlink dir: %v", err)
	}
}

func TestServiceWithOSFSStreamingPullAndPushHashVerification(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	repo := filepath.Join(ws, "repo")
	docs := filepath.Join(repo, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}

	payload := bytes.Repeat([]byte("chunk-"), 32*1024)
	goodSum := sha256Hex(payload)
	store := newMemStore()
	svc := &application.Service{FS: New(), R2: store, Out: io.Discard}

	// Pull hash mismatch must fail and leave no temp file or destination.
	store.objects[goodSum] = append([]byte(nil), payload[:len(payload)-1]...)
	if err := svc.SaveManifest(repo, domain.Manifest{Version: 1, Objects: []domain.Object{{
		Path: "docs/large.bin", SHA256: goodSum, Size: int64(len(payload)),
	}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pull(ctx, ws, []string{"repo"}, application.PullOptions{}); err == nil {
		t.Fatal("Pull accepted mismatched stream")
	}
	entries, err := os.ReadDir(docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("leftover files in docs after failed pull: %v", entries)
	}

	// Valid pull writes destination cleanly with mode 0644 and no leftover temp files.
	store.objects[goodSum] = payload
	if _, err := svc.Pull(ctx, ws, []string{"repo"}, application.PullOptions{}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(docs, "large.bin")
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("pulled bytes mismatch")
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o, want 0644", info.Mode().Perm())
	}
	entries, err = os.ReadDir(docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "large.bin" {
		t.Fatalf("unexpected files in docs: %v", entries)
	}

	// Push hash mismatch must fail before R2.Put.
	delete(store.objects, goodSum)
	if err := os.WriteFile(dest, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Push(ctx, ws, []string{"repo"})
	if !errors.Is(err, domain.ErrHashMismatch) {
		t.Fatalf("Push err = %v, want ErrHashMismatch", err)
	}
	if store.puts != 0 {
		t.Fatalf("R2.Put called %d times on mismatch", store.puts)
	}
}
