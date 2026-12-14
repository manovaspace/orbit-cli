// Package handbook clones the staff handbook into the workspace. The handbook holds the workspace
// manifest, which the engine reloads after the clone.
package handbook

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/setup/engine"
	"github.com/manovaspace/orbit-cli/pkg/setup/spec"
)

const (
	partName       = "handbook"
	notCheckout    = "handbook/ exists but is not a git checkout: move it aside and rerun o setup"
	handbookGitSSH = "git@github.com:" + spec.HandbookRepo + ".git"
)

type part struct{}

// New returns the handbook part. It needs identity, so git can reach GitHub when it clones.
func New() engine.Part { return part{} }

func (part) Name() string    { return partName }
func (part) Needs() []string { return []string{"identity"} }

// Plan clones the handbook when <Root>/handbook has no .git/HEAD. A missing directory, or one
// holding nothing but an interrupted .git, is cloned fresh. Any other existing directory is a
// finding: the part never deletes user files.
func (part) Plan(ctx context.Context, s *engine.State) (engine.Plan, error) {
	dir := filepath.Join(s.Root, spec.HandbookPath)
	_, err := s.FS.Stat(filepath.Join(dir, ".git", "HEAD"))
	switch {
	case err == nil:
		return engine.Plan{}, nil
	case errors.Is(err, syscall.ENOTDIR):
		// handbook is a regular file, so .git/HEAD cannot exist under it.
		return notCheckoutPlan(), nil
	case !errors.Is(err, fs.ErrNotExist):
		return engine.Plan{}, clierr.Wrap(err, clierr.Failed("cannot read "+dir))
	}

	_, err = s.FS.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return cloneAction(s, dir, false)
	}
	if err != nil {
		return engine.Plan{}, clierr.Wrap(err, clierr.Failed("cannot read "+dir))
	}

	entries, err := s.FS.ReadDir(dir)
	if err != nil || !onlyInterruptedClone(entries) {
		return notCheckoutPlan(), nil
	}
	return cloneAction(s, dir, true)
}

// notCheckoutPlan is the error finding for an existing handbook/ that is not a git checkout.
func notCheckoutPlan() engine.Plan {
	return engine.Plan{Findings: []engine.Finding{{
		Part:     partName,
		Subject:  spec.HandbookPath,
		Message:  notCheckout,
		Severity: engine.SeverityError,
	}}}
}

// onlyInterruptedClone reports whether entries are empty or hold only a .git directory.
func onlyInterruptedClone(entries []os.DirEntry) bool {
	for _, e := range entries {
		if e.Name() != ".git" || !e.IsDir() {
			return false
		}
	}
	return true
}

// cloneAction plans git clone --filter=blob:none into dir, after removing a partial dir when
// remove is set. Do reloads the state, so the manifest is read once the clone exists.
func cloneAction(s *engine.State, dir string, remove bool) (engine.Plan, error) {
	url, err := spec.CloneURL(handbookGitSSH, s.Machine.GitProtocol)
	if err != nil {
		return engine.Plan{}, err
	}
	return engine.Plan{Actions: []engine.Action{{
		Part:    partName,
		Subject: spec.HandbookPath,
		Summary: "Clone handbook",
		Do: func(ctx context.Context) error {
			if remove {
				if err := s.FS.RemoveAll(dir); err != nil {
					return clierr.Wrap(err, clierr.Failed("cannot remove partial "+dir))
				}
			}
			if url == "" || strings.HasPrefix(url, "-") {
				return clierr.Usage(fmt.Sprintf("invalid clone URL %q: must not be empty or start with '-'", url))
			}
			if dir == "" || strings.HasPrefix(dir, "-") {
				return clierr.Usage(fmt.Sprintf("invalid clone directory %q: must not be empty or start with '-'", dir))
			}
			if err := s.FS.MkdirAll(s.Root, 0o755); err != nil {
				return clierr.Wrap(err, clierr.Failed("cannot create "+s.Root))
			}
			// GIT_TERMINAL_PROMPT=0 makes a missing credential fail the clone instead of hanging on a prompt.
			if _, err := s.Env.RunEnv(ctx, "", []string{"GIT_TERMINAL_PROMPT=0"}, "git", "clone", "--filter=blob:none", "--", url, dir); err != nil {
				return err
			}
			return s.Reload()
		},
	}}}, nil
}
