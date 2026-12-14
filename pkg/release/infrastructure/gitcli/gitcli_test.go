package gitcli

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/runner"
	"github.com/manovaspace/orbit-cli/pkg/runner/runnertest"
)

const testDir = "/repo"

func TestRevParseArgs(t *testing.T) {
	fake := &runnertest.Fake{}
	fake.On("git -C "+testDir+" rev-parse --verify --end-of-options origin/main", runner.Result{Stdout: "abc123\n"}, nil)

	sha, err := New(fake).RevParse(context.Background(), testDir, "origin/main")
	if err != nil || sha != "abc123" {
		t.Fatalf("sha = %q err = %v", sha, err)
	}
	want := []string{"-C", testDir, "rev-parse", "--verify", "--end-of-options", "origin/main"}
	if got := fake.Calls()[0].Args; !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
}

func TestLatestTagArgs(t *testing.T) {
	fake := &runnertest.Fake{}
	fake.On("git -C "+testDir+" tag --list", runner.Result{Stdout: "v1.3.0\nv1.2.0\n"}, nil)

	tag, err := New(fake).LatestTag(context.Background(), testDir)
	if err != nil || tag != "v1.3.0" {
		t.Fatalf("tag = %q err = %v", tag, err)
	}
	want := []string{"-C", testDir, "tag", "--list", "--sort=-v:refname"}
	if got := fake.Calls()[0].Args; !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
}

func TestLatestTagEmpty(t *testing.T) {
	fake := &runnertest.Fake{}
	fake.On("git -C "+testDir+" tag --list", runner.Result{}, nil)

	tag, err := New(fake).LatestTag(context.Background(), testDir)
	if err != nil || tag != "" {
		t.Fatalf("tag = %q err = %v", tag, err)
	}
}

func TestRevParseKeepsGitStderr(t *testing.T) {
	fake := &runnertest.Fake{}
	fake.On("git -C "+testDir+" rev-parse --verify --end-of-options origin/main", runner.Result{Stderr: "unknown revision\n"}, errors.New("exit status 128"))

	_, err := New(fake).RevParse(context.Background(), testDir, "origin/main")
	if err == nil || err.Error() != "unknown revision" {
		t.Fatalf("err = %v", err)
	}
}

func TestIsAncestorExitCodes(t *testing.T) {
	cases := []struct {
		name    string
		result  runner.Result
		err     error
		want    bool
		wantErr bool
	}{
		{name: "ancestor", result: runner.Result{}, err: nil, want: true},
		{name: "not an ancestor is false not an error", result: runner.Result{ExitCode: 1}, err: errors.New("exit 1"), want: false},
		{name: "other failure is an error", result: runner.Result{ExitCode: 128, Stderr: "fatal: bad object\n"}, err: errors.New("exit 128"), wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &runnertest.Fake{}
			fake.On("git -C "+testDir+" merge-base --is-ancestor -- v1.2.3 origin/release", tc.result, tc.err)
			got, err := New(fake).IsAncestor(context.Background(), testDir, "v1.2.3", "origin/release")
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("IsAncestor = %v, %v; want %v, nil", got, err, tc.want)
			}
		})
	}
}

func TestRemoteTagExistsReadsOrigin(t *testing.T) {
	fake := &runnertest.Fake{}
	fake.On("git -C "+testDir+" ls-remote --tags -- origin refs/tags/v1.2.3", runner.Result{Stdout: "abc\trefs/tags/v1.2.3\n"}, nil)
	fake.On("git -C "+testDir+" ls-remote --tags -- origin refs/tags/v9.9.9", runner.Result{}, nil)
	g := New(fake)

	if ok, err := g.RemoteTagExists(context.Background(), testDir, "v1.2.3"); err != nil || !ok {
		t.Fatalf("v1.2.3 exists = %v, %v", ok, err)
	}
	if ok, err := g.RemoteTagExists(context.Background(), testDir, "v9.9.9"); err != nil || ok {
		t.Fatalf("v9.9.9 exists = %v, %v", ok, err)
	}
}

func TestFetchQuietOrigin(t *testing.T) {
	fake := &runnertest.Fake{}
	fake.On("git -C "+testDir+" fetch --quiet -- origin +refs/heads/release:refs/remotes/origin/release", runner.Result{}, nil)

	if err := New(fake).Fetch(context.Background(), testDir, "+refs/heads/release:refs/remotes/origin/release"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	want := []string{"-C", testDir, "fetch", "--quiet", "--", "origin", "+refs/heads/release:refs/remotes/origin/release"}
	if got := fake.Calls()[0].Args; !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
}

func TestRejectsLeadingDashRefs(t *testing.T) {
	fake := &runnertest.Fake{}
	g := New(fake)
	if _, err := g.RevParse(context.Background(), testDir, "--all"); err == nil {
		t.Fatal("RevParse accepted leading '-' ref")
	}
	if _, err := g.RemoteTagExists(context.Background(), testDir, "--upload-pack=evil"); err == nil {
		t.Fatal("RemoteTagExists accepted leading '-' tag")
	}
	if err := g.Fetch(context.Background(), testDir, "--upload-pack=evil"); err == nil {
		t.Fatal("Fetch accepted leading '-' refspec")
	}
	if _, err := g.IsAncestor(context.Background(), testDir, "--all", "main"); err == nil {
		t.Fatal("IsAncestor accepted leading '-' ancestor")
	}
	if _, err := g.IsAncestor(context.Background(), testDir, "v1.0.0", "--all"); err == nil {
		t.Fatal("IsAncestor accepted leading '-' descendant")
	}
	if len(fake.Calls()) != 0 {
		t.Fatalf("runner was invoked on invalid ref: %+v", fake.Calls())
	}
}
