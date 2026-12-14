// Package workspace bootstraps the workspace directory tree, git hooks, MCP
// environment and Cursor symlinks. External git commands go through
// runner.Runner.
package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/manovaspace/orbit-cli/pkg/runner"
)

// Bootstrapper performs the idempotent workspace bootstrap tasks.
type Bootstrapper struct {
	Runner runner.Runner
}

// New builds a Bootstrapper over r.
func New(r runner.Runner) *Bootstrapper {
	return &Bootstrapper{Runner: r}
}

// SetupWorkspace runs all standard idempotent workspace bootstrap tasks:
// 1. Ensure standard workspace directory hierarchy exists.
// 2. Configure git core.hooksPath if .githooks exists.
// 3. Setup .cursor/mcp.env from templates if missing.
// 4. Symlink Cursor rules and skills from handbook/cursor into .cursor/.
func (b *Bootstrapper) SetupWorkspace(workspaceRoot string, repoPaths ...string) error {
	if err := b.EnsureWorkspaceDirs(workspaceRoot); err != nil {
		return err
	}
	if err := b.InstallGitHooks(workspaceRoot, repoPaths...); err != nil {
		return err
	}
	if err := b.SetupMCPEnvironment(workspaceRoot); err != nil {
		return err
	}
	return b.SymlinkCursorRules(workspaceRoot)
}

// EnsureWorkspaceDirs ensures that standard top-level workspace directories exist.
func (b *Bootstrapper) EnsureWorkspaceDirs(workspaceRoot string) error {
	dirs := []string{"orbit", "manovaspace", "clients", "documents", "share", "temp"}
	for _, d := range dirs {
		target := filepath.Join(workspaceRoot, d)
		if err := ensureSafeDirectory(workspaceRoot, target); err != nil {
			return fmt.Errorf("failed to create workspace directory %s: %w", target, err)
		}
	}
	return nil
}

// InstallGitHooks installs shared hooks only in explicitly selected repository
// roots. With no selection it considers the workspace root itself, never its
// ancestor.
func (b *Bootstrapper) InstallGitHooks(workspaceRoot string, repoPaths ...string) error {
	githooksPath := filepath.Join(workspaceRoot, ".githooks")
	fi, err := os.Stat(githooksPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("hooks path is not a directory: %s", githooksPath)
	}
	if len(repoPaths) == 0 {
		repoPaths = []string{"."}
	}
	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return err
	}
	ctx := context.Background()
	for _, repoPath := range repoPaths {
		repoRoot := repoPath
		if !filepath.IsAbs(repoRoot) {
			repoRoot = filepath.Join(absRoot, repoRoot)
		}
		if err := checkDirectoryParents(absRoot, repoRoot); err != nil {
			return err
		}
		rel, err := filepath.Rel(absRoot, repoRoot)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("selected repository escapes workspace: %s", repoPath)
		}
		if _, err := os.Lstat(filepath.Join(repoRoot, ".git")); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		top, err := b.Runner.Run(ctx, "", "git", "-C", repoRoot, "rev-parse", "--show-toplevel")
		if err != nil {
			return fmt.Errorf("selected path is not a worktree: %s", repoRoot)
		}
		realRoot, err := filepath.EvalSymlinks(repoRoot)
		if err != nil {
			return err
		}
		if strings.TrimSpace(top.Stdout) != realRoot {
			return fmt.Errorf("selected path is not a repository root: %s", repoRoot)
		}
		hooks := filepath.Join(absRoot, ".githooks")
		if rel == "." {
			hooks = ".githooks"
		}
		old, err := b.Runner.Run(ctx, "", "git", "-C", repoRoot, "config", "--local", "--get", "core.hooksPath")
		if err != nil && old.ExitCode != 1 {
			return fmt.Errorf("read hooks config: %w", err)
		}
		if value := strings.TrimSpace(old.Stdout); value != "" && value != hooks {
			return fmt.Errorf("refusing conflicting core.hooksPath in %s", repoRoot)
		}
		global, globalErr := b.Runner.Run(ctx, "", "git", "config", "--global", "--show-origin", "--get", "core.hooksPath")
		if globalErr == nil && len(global.Stdout) > 0 {
			slog.Warn("Global hooks override present; installing selected repository local override", "repository", repoRoot)
		}
		res, configErr := b.Runner.Run(ctx, "", "git", "-C", repoRoot, "config", "--local", "core.hooksPath", hooks)
		if configErr != nil {
			return fmt.Errorf("configure repository hooks: %s: %w", commandDetail(res, configErr), configErr)
		}
	}
	return nil
}

