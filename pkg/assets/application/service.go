package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"

	"github.com/manovaspace/orbit-cli/pkg/assets/domain"
	"gopkg.in/yaml.v3"
)

// Pull downloads missing or outdated assets for relPaths under workspaceRoot.
func (s *Service) Pull(ctx context.Context, workspaceRoot string, relPaths []string, opts PullOptions) (PullResult, error) {
	result := PullResult{Repositories: []string{}}
	var first error
	for _, rel := range relPaths {
		root := filepath.Join(workspaceRoot, rel)
		has, err := s.HasManifest(root)
		if err != nil {
			return result, err
		}
		if !has {
			continue
		}
		result.Repositories = append(result.Repositories, rel)
		if err := s.pullRepo(ctx, root, opts); err != nil {
			if first == nil {
				first = fmt.Errorf("%s: %w", rel, err)
			}
		}
	}
	if first != nil {
		return result, first
	}
	fmt.Fprintln(s.out(), "Assets pulled.")
	return result, nil
}

// Push uploads index objects that are missing from the store.
func (s *Service) Push(ctx context.Context, workspaceRoot string, relPaths []string) (PushResult, error) {
	result := PushResult{Repositories: []string{}}
	var first error
	for _, rel := range relPaths {
		root := filepath.Join(workspaceRoot, rel)
		has, err := s.HasManifest(root)
		if err != nil {
			return result, err
		}
		if !has {
			continue
		}
		result.Repositories = append(result.Repositories, rel)
		if err := s.pushRepo(ctx, root); err != nil {
			if first == nil {
				first = fmt.Errorf("%s: %w", rel, err)
			}
		}
	}
	if first != nil {
		return result, first
	}
	fmt.Fprintln(s.out(), "Assets pushed.")
	return result, nil
}

// Status reports the local state of every indexed asset and renders the same
// lines `orbit assets status` has always printed.
func (s *Service) Status(_ context.Context, workspaceRoot string, relPaths []string) (StatusResult, error) {
	result := StatusResult{Repositories: []StatusRepository{}}
	out := s.out()
	for _, rel := range relPaths {
		root := filepath.Join(workspaceRoot, rel)
		has, err := s.HasManifest(root)
		if err != nil {
			return result, err
		}
		if !has {
			continue
		}
		files, err := s.statusRepo(root)
		if err != nil {
			return result, err
		}
		result.Repositories = append(result.Repositories, StatusRepository{Path: rel, Files: files})
		fmt.Fprintf(out, "%s\n", rel)
		for _, file := range files {
			mark := "ok"
			if file.State != domain.FileOK {
				result.Problems++
				mark = string(file.State)
			}
			fmt.Fprintf(out, "  %s  %s\n", mark, file.Path)
		}
	}
	return result, nil
}

// Add hashes, uploads and gitignores relPath, then records it in the manifest.
func (s *Service) Add(ctx context.Context, repoRoot, relPath string) (AddResult, error) {
	abs, err := s.resolveAssetPath(repoRoot, relPath)
	if err != nil {
		return AddResult{}, err
	}
	relPath = filepath.ToSlash(relPath)
	sum, size, err := s.FS.HashFile(abs)
	if err != nil {
		return AddResult{}, err
	}
	contentType := domain.ContentTypeFor(relPath)
	exists, err := s.R2.Exists(ctx, sum)
	if err != nil {
		return AddResult{}, err
	}
	if !exists {
		f, err := s.FS.Open(abs)
		if err != nil {
			return AddResult{}, err
		}
		err = s.R2.Put(ctx, sum, f, size, contentType, relPath)
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if err != nil {
			return AddResult{}, err
		}
	}
	obj := domain.Object{Path: relPath, SHA256: sum, Size: size, ContentType: contentType}
	m, err := s.LoadManifest(repoRoot)
	if err != nil {
		return AddResult{}, err
	}
	m.Upsert(obj)
	if err := s.SaveManifest(repoRoot, m); err != nil {
		return AddResult{}, err
	}
	if err := s.ensureGitignore(repoRoot, relPath); err != nil {
		return AddResult{}, err
	}
	return AddResult{Object: obj, Small: domain.WarnSmall(obj.Size)}, nil
}

// HasManifest reports whether repoRoot has an orbit-assets.yaml index.
func (s *Service) HasManifest(repoRoot string) (bool, error) {
	_, exists, err := s.FS.Stat(filepath.Join(repoRoot, domain.ManifestFile))
	return exists, err
}

