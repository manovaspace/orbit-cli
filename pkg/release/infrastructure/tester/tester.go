// Package tester runs a repository's own test command with the release-tier
// environment through a runner.Runner.
package tester

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/release/application"
	releasedomain "github.com/manovaspace/orbit-cli/pkg/release/domain"
	"github.com/manovaspace/orbit-cli/pkg/runner"
)

// Tester detects and runs the repository's test command. The test command
// needs a per-run environment, so it uses runner.Exec directly; gh, git and
// psql still go through the injected runner.Runner.
type Tester struct {
	Files application.Files
	Out   io.Writer
}

// New builds a Tester.
func New(files application.Files) *Tester { return &Tester{Files: files} }

// Run executes the repository's test command with env. Output is redacted
// before it reaches Out.
func (t *Tester) Run(ctx context.Context, dir string, env map[string]string) error {
	name, args, err := t.command(dir)
	if err != nil {
		return err
	}
	exe := runner.Exec{Env: mergeEnv(env)}
	res, runErr := exe.Run(ctx, dir, name, args...)
	t.write(res.Stdout, env)
	t.write(res.Stderr, env)
	if runErr != nil {
		return clierr.Wrap(runErr, clierr.Failed("test command failed"))
	}
	return nil
}

func (t *Tester) command(dir string) (string, []string, error) {
	if t.Files.Exists(filepath.Join(dir, "go.mod")) {
		return "go", []string{"test", "-race", "-count=1", "./..."}, nil
	}
	pkgPath := filepath.Join(dir, "package.json")
	if t.Files.Exists(pkgPath) {
		data, err := t.Files.ReadFile(pkgPath)
		if err != nil {
			return "", nil, clierr.Unverified(fmt.Sprintf("read package.json: %v", err))
		}
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			return "", nil, clierr.Unverified(fmt.Sprintf("invalid package.json: %v", err))
		}
		if strings.TrimSpace(pkg.Scripts["test"]) != "" {
			return "bun", []string{"run", "test"}, nil
		}
		return "bun", []string{"test"}, nil
	}
	return "", nil, clierr.Unverified("no test command found; expected go.mod or package.json")
}

func (t *Tester) write(text string, env map[string]string) {
	if t.Out == nil || strings.TrimSpace(text) == "" {
		return
	}
	redacted := releasedomain.Redact(text, secretValues(env))
	for _, value := range env {
		if parsed, err := url.Parse(strings.TrimSpace(value)); err == nil && parsed.User != nil {
			if password, ok := parsed.User.Password(); ok && password != "" {
				redacted = strings.ReplaceAll(redacted, ":"+password+"@", ":<redacted>@")
			}
		}
	}
	_, _ = t.Out.Write([]byte(redacted))
}

func mergeEnv(overrides map[string]string) []string {
	merged := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			merged[key] = value
		}
	}
	for key, value := range overrides {
		merged[key] = value
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+merged[key])
	}
	return out
}

func secretValues(env map[string]string) []string {
	var secrets []string
	for key, value := range env {
		upper := strings.ToUpper(key)
		if !strings.Contains(upper, "URL") && !strings.Contains(upper, "PASSWORD") &&
			!strings.Contains(upper, "SECRET") && !strings.Contains(upper, "TOKEN") {
			continue
		}
		secrets = append(secrets, value)
	}
	return secrets
}
