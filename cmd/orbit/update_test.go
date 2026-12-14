package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	updaterdomain "github.com/manovaspace/orbit-cli/pkg/updater/domain"
)

type fakeUpdateCheckUpdater struct{}

func (fakeUpdateCheckUpdater) Check(_ context.Context, currentVersion, _, _ string) (*updaterdomain.UpdateCheckResult, error) {
	return &updaterdomain.UpdateCheckResult{
		CurrentVersion: currentVersion,
		LatestVersion:  currentVersion,
		HasUpdate:      false,
	}, nil
}

func (f fakeUpdateCheckUpdater) CheckCached(ctx context.Context, currentVersion, _ string, _ time.Duration, apiURL, repoSlug string) (*updaterdomain.UpdateCheckResult, error) {
	return f.Check(ctx, currentVersion, apiURL, repoSlug)
}

func (fakeUpdateCheckUpdater) SelfUpdate(context.Context, string, string) error {
	return nil
}

type failingFetchGit struct{}

func (failingFetchGit) IsWorkTree(context.Context, string) (bool, error) { return true, nil }
func (failingFetchGit) Branch(context.Context, string) (string, error)   { return "main", nil }
func (failingFetchGit) Status(context.Context, string) (string, error)   { return "", nil }
func (failingFetchGit) AheadBehind(context.Context, string) (int, int, error) {
	return 0, 0, nil
}
func (failingFetchGit) Fetch(context.Context, string) error {
	return errors.New("fetch failed")
}
func (failingFetchGit) MergeFFOnly(context.Context, string, string) (string, error) {
	return "", nil
}
func (failingFetchGit) Clone(context.Context, string, string, string) (string, error) {
	return "", nil
}