// LoadManifest reads the index of repoRoot, defaulting to an empty v1 index.
func (s *Service) LoadManifest(repoRoot string) (domain.Manifest, error) {
	path := filepath.Join(repoRoot, domain.ManifestFile)
	data, err := s.FS.ReadFile(path)
	if err != nil {
		if !s.exists(path) {
			return domain.Manifest{Version: 1, Objects: []domain.Object{}}, nil
		}
		return domain.Manifest{}, fmt.Errorf("read %s: %w", path, err)
	}
	var m domain.Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return domain.Manifest{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if m.Version == 0 {
		m.Version = 1
	}
	if m.Objects == nil {
		m.Objects = []domain.Object{}
	}
	return m, nil
}

// SaveManifest writes the index of repoRoot.
func (s *Service) SaveManifest(repoRoot string, m domain.Manifest) error {
	if m.Version == 0 {
		m.Version = 1
	}
	if m.Objects == nil {
		m.Objects = []domain.Object{}
	}
	data, err := yaml.Marshal(&m)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", domain.ManifestFile, err)
	}
	if err := s.FS.WriteFile(filepath.Join(repoRoot, domain.ManifestFile), data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", domain.ManifestFile, err)
	}
	return nil
}

func (s *Service) pullRepo(ctx context.Context, repoRoot string, opts PullOptions) error {
	m, err := s.LoadManifest(repoRoot)
	if err != nil {
		return err
	}
	var first error
	for _, obj := range m.Objects {
		if err := s.pullOne(ctx, repoRoot, obj, opts.Force); err != nil {
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (s *Service) pullOne(ctx context.Context, repoRoot string, obj domain.Object, force bool) error {
	abs, err := s.resolveAssetPath(repoRoot, obj.Path)
	if err != nil {
		return err
	}
	if !isValidSHA256(obj.SHA256) {
		return fmt.Errorf("%s: invalid sha256 %q", obj.Path, obj.SHA256)
	}
	info, exists, err := s.FS.Stat(abs)
	if err != nil {
		return err
	}
	if exists && info.IsDir {
		return fmt.Errorf("%s: destination is a directory", obj.Path)
	}
	if exists && !info.IsDir {
		sum, _, err := s.FS.HashFile(abs)
		if err != nil {
			return err
		}
		if strings.EqualFold(sum, obj.SHA256) {
			return nil
		}
		if !force {
			return fmt.Errorf("%s: %w", obj.Path, domain.ErrHashMismatch)
		}
	}
	rc, err := s.R2.Get(ctx, obj.SHA256)
	if err != nil {
		return fmt.Errorf("%s: %w", obj.Path, err)
	}
	defer func() { _ = rc.Close() }()

	dir := filepath.Dir(abs)
	if err := s.FS.MkdirAll(dir); err != nil {
		return err
	}
	tmp, err := s.FS.CreateTemp(dir, ".orbit-asset-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = s.FS.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), rc); err != nil {
		_ = tmp.Close()
		return err
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(got, obj.SHA256) {
		_ = tmp.Close()
		return fmt.Errorf("%s: downloaded hash %s != %s", obj.Path, got, obj.SHA256)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := s.FS.Rename(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Service) pushRepo(ctx context.Context, repoRoot string) error {
	m, err := s.LoadManifest(repoRoot)
	if err != nil {
		return err
	}
	for _, obj := range m.Objects {
		abs, err := s.resolveAssetPath(repoRoot, obj.Path)
		if err != nil {
			return fmt.Errorf("push %s: %w", obj.Path, err)
		}
		if !isValidSHA256(obj.SHA256) {
			return fmt.Errorf("push %s: invalid sha256 %q", obj.Path, obj.SHA256)
		}
		ok, err := s.R2.Exists(ctx, obj.SHA256)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		sum, size, err := s.FS.HashFile(abs)
		if err != nil {
			return fmt.Errorf("push %s: %w", obj.Path, err)
		}
		if !strings.EqualFold(sum, obj.SHA256) {
			return fmt.Errorf("push %s: %w (got %s, want %s)", obj.Path, domain.ErrHashMismatch, sum, obj.SHA256)
		}
		f, err := s.FS.Open(abs)
		if err != nil {
			return fmt.Errorf("push %s: %w", obj.Path, err)
		}
		err = s.R2.Put(ctx, obj.SHA256, f, size, obj.ContentType, obj.Path)
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) statusRepo(repoRoot string) ([]domain.FileStatus, error) {
	m, err := s.LoadManifest(repoRoot)
	if err != nil {
		return nil, err
	}
	out := make([]domain.FileStatus, 0, len(m.Objects))
	for _, obj := range m.Objects {
		abs, err := s.resolveAssetPath(repoRoot, obj.Path)
		if err != nil {
			out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileMismatch, Error: err.Error()})
			continue
		}
		info, exists, err := s.FS.Stat(abs)
		if err != nil {
			out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileMismatch, Error: err.Error()})
			continue
		}
		if !exists {
			out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileMissing})
			continue
		}
		if info.IsDir {
			out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileMissing, Error: "is a directory"})
			continue
		}
		sum, _, err := s.FS.HashFile(abs)
		if err != nil {
			out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileMismatch, Error: err.Error()})
			continue
		}
		if !strings.EqualFold(sum, obj.SHA256) {
			out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileMismatch})
			continue
		}
		out = append(out, domain.FileStatus{Path: obj.Path, State: domain.FileOK})
	}
	return out, nil
}

