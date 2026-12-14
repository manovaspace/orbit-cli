package application

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/ci/domain"
	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/manifest"
)

type call struct {
	stdin string
	argv  string
}

// fakeCommand records calls and answers from scripted results.
type fakeCommand struct {
	calls   []call
	result  map[string]string
	failure map[string]error
}

func newFakeCommand() *fakeCommand {
	return &fakeCommand{result: map[string]string{}, failure: map[string]error{}}
}

func (f *fakeCommand) Run(_ context.Context, stdin, _ string, name string, args ...string) (string, error) {
	argv := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call{stdin: stdin, argv: argv})
	if err, ok := f.failure[argv]; ok {
		return "", err
	}
	return f.result[argv], nil
}

// fakeFiles is an in-memory secret source.
type fakeFiles struct {
	data  map[string][]byte
	modes map[string]uint32
}

func newFakeFiles() *fakeFiles {
	return &fakeFiles{data: map[string][]byte{}, modes: map[string]uint32{}}
}

func (f *fakeFiles) ReadFile(path string) ([]byte, error) {
	data, ok := f.data[path]
	if !ok {
		return nil, errors.New("no such file: " + path)
	}
	return data, nil
}

func (f *fakeFiles) Perm(path string) (uint32, error) {
	mode, ok := f.modes[path]
	if !ok {
		return 0, errors.New("no such file: " + path)
	}
	return mode, nil
}

func newService(commands *fakeCommand, files *fakeFiles) *Service {
	return &Service{Commands: commands, Files: files, Out: io.Discard}
}

const onlineVPSRunners = `{"total_count":2,"runners":[
	{"name":"gcp-ci-1","status":"online","busy":false,"labels":[{"name":"self-hosted"},{"name":"vps"}]},
	{"name":"gcp-ci-2","status":"offline","busy":false,"labels":[{"name":"self-hosted"},{"name":"vps"}]}
]}`

func TestSetRunnerVPSOrder(t *testing.T) {
	commands := newFakeCommand()
	commands.result["gh api orgs/manovaspace/actions/runners?per_page=100"] = onlineVPSRunners
	if err := newService(commands, newFakeFiles()).SetRunner(context.Background(), domain.ModeVPS, []string{"manovaspace/a", "manovaspace/b"}); err != nil {
		t.Fatalf("SetRunner: %v", err)
	}

	want := []string{
		"gh api orgs/manovaspace/actions/runners?per_page=100",
		"gh variable set CI_RUNNER --body vps -R manovaspace/a",
		"gh variable set CI_RUNNER --body vps -R manovaspace/b",
	}
	if len(commands.calls) != len(want) {
		t.Fatalf("got %d calls, want %d: %+v", len(commands.calls), len(want), commands.calls)
	}
	for i := range want {
		if commands.calls[i].argv != want[i] {
			t.Errorf("call %d = %q, want %q", i, commands.calls[i].argv, want[i])
		}
	}
}