func TestUpdateFormatVersion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "dev", want: "dev"},
		{in: "", want: "dev"},
		{in: "0.24.2", want: "v0.24.2"},
		{in: "v0.24.2", want: "v0.24.2"},
	}
	for _, tc := range cases {
		if got := formatVersion(tc.in); got != tc.want {
			t.Errorf("formatVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUpdateVersionUpToDateNoDoubleV(t *testing.T) {
	origUpdater := releaseUpdater
	releaseUpdater = fakeUpdateCheckUpdater{}
	t.Cleanup(func() { releaseUpdater = origUpdater })

	origVer := version
	version = "v0.24.2"
	t.Cleanup(func() { version = origVer })

	ws := t.TempDir()
	t.Chdir(ws)

	buf := new(bytes.Buffer)
	rootCmd := newRootCmdForTest(t)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"update", "--skip-sync", "--skip-migrate", "--skip-env"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "vv0.24.2") {
		t.Fatalf("output contains double-v typo: %s", out)
	}
	if !strings.Contains(out, "v0.24.2") {
		t.Errorf("expected v0.24.2 in output: %s", out)
	}
}

func TestUpdateFailsOnSyncParseError(t *testing.T) {
	ws := t.TempDir()
	mustWriteFile(t, filepath.Join(ws, "workspace.yaml"), ":\n  [invalid yaml\n")
	t.Chdir(ws)

	for _, jsonMode := range []bool{false, true} {
		buf := new(bytes.Buffer)
		rootCmd := newRootCmdForTest(t)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		args := []string{"update", "--skip-selfupdate", "--skip-migrate", "--skip-env"}
		if jsonMode {
			args = append(args, "--json")
		}
		rootCmd.SetArgs(args)

		err := rootCmd.Execute()
		if err == nil {
			t.Fatalf("expected error on corrupt workspace.yaml (json=%v)", jsonMode)
		}
		if jsonMode {
			env := decodeEnvelope(t, buf.String())
			if env.OK {
				t.Fatalf("expected ok=false on sync parse error, got ok=true")
			}
			data := decodeRawEnvelopeData(t, env)
			if data["syncError"] == "" || data["syncError"] == nil {
				t.Errorf("expected syncError in data, got %+v", data)
			}
		}
	}
}

func TestUpdateFailsOnSyncRepoFailure(t *testing.T) {
	origGit := workspaceGit
	workspaceGit = failingFetchGit{}
	t.Cleanup(func() { workspaceGit = origGit })

	ws := t.TempDir()
	mustMkdirAll(t, filepath.Join(ws, "apps", "demo"))
	mustWriteFile(t, filepath.Join(ws, "workspace.yaml"), "version: \"1\"\nworkspace: test\ngroups:\n  apps:\n    path: apps\n    repos:\n      demo:\n        url: https://example.com/demo.git\n        default_branch: main\n")
	t.Chdir(ws)

	for _, jsonMode := range []bool{false, true} {
		buf := new(bytes.Buffer)
		rootCmd := newRootCmdForTest(t)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		args := []string{"update", "--skip-selfupdate", "--skip-migrate", "--skip-env"}
		if jsonMode {
			args = append(args, "--json")
		}
		rootCmd.SetArgs(args)

		err := rootCmd.Execute()
		if err == nil {
			t.Fatalf("expected error when repo sync fails (json=%v)", jsonMode)
		}
		if jsonMode {
			env := decodeEnvelope(t, buf.String())
			if env.OK {
				t.Fatalf("expected ok=false when repo sync fails")
			}
			data := decodeRawEnvelopeData(t, env)
			syncMap, ok := data["sync"].(map[string]any)
			if !ok || syncMap["failed"] != float64(1) {
				t.Errorf("expected sync.failed=1, got %+v", data["sync"])
			}
		}
	}
}

func TestUpdateFailsOnMigrationError(t *testing.T) {
	ws := t.TempDir()
	mustWriteFile(t, filepath.Join(ws, "workspace.yaml"), "version: \"1\"\nworkspace: test\n")
	mustMkdirAll(t, filepath.Join(ws, ".orbit"))
	if err := os.WriteFile(filepath.Join(ws, ".orbit", "migrations.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write migrations.json: %v", err)
	}
	t.Chdir(ws)

	for _, jsonMode := range []bool{false, true} {
		buf := new(bytes.Buffer)
		rootCmd := newRootCmdForTest(t)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		args := []string{"update", "--skip-selfupdate", "--skip-sync", "--skip-env"}
		if jsonMode {
			args = append(args, "--json")
		}
		rootCmd.SetArgs(args)

		err := rootCmd.Execute()
		if err == nil {
			t.Fatalf("expected error on migration failure (json=%v)", jsonMode)
		}
		if jsonMode {
			env := decodeEnvelope(t, buf.String())
			if env.OK {
				t.Fatalf("expected ok=false on migration failure")
			}
			data := decodeRawEnvelopeData(t, env)
			if data["migrationError"] == "" || data["migrationError"] == nil {
				t.Errorf("expected migrationError in data, got %+v", data)
			}
		}
	}
}

func TestUpdateFailsOnEnvSchemaLoadAndValidationErrors(t *testing.T) {
	t.Run("schema_load_error", func(t *testing.T) {
		ws := t.TempDir()
		mustWriteFile(t, filepath.Join(ws, "workspace.yaml"), "version: \"1\"\nworkspace: test\n")
		mustWriteFile(t, filepath.Join(ws, ".env.schema.yaml"), ":\n  [broken\n")
		t.Chdir(ws)

		buf := new(bytes.Buffer)
		rootCmd := newRootCmdForTest(t)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"update", "--skip-selfupdate", "--skip-sync", "--skip-migrate"})

		if err := rootCmd.Execute(); err == nil {
			t.Fatalf("expected error on invalid .env.schema.yaml")
		}
		if !strings.Contains(buf.String(), "failed to load schema") {
			t.Errorf("expected failing schema line in text output, got: %s", buf.String())
		}

		buf.Reset()
		rootCmd = newRootCmdForTest(t)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"update", "--skip-selfupdate", "--skip-sync", "--skip-migrate", "--json"})
		if err := rootCmd.Execute(); err == nil {
			t.Fatalf("expected error on invalid .env.schema.yaml (--json)")
		}
		env := decodeEnvelope(t, buf.String())
		if env.OK {
			t.Fatalf("expected ok=false on schema load error")
		}
		data := envelopeData(t, env)
		envMap, ok := data["environment"].(map[string]any)
		if !ok || envMap["validationErrors"] != float64(1) {
			t.Errorf("expected validationErrors=1, got %+v", data["environment"])
		}
	})

	t.Run("env_validation_error", func(t *testing.T) {
		ws := t.TempDir()
		mustWriteFile(t, filepath.Join(ws, "workspace.yaml"), "version: \"1\"\nworkspace: test\n")
		mustWriteFile(t, filepath.Join(ws, ".env.schema.yaml"), "version: 1\nvariables:\n  REQUIRED_KEY:\n    required: true\n")
		mustWriteFile(t, filepath.Join(ws, ".env"), "")
		t.Chdir(ws)

		buf := new(bytes.Buffer)
		rootCmd := newRootCmdForTest(t)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"update", "--skip-selfupdate", "--skip-sync", "--skip-migrate", "--json"})

		if err := rootCmd.Execute(); err == nil {
			t.Fatalf("expected error on env validation failure")
		}
		env := decodeEnvelope(t, buf.String())
		if env.OK {
			t.Fatalf("expected ok=false on env validation failure")
		}
		data := decodeRawEnvelopeData(t, env)
		envMap, ok := data["environment"].(map[string]any)
		if !ok || envMap["validationErrors"].(float64) < 1 {
			t.Errorf("expected validationErrors >= 1, got %+v", data["environment"])
		}
	})
}

func decodeRawEnvelopeData(t *testing.T, env prEnvelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("unmarshal envelope data: %v (raw=%s)", err, string(env.Data))
	}
	return m
}