func (s *Service) ensureGitignore(repoRoot, relPath string) error {
	relPath = filepath.ToSlash(relPath)
	path := filepath.Join(repoRoot, ".gitignore")

	data, readErr := s.FS.ReadFile(path)
	existing := map[string]struct{}{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			existing[line] = struct{}{}
		}
	}
	if _, ok := existing[relPath]; ok {
		return nil
	}

	if readErr != nil && !s.exists(path) {
		body := "# orbit-assets — synced by `orbit assets`, not git\n" + relPath + "\n"
		return s.FS.WriteFile(path, []byte(body), 0o644)
	}
	if readErr != nil {
		return fmt.Errorf("read .gitignore: %w", readErr)
	}

	content := string(data)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += relPath + "\n"
	if err := s.FS.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("open .gitignore: %w", err)
	}
	return nil
}

func (s *Service) exists(path string) bool {
	_, exists, err := s.FS.Stat(path)
	return err == nil && exists
}

func (s *Service) out() io.Writer {
	if s.Out == nil {
		return io.Discard
	}
	return s.Out
}

func (s *Service) resolveAssetPath(repoRoot, assetPath string) (string, error) {
	if repoRoot == "" {
		return "", fmt.Errorf("empty repository root")
	}
	if err := validateAssetRelPath(assetPath); err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repository root %q: %w", repoRoot, err)
	}
	absTarget := filepath.Join(absRoot, filepath.FromSlash(assetPath))
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("asset path %q escapes repository root", assetPath)
	}

	_, rootExists, err := s.FS.Stat(absRoot)
	if err != nil {
		return "", fmt.Errorf("stat repository root %q: %w", absRoot, err)
	}
	evalRoot := absRoot
	deepestExisting := ""
	if rootExists {
		evalRoot, err = s.FS.EvalSymlinks(absRoot)
		if err != nil {
			return "", fmt.Errorf("resolve repository root %q: %w", absRoot, err)
		}
		deepestExisting = absRoot
	}

	cur := absRoot
	for _, seg := range strings.Split(assetPath, "/") {
		cur = filepath.Join(cur, seg)
		info, exists, err := s.FS.Stat(cur)
		if err != nil {
			return "", fmt.Errorf("stat asset path %q: %w", assetPath, err)
		}
		if !exists {
			continue
		}
		if info.IsSymlink {
			return "", fmt.Errorf("asset path %q must not traverse symlink %q", assetPath, seg)
		}
		deepestExisting = cur
	}

	if rootExists && deepestExisting != "" {
		evalExisting, err := s.FS.EvalSymlinks(deepestExisting)
		if err != nil {
			return "", fmt.Errorf("resolve asset path %q: %w", assetPath, err)
		}
		if !isWithinRoot(evalRoot, evalExisting) {
			return "", fmt.Errorf("asset path %q escapes repository root via symlink", assetPath)
		}
		if deepestExisting == absTarget && evalExisting == evalRoot {
			return "", fmt.Errorf("asset path %q resolves to repository root", assetPath)
		}
	}
	return absTarget, nil
}

func validateAssetRelPath(assetPath string) error {
	if assetPath == "" {
		return fmt.Errorf("asset path must not be empty")
	}
	if strings.ContainsRune(assetPath, 0) {
		return fmt.Errorf("asset path %q contains NUL byte", assetPath)
	}
	if strings.Contains(assetPath, `\`) {
		return fmt.Errorf("asset path %q must not contain backslashes", assetPath)
	}
	if len(assetPath) >= 2 && isASCIIAlpha(assetPath[0]) && assetPath[1] == ':' {
		return fmt.Errorf("asset path %q must not contain a drive prefix", assetPath)
	}
	if filepath.IsAbs(assetPath) || strings.HasPrefix(assetPath, "/") {
		return fmt.Errorf("asset path %q must be relative", assetPath)
	}
	for _, seg := range strings.Split(assetPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("asset path %q contains invalid segment %q", assetPath, seg)
		}
		if strings.EqualFold(seg, ".git") {
			return fmt.Errorf("asset path %q must not access .git", assetPath)
		}
	}
	if path.Clean(assetPath) != assetPath {
		return fmt.Errorf("asset path %q must be clean", assetPath)
	}
	return nil
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isValidSHA256(sum string) bool {
	if len(sum) != sha256.Size*2 {
		return false
	}
	for i := range len(sum) {
		c := sum[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}
