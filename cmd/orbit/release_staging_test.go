package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/runner"
	"github.com/manovaspace/orbit-cli/pkg/runner/runnertest"
)

const (
	stagingRepoSlug = "manovaspace/orbit-cli"
	stagingNewPR    = "https://github.com/manovaspace/orbit-cli/pull/21"
	stagingListNone = `[]`
	releaseBotPR    = `{"number":12,"title":"chore: version packages","headRefName":"changeset-release/main","baseRefName":"main","author":{"login":"release-bot"},"url":"https://github.com/manovaspace/orbit-cli/pull/12"}`
	stagingOpenPR   = `{"number":20,"title":"chore: stage main to release","headRefName":"main","baseRefName":"release","author":{"login":"dev"},"url":"https://github.com/manovaspace/orbit-cli/pull/20"}`
)

// callLine returns the joined command line of every recorded call.
func callLines(fake *runnertest.Fake) []string {
	var lines []string
	for _, c := range fake.Calls() {
		lines = append(lines, strings.Join(append([]string{c.Name}, c.Args...), " "))
	}
	return lines
}

func hasCallPrefix(fake *runnertest.Fake, prefix string) bool {
	for _, line := range callLines(fake) {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func TestReleaseStagingOpensOrReusesPR(t *testing.T) {
	cases := []struct {
		name       string
		openPRs    string
		wantCreate bool
		wantNumber int64
	}{
		{name: "none open creates", openPRs: stagingListNone, wantCreate: true, wantNumber: 21},
		{name: "unrelated release PR open still creates", openPRs: "[" + releaseBotPR + "]", wantCreate: true, wantNumber: 21},
		{name: "staging PR already open is reused", openPRs: "[" + stagingOpenPR + "]", wantCreate: false, wantNumber: 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, _ := setupReleaseCommand(t)
			fake.On("gh api repos/"+stagingRepoSlug+"/git/ref/heads/release --jq .object.sha", runner.Result{Stdout: "rel123456789\n"}, nil)
			fake.On("gh pr list -R "+stagingRepoSlug, runner.Result{Stdout: tc.openPRs}, nil)
			fake.On("gh pr create -R "+stagingRepoSlug, runner.Result{Stdout: stagingNewPR + "\n"}, nil)

			out, err := runRootForTest(t, "release", "staging", "orbit-cli", "--json")
			if err != nil {
				t.Fatalf("release staging --json: %v\n%s", err, out)
			}
			env := decodeEnvelope(t, out)
			if !env.OK {
				t.Fatalf("unexpected envelope: %+v", env)
			}
			var data struct {
				Created     bool `json:"created"`
				PullRequest struct {
					Number int64  `json:"number"`
					URL    string `json:"url"`
					Head   string `json:"head"`
					Base   string `json:"base"`
				} `json:"pullRequest"`
			}
			if err := json.Unmarshal(env.Data, &data); err != nil {
				t.Fatalf("decoding data: %v", err)
			}
			if data.Created != tc.wantCreate || data.PullRequest.Number != tc.wantNumber {
				t.Errorf("staging = %+v, want created=%v number=%d", data, tc.wantCreate, tc.wantNumber)
			}
			if data.PullRequest.Head != "main" || data.PullRequest.Base != "release" {
				t.Errorf("pull request direction = %s -> %s, want main -> release", data.PullRequest.Head, data.PullRequest.Base)
			}
			if got := hasCallPrefix(fake, "gh pr create"); got != tc.wantCreate {
				t.Errorf("gh pr create called = %v, want %v", got, tc.wantCreate)
			}
			if hasCallPrefix(fake, "gh pr merge") {
				t.Error("release staging must never merge")
			}
		})
	}
}

func TestReleaseStagingRefusesMissingReleaseBranch(t *testing.T) {
	fake, _ := setupReleaseCommand(t)
	fake.On("gh api repos/"+stagingRepoSlug+"/git/ref/heads/release --jq .object.sha", runner.Result{Stderr: "HTTP 404: Not Found\n"}, &releaseFakeError{})

	_, err := runRootForTest(t, "release", "staging", "orbit-cli")
	if err == nil {
		t.Fatal("expected staging to refuse without a release branch")
	}
	if exitCodeFor(err) != 1 {
		t.Errorf("exit code = %d, want 1", exitCodeFor(err))
	}
	if !strings.Contains(err.Error(), "has no release branch") || !strings.Contains(err.Error(), "create") {
		t.Errorf("message should tell the operator to create release: %v", err)
	}
	if hasCallPrefix(fake, "gh pr create") || hasCallPrefix(fake, "gh pr list") {
		t.Errorf("staging opened or listed pull requests without a release branch: %v", callLines(fake))
	}
}

// stagingTagAnswers scripts the git calls of `release prod <repo> <tag>`.
func stagingTagAnswers(fake *runnertest.Fake, dir, tag, lsRemote string, ancestor runner.Result, ancestorErr error) {
	fake.On("git -C "+dir+" ls-remote --tags -- origin refs/tags/"+tag, runner.Result{Stdout: lsRemote}, nil)
	fake.On("git -C "+dir+" fetch --quiet -- origin +refs/heads/release:refs/remotes/origin/release", runner.Result{}, nil)
	fake.On("git -C "+dir+" fetch --quiet -- origin refs/tags/"+tag+":refs/tags/"+tag, runner.Result{}, nil)
	fake.On("git -C "+dir+" merge-base --is-ancestor -- "+tag+" origin/release", ancestor, ancestorErr)
}

func TestReleaseProdTagCheck(t *testing.T) {
	const tag = "v1.2.3"
	cases := []struct {
		name      string
		args      []string
		lsRemote  string
		ancestor  runner.Result
		ancestErr error
		wantExit  int
		wantCode  string
		wantMsg   string
	}{
		{
			name:     "tag missing on origin refuses",
			args:     []string{"orbit-cli", tag, "--json"},
			lsRemote: "",
			wantExit: 1, wantCode: "failed", wantMsg: "does not exist on origin",
		},
		{
			name:     "tag not on release refuses",
			args:     []string{"orbit-cli", tag, "--json"},
			lsRemote: "1111111\trefs/tags/" + tag + "\n",
			ancestor: runner.Result{ExitCode: 1}, ancestErr: &releaseFakeError{},
			wantExit: 1, wantCode: "failed", wantMsg: "tag is not on release; stage it first",
		},
		{
			name:     "tag on release exits 2 with no deploy target",
			args:     []string{"orbit-cli", tag, "--json"},
			lsRemote: "1111111\trefs/tags/" + tag + "\n",
			ancestor: runner.Result{},
			wantExit: 2, wantCode: "unverified", wantMsg: "production deploy target is not configured for orbit-cli",
		},
		{
			name:     "option-like tag is a usage error",
			args:     []string{"orbit-cli", "--", "-bad"},
			wantExit: 3,
		},
		{
			name:     "merge flags are refused in tag mode",
			args:     []string{"orbit-cli", tag, "--method", "squash"},
			wantExit: 3,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, root := setupReleaseCommand(t)
			stagingTagAnswers(fake, releaseRepoDir(root), tag, tc.lsRemote, tc.ancestor, tc.ancestErr)

			out, err := runRootForTest(t, append([]string{"release", "prod"}, tc.args...)...)
			if err == nil {
				t.Fatalf("expected exit %d, got success\n%s", tc.wantExit, out)
			}
			if exitCodeFor(err) != tc.wantExit {
				t.Errorf("exit code = %d, want %d (%v)", exitCodeFor(err), tc.wantExit, err)
			}
			if tc.wantMsg == "" {
				return
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("message = %q, want it to contain %q", err.Error(), tc.wantMsg)
			}
			env := decodeEnvelope(t, out)
			if env.OK || env.Error == nil || env.Error.Code != tc.wantCode {
				t.Fatalf("unexpected envelope: %+v", env)
			}
			if hasCallPrefix(fake, "gh pr merge") || hasCallPrefix(fake, "gh workflow run") {
				t.Errorf("prod tag check must not merge or dispatch: %v", callLines(fake))
			}
		})
	}
}
