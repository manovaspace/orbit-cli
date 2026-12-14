// Package gitcli implements the release git port over a runner.Runner.
package gitcli

import (
	"context"
	"fmt"
	"strings"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/runner"
)

// Git calls `git -C <dir>` through a runner.Runner.
type Git struct {
	Runner runner.Runner
}

// New builds a Git over r.
func New(r runner.Runner) *Git { return &Git{Runner: r} }

func (g *Git) run(ctx context.Context, dir string, args ...string) (runner.Result, error) {
	if dir == "" {
		dir = "."
	}
	return g.Runner.Run(ctx, dir, "git", append([]string{"-C", dir}, args...)...)
}

// RevParse resolves ref to a commit SHA.
func (g *Git) RevParse(ctx context.Context, dir, ref string) (string, error) {
	if err := validateRef("ref", ref); err != nil {
		return "", err
	}
	res, err := g.run(ctx, dir, "rev-parse", "--verify", "--end-of-options", ref)
	if err != nil {
		return "", gitError(err, res)
	}
	return strings.TrimSpace(res.Stdout), nil
}

// LatestTag returns the highest version tag, or an empty string when the
// repository has no tags.
func (g *Git) LatestTag(ctx context.Context, dir string) (string, error) {
	res, err := g.run(ctx, dir, "tag", "--list", "--sort=-v:refname")
	if err != nil {
		return "", gitError(err, res)
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if tag := strings.TrimSpace(line); tag != "" {
			return tag, nil
		}
	}
	return "", nil
}

// RemoteTagExists asks origin whether it has the tag. An empty ls-remote answer
// means origin has no such tag.
func (g *Git) RemoteTagExists(ctx context.Context, dir, tag string) (bool, error) {
	if err := validateRef("tag", tag); err != nil {
		return false, err
	}
	res, err := g.run(ctx, dir, "ls-remote", "--tags", "--", "origin", "refs/tags/"+tag)
	if err != nil {
		return false, gitError(err, res)
	}
	return strings.TrimSpace(res.Stdout) != "", nil
}

// Fetch updates the local refs named by refspec from origin.
func (g *Git) Fetch(ctx context.Context, dir, refspec string) error {
	if err := validateRef("refspec", refspec); err != nil {
		return err
	}
	res, err := g.run(ctx, dir, "fetch", "--quiet", "--", "origin", refspec)
	if err != nil {
		return gitError(err, res)
	}
	return nil
}

// IsAncestor runs `git merge-base --is-ancestor`. Exit 1 means not an ancestor;
// any other failure is an error.
func (g *Git) IsAncestor(ctx context.Context, dir, ancestor, descendant string) (bool, error) {
	if err := validateRef("ancestor", ancestor); err != nil {
		return false, err
	}
	if err := validateRef("descendant", descendant); err != nil {
		return false, err
	}
	res, err := g.run(ctx, dir, "merge-base", "--is-ancestor", "--", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	if res.ExitCode == 1 {
		return false, nil
	}
	return false, gitError(err, res)
}

func validateRef(kind, val string) error {
	if val == "" || strings.HasPrefix(val, "-") {
		return clierr.Usage(fmt.Sprintf("invalid %s %q: must not be empty or start with '-'", kind, val))
	}
	return nil
}

// gitError keeps the runner's clierr code and prefers git's own stderr text.
func gitError(err error, res runner.Result) error {
	detail := strings.TrimSpace(res.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(res.Stdout)
	}
	if detail == "" {
		return err
	}
	return &clierr.Error{Code: clierr.Code(err), Exit: clierr.ExitCode(err), Message: detail}
}
