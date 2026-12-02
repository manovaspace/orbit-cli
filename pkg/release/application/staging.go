package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	releasedomain "github.com/manovaspace/orbit-cli/pkg/release/domain"
)

// Staging opens the pull request that stages main into the staging branch when
// none is open. It never merges: merging is `orbit pr merge`.
func (s *Service) Staging(ctx context.Context, selector string) (StagingResult, error) {
	repo, err := s.selectOne(selector)
	if err != nil {
		return StagingResult{}, err
	}
	if repo.Slug == "" {
		return StagingResult{}, clierr.Failed(fmt.Sprintf("%s has no GitHub remote", repo.Name))
	}

	result := StagingResult{Repo: repo.Name, Slug: repo.Slug}
	_, exists, err := s.Forge.BranchSHA(ctx, repo.Slug, releasedomain.StagingBranch)
	if err != nil {
		return result, withMessage(err, "staging refused: could not read the "+releasedomain.StagingBranch+" branch")
	}
	if !exists {
		return result, clierr.Failed(fmt.Sprintf("staging refused: %s has no %s branch; create %s from %s on origin, then run this again",
			repo.Slug, releasedomain.StagingBranch, releasedomain.StagingBranch, releasedomain.MainBranch))
	}

	open, err := s.Forge.ListOpen(ctx, repo.Slug)
	if err != nil {
		return result, withMessage(err, "could not list open pull requests")
	}
	if existing := findStagingPR(open); existing != nil {
		result.PullRequest = existing
		fmt.Fprintf(s.out(), "%s Staging pull request #%d is already open: %s\n",
			s.icon(s.UI.OK), existing.Number, s.bold(existing.URL))
	} else {
		fmt.Fprintf(s.out(), "%s Opening a pull request from %s to %s...\n",
			s.icon(s.UI.Arrow), s.bold(releasedomain.MainBranch), s.bold(releasedomain.StagingBranch))
		created, err := s.Forge.CreatePR(ctx, repo.Slug,
			fmt.Sprintf("chore: stage %s to %s", releasedomain.MainBranch, releasedomain.StagingBranch),
			fmt.Sprintf("Stage %s into %s. Merging is a manual step: orbit pr merge <n> --method merge.\n",
				releasedomain.MainBranch, releasedomain.StagingBranch),
			releasedomain.MainBranch, releasedomain.StagingBranch)
		if err != nil {
			return result, withMessage(err, "staging refused: could not open the pull request")
		}
		result.PullRequest = &created
		result.Created = true
		fmt.Fprintf(s.out(), "  %s Pull request #%d: %s\n", s.icon(s.UI.OK), created.Number, s.bold(created.URL))
	}

	fmt.Fprintf(s.out(), "%s Not merged. Merge with: orbit pr merge %d --method merge\n",
		s.icon(s.UI.Warn), result.PullRequest.Number)
	return result, nil
}

// ProdTag checks that tag exists on origin and is reachable from origin's
// staging branch. A tag that is not on the staging branch is refused. A tag on
// the staging branch still has no production deploy target, so the check is
// unverified and deploys nothing.
func (s *Service) ProdTag(ctx context.Context, selector, tag string) (ProdTagResult, error) {
	repo, err := s.selectOne(selector)
	if err != nil {
		return ProdTagResult{}, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" || strings.HasPrefix(tag, "-") {
		return ProdTagResult{}, clierr.Usage("tag must be a tag name that does not start with '-'")
	}

	result := ProdTagResult{Repo: repo.Name, Slug: repo.Slug, Tag: tag}
	exists, err := s.Git.RemoteTagExists(ctx, repo.Dir, tag)
	if err != nil {
		return result, withMessage(err, "prod refused: could not read tags on origin")
	}
	if !exists {
		return result, clierr.Failed(fmt.Sprintf("prod refused: tag %s does not exist on origin", tag))
	}

	stagingRef := releasedomain.StagingBranch
	if err := s.Git.Fetch(ctx, repo.Dir, "+refs/heads/"+stagingRef+":refs/remotes/origin/"+stagingRef); err != nil {
		return result, withMessage(err, "prod refused: could not fetch origin/"+stagingRef)
	}
	// No force: a local tag that differs from origin is refused, never moved.
	if err := s.Git.Fetch(ctx, repo.Dir, "refs/tags/"+tag+":refs/tags/"+tag); err != nil {
		return result, withMessage(err, "prod refused: could not fetch tag "+tag)
	}

	onRelease, err := s.Git.IsAncestor(ctx, repo.Dir, tag, "origin/"+stagingRef)
	if err != nil {
		return result, withMessage(err, "prod refused: could not compare tag "+tag+" with origin/"+stagingRef)
	}
	if !onRelease {
		return result, clierr.Failed(fmt.Sprintf("prod refused: tag is not on %s; stage it first (%s)", stagingRef, tag))
	}
	result.OnRelease = true
	return result, clierr.Unverified(fmt.Sprintf("production deploy target is not configured for %s", repo.Name))
}

// findStagingPR returns the open pull request from main into the staging
// branch, or nil.
func findStagingPR(open []PullRequest) *PullRequest {
	for i := range open {
		if releasedomain.IsStagingPR(open[i].Head, open[i].Base) {
			return &open[i]
		}
	}
	return nil
}