func TestSetRunnerVPSRequiresOnlineLabel(t *testing.T) {
	for name, payload := range map[string]string{
		"no runners":        `{"total_count":0,"runners":[]}`,
		"offline only":      `{"total_count":1,"runners":[{"name":"gcp-ci-1","status":"offline","labels":[{"name":"vps"}]}]}`,
		"missing the label": `{"total_count":1,"runners":[{"name":"other","status":"online","labels":[{"name":"self-hosted"}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			commands := newFakeCommand()
			commands.result["gh api orgs/manovaspace/actions/runners?per_page=100"] = payload
			err := newService(commands, newFakeFiles()).SetRunner(context.Background(), domain.ModeVPS, []string{"manovaspace/a"})
			if err == nil {
				t.Fatal("vps mode must fail without an online runner carrying the label")
			}
			for _, c := range commands.calls {
				if strings.HasPrefix(c.argv, "gh variable set") {
					t.Fatalf("pinned CI_RUNNER despite no usable runner: %q", c.argv)
				}
			}
		})
	}
}

func TestSetRunnerVPSRejectsMixedOrganizations(t *testing.T) {
	err := newService(newFakeCommand(), newFakeFiles()).SetRunner(context.Background(), domain.ModeVPS, []string{"manovaspace/a", "other/b"})
	if err == nil {
		t.Fatal("mixed owners must fail")
	}
	if got := clierr.ExitCode(err); got != clierr.ExitUsage {
		t.Errorf("exit = %d, want usage", got)
	}
}

func TestSetRunnerVPSWithNoReposMakesNoCalls(t *testing.T) {
	commands := newFakeCommand()
	if err := newService(commands, newFakeFiles()).SetRunner(context.Background(), domain.ModeVPS, nil); err != nil {
		t.Fatalf("SetRunner: %v", err)
	}
	if len(commands.calls) != 0 {
		t.Fatalf("calls = %+v, want none", commands.calls)
	}
}
func TestSetRunnerGithubOnlyDeletesVariables(t *testing.T) {
	commands := newFakeCommand()
	commands.failure["gh variable delete CI_RUNNER -R manovaspace/b"] = errors.New("variable not found")
	commands.failure["gh variable delete CI_RUNNER -R manovaspace/c"] = errors.New("failed to delete variable CI_RUNNER: HTTP 404")

	if err := newService(commands, newFakeFiles()).SetRunner(context.Background(), domain.ModeGitHub, []string{"manovaspace/a", "manovaspace/b", "manovaspace/c"}); err != nil {
		t.Fatalf("SetRunner: %v", err)
	}
	if last := commands.calls[len(commands.calls)-1].argv; last != "gh variable delete CI_RUNNER -R manovaspace/c" {
		t.Errorf("last call = %q, want the final delete", last)
	}
	for _, c := range commands.calls {
		if !strings.HasPrefix(c.argv, "gh variable delete") {
			t.Errorf("github mode must not touch the runner host: %q", c.argv)
		}
	}
}

func TestSetRunnerRejectsUnknownMode(t *testing.T) {
	err := newService(newFakeCommand(), newFakeFiles()).SetRunner(context.Background(), domain.RunnerMode("carrier-pigeon"), nil)
	if err == nil {
		t.Fatal("unknown mode must fail")
	}
	if got := clierr.ExitCode(err); got != clierr.ExitUsage {
		t.Errorf("exit = %d, want usage", got)
	}
}

func TestPrivateReposFiltersPublic(t *testing.T) {
	commands := newFakeCommand()
	commands.result["gh repo view manovaspace/private --json visibility --jq .visibility"] = "PRIVATE"
	commands.result["gh repo view manovaspace/public --json visibility --jq .visibility"] = "PUBLIC"

	repos := []manifest.RepoTarget{
		{Name: "private", RemoteURL: "git@github.com:manovaspace/private.git"},
		{Name: "public", RemoteURL: "https://github.com/manovaspace/public"},
		{Name: "self-hosted", RemoteURL: "git@git.internal.manova.space:manova/toolkit.git"},
	}
	private, err := newService(commands, newFakeFiles()).PrivateRepos(context.Background(), repos)
	if err != nil {
		t.Fatalf("PrivateRepos: %v", err)
	}
	if len(private) != 1 || private[0] != "manovaspace/private" {
		t.Fatalf("private repos = %v, want [manovaspace/private]", private)
	}
}

func TestRunnerStatus(t *testing.T) {
	commands := newFakeCommand()
	commands.result["gh api orgs/manovaspace/actions/runners?per_page=100"] = onlineVPSRunners
	commands.result["gh variable get CI_RUNNER -R manovaspace/a --json value --jq .value"] = "vps\n"
	commands.failure["gh variable get CI_RUNNER -R manovaspace/b --json value --jq .value"] = errors.New("not found")

	status, err := newService(commands, newFakeFiles()).RunnerStatus(context.Background(), []string{"manovaspace/a", "manovaspace/b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Runners) != 2 || status.Runners[0].Name != "gcp-ci-1" {
		t.Fatalf("runners = %+v", status.Runners)
	}
	if status.Runners[0].Status != "online" || !status.Runners[0].HasLabel(domain.RunnerLabelVPS) {
		t.Errorf("first runner = %+v", status.Runners[0])
	}
	if status.Vars["manovaspace/a"] != "vps" {
		t.Errorf("vars = %+v", status.Vars)
	}
	if _, ok := status.Vars["manovaspace/b"]; ok {
		t.Error("unset variable recorded")
	}
}

func TestRunnerStatusSurfacesUnreadablePool(t *testing.T) {
	commands := newFakeCommand()
	commands.failure["gh api orgs/manovaspace/actions/runners?per_page=100"] = errors.New("HTTP 403")

	status, err := newService(commands, newFakeFiles()).RunnerStatus(context.Background(), []string{"manovaspace/a"})
	if err == nil {
		t.Fatal("an unreadable pool must surface the API error")
	}
	if len(status.Runners) != 0 {
		t.Fatalf("runners = %+v", status.Runners)
	}
	for _, c := range commands.calls {
		if strings.HasPrefix(c.argv, "gh variable get") {
			t.Errorf("status read variables after a failed pool listing: %q", c.argv)
		}
	}
}

func TestRunnerStatusSurfacesVariableReadError(t *testing.T) {
	commands := newFakeCommand()
	commands.result["gh api orgs/manovaspace/actions/runners?per_page=100"] = onlineVPSRunners
	commands.failure["gh variable get CI_RUNNER -R manovaspace/a --json value --jq .value"] = errors.New("HTTP 403")

	_, err := newService(commands, newFakeFiles()).RunnerStatus(context.Background(), []string{"manovaspace/a"})
	if err == nil {
		t.Fatal("non-missing variable error must be surfaced")
	}
}

func TestRunnerStatusEmptyReposReturnsCleanStatus(t *testing.T) {
	commands := newFakeCommand()
	status, err := newService(commands, newFakeFiles()).RunnerStatus(context.Background(), nil)
	if err != nil {
		t.Fatalf("RunnerStatus: %v", err)
	}
	if len(status.Runners) != 0 || len(status.Vars) != 0 {
		t.Fatalf("status = %+v, want empty", status)
	}
	if len(commands.calls) != 0 {
		t.Fatalf("calls = %+v, want none", commands.calls)
	}
}

func TestRunnerStatusRejectsMixedOrganizations(t *testing.T) {
	err := func() error {
		_, err := newService(newFakeCommand(), newFakeFiles()).RunnerStatus(context.Background(), []string{"manovaspace/a", "other/b"})
		return err
	}()
	if err == nil {
		t.Fatal("mixed owners must fail")
	}
	if got := clierr.ExitCode(err); got != clierr.ExitUsage {
		t.Errorf("exit = %d, want usage", got)
	}
}

func TestSyncSecretsUsesStdin(t *testing.T) {
	keysDir := t.TempDir()
	files := newFakeFiles()
	keyPath := filepath.Join(keysDir, "orbit-tg")
	files.data[keyPath] = []byte("KEYDATA")
	files.modes[keyPath] = 0o600
	repo := manifest.RepoTarget{
		Name:      "orbit-tg",
		RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
		CISecrets: []string{"NPM_TOKEN", "DEPLOY_SSH_KEY"},
	}
	commands := newFakeCommand()

	count, err := newService(commands, files).SyncSecrets(context.Background(), repo, map[string]string{"NPM_TOKEN": "s3cret"}, keysDir)
	if err != nil {
		t.Fatalf("SyncSecrets: %v", err)
	}
	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}

	wantStdin := map[string]string{
		"gh secret set NPM_TOKEN -R manovaspace/orbit-tg":      "s3cret",
		"gh secret set DEPLOY_SSH_KEY -R manovaspace/orbit-tg": "KEYDATA",
	}
	if len(commands.calls) != len(wantStdin) {
		t.Fatalf("got %d calls, want %d", len(commands.calls), len(wantStdin))
	}
	for _, c := range commands.calls {
		if c.stdin != wantStdin[c.argv] {
			t.Errorf("%q stdin = %q, want %q", c.argv, c.stdin, wantStdin[c.argv])
		}
		if strings.Contains(c.argv, "s3cret") || strings.Contains(c.argv, "KEYDATA") {
			t.Errorf("secret value leaked into argv: %q", c.argv)
		}
	}
}

func TestSyncSecretsMissingValueSetsNothing(t *testing.T) {
	repo := manifest.RepoTarget{
		Name:      "orbit-tg",
		RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
		CISecrets: []string{"NPM_TOKEN", "MISSING"},
	}
	commands := newFakeCommand()

	_, err := newService(commands, newFakeFiles()).SyncSecrets(context.Background(), repo, map[string]string{"NPM_TOKEN": "s3cret"}, t.TempDir())
	if err == nil {
		t.Fatal("a missing secret must fail")
	}
	if !strings.Contains(err.Error(), "MISSING") {
		t.Errorf("error should name the missing secret: %v", err)
	}
	if len(commands.calls) != 0 {
		t.Errorf("nothing may be set when validation fails: %+v", commands.calls)
	}
}

func TestSyncSelectsRepositoriesAndPrintsSummary(t *testing.T) {
	commands := newFakeCommand()
	repo := manifest.RepoTarget{
		Name:      "orbit-tg",
		RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
		CISecrets: []string{"NPM_TOKEN"},
	}
	out := new(strings.Builder)
	svc := &Service{Commands: commands, Files: newFakeFiles(), Out: out}

	res, err := svc.Sync(context.Background(), []manifest.RepoTarget{repo}, "orbit-tg", map[string]string{"NPM_TOKEN": "s3cret"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Repositories) != 1 || res.Repositories[0].Secrets != 1 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(out.String(), "orbit-tg: set 1 secret(s)") {
		t.Errorf("output = %q", out.String())
	}

	_, err = svc.Sync(context.Background(), []manifest.RepoTarget{repo}, "nope", nil, t.TempDir())
	if err == nil {
		t.Fatal("expected a selection error")
	}
	if got := clierr.ExitCode(err); got != clierr.ExitUsage {
		t.Errorf("exit = %d, want usage", got)
	}
}

func TestLoadSourceRejectsWideMode(t *testing.T) {
	path := "/secrets/ci-secrets.env"
	files := newFakeFiles()
	files.data[path] = []byte("NPM_TOKEN=abc\n")
	files.modes[path] = 0o644

	if _, err := newService(newFakeCommand(), files).LoadSource(path); err == nil {
		t.Fatal("0644 source must be refused")
	}

	files.modes[path] = 0o600
	source, err := newService(newFakeCommand(), files).LoadSource(path)
	if err != nil {
		t.Fatalf("LoadSource: %v", err)
	}
	if source["NPM_TOKEN"] != "abc" {
		t.Errorf("NPM_TOKEN = %q, want abc", source["NPM_TOKEN"])
	}
}

func TestSyncSecretsDeployKeyChecks(t *testing.T) {
	t.Run("rejects wide permissions without calling gh", func(t *testing.T) {
		for _, mode := range []uint32{0o644, 0o640, 0o604} {
			keysDir := t.TempDir()
			files := newFakeFiles()
			keyPath := filepath.Join(keysDir, "orbit-tg")
			files.data[keyPath] = []byte("KEYDATA")
			files.modes[keyPath] = mode
			commands := newFakeCommand()
			repo := manifest.RepoTarget{
				Name:      "orbit-tg",
				RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
				CISecrets: []string{"NPM_TOKEN", "DEPLOY_SSH_KEY"},
			}
			_, err := newService(commands, files).SyncSecrets(context.Background(), repo, map[string]string{"NPM_TOKEN": "s3cret"}, keysDir)
			if err == nil {
				t.Fatalf("mode %o deploy key must be rejected", mode)
			}
			if !strings.Contains(err.Error(), "chmod 600") {
				t.Errorf("error should mention chmod 600: %v", err)
			}
			if len(commands.calls) != 0 {
				t.Errorf("gh must not run when deploy key mode is %o: %+v", mode, commands.calls)
			}
		}
	})

	t.Run("rejects empty or whitespace deploy key", func(t *testing.T) {
		for _, content := range []string{"", "   \n\t  "} {
			keysDir := t.TempDir()
			files := newFakeFiles()
			keyPath := filepath.Join(keysDir, "orbit-tg")
			files.data[keyPath] = []byte(content)
			files.modes[keyPath] = 0o600
			commands := newFakeCommand()
			repo := manifest.RepoTarget{
				Name:      "orbit-tg",
				RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
				CISecrets: []string{"DEPLOY_SSH_KEY"},
			}
			_, err := newService(commands, files).SyncSecrets(context.Background(), repo, nil, keysDir)
			if err == nil {
				t.Fatalf("empty deploy key %q must be rejected", content)
			}
			if !strings.Contains(err.Error(), "empty") {
				t.Errorf("error should mention empty key: %v", err)
			}
			if len(commands.calls) != 0 {
				t.Errorf("gh must not run when deploy key is empty: %+v", commands.calls)
			}
		}
	})

	t.Run("rejects traversal and separator repo names", func(t *testing.T) {
		keysDir := t.TempDir()
		for _, name := range []string{"", ".", "..", "../secret", "foo/bar", `foo\bar`, "foo..bar", "/etc/passwd", "bad\x00name"} {
			files := newFakeFiles()
			commands := newFakeCommand()
			repo := manifest.RepoTarget{
				Name:      name,
				RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
				CISecrets: []string{"DEPLOY_SSH_KEY"},
			}
			_, err := newService(commands, files).SyncSecrets(context.Background(), repo, nil, keysDir)
			if err == nil {
				t.Fatalf("repo name %q must be rejected", name)
			}
			if len(commands.calls) != 0 {
				t.Errorf("gh must not run for repo name %q: %+v", name, commands.calls)
			}
		}
	})

	t.Run("rejects empty keysDir", func(t *testing.T) {
		commands := newFakeCommand()
		repo := manifest.RepoTarget{
			Name:      "orbit-tg",
			RemoteURL: "git@github.com:manovaspace/orbit-tg.git",
			CISecrets: []string{"DEPLOY_SSH_KEY"},
		}
		if _, err := newService(commands, newFakeFiles()).SyncSecrets(context.Background(), repo, nil, ""); err == nil {
			t.Fatal("empty keysDir must be rejected")
		}
		if len(commands.calls) != 0 {
			t.Errorf("gh must not run for empty keysDir: %+v", commands.calls)
		}
	})
}