// SetupMCPEnvironment ensures .cursor/mcp.env exists, copying from
// mcp.env.example if available.
func (b *Bootstrapper) SetupMCPEnvironment(workspaceRoot string) error {
	cursorDir := filepath.Join(workspaceRoot, ".cursor")
	targetEnv := filepath.Join(cursorDir, "mcp.env")

	if err := checkDirectoryParents(workspaceRoot, cursorDir); err != nil {
		return err
	}
	// Existing regular environments are preserved; aliases and other entries are conflicts.
	if info, err := os.Lstat(targetEnv); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing non-regular environment path %s", targetEnv)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	// Candidate template paths in order of preference
	candidates := []string{
		filepath.Join(workspaceRoot, ".cursor", "mcp.env.example"),
		filepath.Join(workspaceRoot, "handbook", "cursor", "mcp.env.example"),
		filepath.Join(workspaceRoot, "mcp.env.example"),
	}

	var templateData []byte
	for _, c := range candidates {
		if data, err := os.ReadFile(c); err == nil {
			templateData = data
			break
		}
	}

	if templateData == nil {
		templateData = []byte("# Cursor MCP Environment Configuration\n# Set credentials for local MCP servers\n")
	}

	if err := ensureSafeDirectory(workspaceRoot, cursorDir); err != nil {
		return fmt.Errorf("failed to create .cursor directory: %w", err)
	}

	file, err := os.OpenFile(targetEnv, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("failed to create %s without replacement: %w", targetEnv, err)
	}
	_, writeErr := file.Write(templateData)
	closeErr := file.Close()
	if writeErr != nil {
		return fmt.Errorf("failed to write %s: %w", targetEnv, writeErr)
	}
	if closeErr != nil {
		return closeErr
	}

	return nil
}

// SymlinkCursorRules symlinks Cursor rules and skills from handbook/cursor/
// into .cursor/ if handbook is present.
func (b *Bootstrapper) SymlinkCursorRules(workspaceRoot string) error {
	handbookCursor := filepath.Join(workspaceRoot, "handbook", "cursor")
	fi, err := os.Stat(handbookCursor)
	if err != nil || !fi.IsDir() {
		// handbook/cursor does not exist, nothing to symlink
		return nil
	}

	cursorDir := filepath.Join(workspaceRoot, ".cursor")
	for _, directory := range []string{cursorDir, filepath.Join(cursorDir, "rules"), filepath.Join(cursorDir, "skills")} {
		if err := checkDirectoryParents(workspaceRoot, directory); err != nil {
			return err
		}
	}
	if err := ensureSafeDirectory(workspaceRoot, cursorDir); err != nil {
		return fmt.Errorf("failed to create .cursor directory: %w", err)
	}

	// Symlink rules from handbook/cursor/rules/ into .cursor/rules/
	handbookRules := filepath.Join(handbookCursor, "rules")
	if rfi, err := os.Stat(handbookRules); err == nil && rfi.IsDir() {
		targetRulesDir := filepath.Join(cursorDir, "rules")
		if err := ensureSafeDirectory(workspaceRoot, targetRulesDir); err != nil {
			return fmt.Errorf("failed to create .cursor/rules directory: %w", err)
		}

		entries, err := os.ReadDir(handbookRules)
		if err != nil {
			return fmt.Errorf("failed to read rules directory %s: %w", handbookRules, err)
		}

		for _, entry := range entries {
			src := filepath.Join(handbookRules, entry.Name())
			dest := filepath.Join(targetRulesDir, entry.Name())
			if err := createSymlink(workspaceRoot, src, dest); err != nil {
				return err
			}
		}
	}

	// Symlink skills from handbook/cursor/skills/ into .cursor/skills/
	handbookSkills := filepath.Join(handbookCursor, "skills")
	if sfi, err := os.Stat(handbookSkills); err == nil && sfi.IsDir() {
		targetSkillsDir := filepath.Join(cursorDir, "skills")
		if err := ensureSafeDirectory(workspaceRoot, targetSkillsDir); err != nil {
			return fmt.Errorf("failed to create .cursor/skills directory: %w", err)
		}

		entries, err := os.ReadDir(handbookSkills)
		if err != nil {
			return fmt.Errorf("failed to read skills directory %s: %w", handbookSkills, err)
		}

		for _, entry := range entries {
			src := filepath.Join(handbookSkills, entry.Name())
			dest := filepath.Join(targetSkillsDir, entry.Name())
			if err := createSymlink(workspaceRoot, src, dest); err != nil {
				return err
			}
		}
	}

	// Symlink additional workspace cursor artifacts if present
	links := []struct {
		src  string
		dest string
	}{
		{
			src:  filepath.Join(handbookCursor, ".cursorignore"),
			dest: filepath.Join(workspaceRoot, ".cursorignore"),
		},
		{
			src:  filepath.Join(handbookCursor, "AGENTS.workspace.md"),
			dest: filepath.Join(workspaceRoot, "AGENTS.md"),
		},
		{
			src:  filepath.Join(handbookCursor, "README.workspace.md"),
			dest: filepath.Join(workspaceRoot, "README.md"),
		},
		{
			src:  filepath.Join(handbookCursor, "setup-mcp.sh"),
			dest: filepath.Join(cursorDir, "setup-mcp.sh"),
		},
	}

	for _, link := range links {
		if _, err := os.Stat(link.src); err == nil {
			if err := createSymlink(workspaceRoot, link.src, link.dest); err != nil {
				return err
			}
		}
	}

	return nil
}

// createSymlink refuses replacement conflicts and preserves existing originals.
func createSymlink(workspaceRoot, src, dest string) error {
	destDir := filepath.Dir(dest)
	if err := ensureSafeDirectory(workspaceRoot, destDir); err != nil {
		return fmt.Errorf("create directory %s: %w", destDir, err)
	}
	if target, err := os.Readlink(dest); err == nil && target == src {
		return nil
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("refusing to replace existing path %s", dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Symlink(src, dest); err != nil {
		return fmt.Errorf("symlink %s to %s: %w", src, dest, err)
	}
	return nil
}

// checkDirectoryParents rejects aliases inside workspaceRoot before bootstrap
// writes. Missing descendants are allowed, and OS-level ancestor symlinks above
// workspaceRoot (such as /var -> /private/var on macOS) are permitted as long
// as every existing segment inside workspaceRoot is real and resolves within
// workspaceRoot.
func checkDirectoryParents(workspaceRoot, directory string) error {
	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return err
	}
	absDir, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	if !isWithin(absRoot, absDir) {
		return fmt.Errorf("refusing destination %s outside workspace %s", absDir, absRoot)
	}
	if rootInfo, err := os.Stat(absRoot); err == nil {
		if !rootInfo.IsDir() {
			return fmt.Errorf("refusing aliased or non-directory destination %s", absRoot)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	var deepestExisting string
	for path := absDir; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err == nil {
			if deepestExisting == "" {
				deepestExisting = path
			}
			if path == absRoot {
				break
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing aliased or non-directory destination %s", path)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if path == absRoot || filepath.Dir(path) == path {
			break
		}
	}

	if deepestExisting != "" {
		resolvedRoot, err := filepath.EvalSymlinks(absRoot)
		if err == nil {
			resolvedTarget, err := filepath.EvalSymlinks(deepestExisting)
			if err != nil {
				return err
			}
			if !isWithin(resolvedRoot, resolvedTarget) {
				return fmt.Errorf("refusing aliased or non-directory destination %s", deepestExisting)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func isWithin(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func ensureSafeDirectory(workspaceRoot, directory string) error {
	if err := checkDirectoryParents(workspaceRoot, directory); err != nil {
		return err
	}
	return os.MkdirAll(directory, 0o755)
}

func commandDetail(res runner.Result, err error) string {
	if detail := strings.TrimSpace(res.Stderr); detail != "" {
		return detail
	}
	if detail := strings.TrimSpace(res.Stdout); detail != "" {
		return detail
	}
	if err != nil {
		return err.Error()
	}
	return ""
}
