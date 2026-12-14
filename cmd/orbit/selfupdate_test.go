package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	updaterdomain "github.com/manovaspace/orbit-cli/pkg/updater/domain"
)

func TestSelfUpdateHelp(t *testing.T) {
	buf := new(bytes.Buffer)
	rootCmd := newRootCmdForTest(t)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"self-update", "--help"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("self-update --help failed: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "Orbit CLI") && !strings.Contains(output, "self-update") {
		t.Errorf("expected help description in output, got: %s", output)
	}
}

func TestSubcommandRegistration(t *testing.T) {
	rootCmd := newRootCmdForTest(t)
	registered := make(map[string]bool)
	for _, c := range rootCmd.Commands() {
		registered[c.Name()] = true
	}

	expectedCmds := []string{
		"init",
		"doctor",
		"status",
		"sync",
		"env",
		"port",
		"migrate",
		"update",
		"dev",
		"self-update",
		"version",
		"admin",
		"config",
	}

	for _, name := range expectedCmds {
		if !registered[name] {
			t.Errorf("expected subcommand %q to be registered in root command", name)
		}
	}

	if registered["serve"] {
		t.Errorf("expected subcommand 'serve' NOT to be registered in root command")
	}
}

func TestSelfUpdateJSONEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": version,
			"body":     "Orbit release notes",
		})
	}))
	defer srv.Close()

	t.Setenv("ORBIT_RELEASE_API_URL", srv.URL)

	buf := new(bytes.Buffer)
	rootCmd := newRootCmdForTest(t)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"self-update", "--check", "--json"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("self-update --check --json failed: %v", err)
	}

	data := envelopeData(t, requireEnvelope(t, buf))
	if data["upToDate"] != true {
		t.Errorf("upToDate = %v", data["upToDate"])
	}
}

func TestSelfUpdateCheckUpToDate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": version,
			"body":     "Orbit release notes",
		})
	}))
	defer srv.Close()

	t.Setenv("ORBIT_RELEASE_API_URL", srv.URL)

	buf := new(bytes.Buffer)
	rootCmd := newRootCmdForTest(t)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"self-update", "--check"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("self-update --check failed: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "Orbit CLI Self-Update") {
		t.Errorf("expected title in output, got: %s", output)
	}
	if !strings.Contains(output, "already up to date") {
		t.Errorf("expected 'already up to date' message, got: %s", output)
	}
}

type spySelfUpdateUpdater struct {
	updateCalls int
}

func (s *spySelfUpdateUpdater) Check(_ context.Context, currentVersion, _, _ string) (*updaterdomain.UpdateCheckResult, error) {
	return &updaterdomain.UpdateCheckResult{
		CurrentVersion: currentVersion,
		LatestVersion:  "99.0.0",
		HasUpdate:      true,
	}, nil
}

func (s *spySelfUpdateUpdater) CheckCached(ctx context.Context, currentVersion, _ string, _ time.Duration, apiURL, repoSlug string) (*updaterdomain.UpdateCheckResult, error) {
	return s.Check(ctx, currentVersion, apiURL, repoSlug)
}

func (s *spySelfUpdateUpdater) SelfUpdate(context.Context, string, string) error {
	s.updateCalls++
	return nil
}

func TestSelfUpdateJSONDoesNotAutoApprove(t *testing.T) {
	spy := &spySelfUpdateUpdater{}
	orig := releaseUpdater
	releaseUpdater = spy
	t.Cleanup(func() { releaseUpdater = orig })

	buf := new(bytes.Buffer)
	rootCmd := newRootCmdForTest(t)
	rootCmd.SetIn(strings.NewReader(""))
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"self-update", "--json"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("self-update --json failed: %v", err)
	}
	if spy.updateCalls != 0 {
		t.Fatalf("SelfUpdate was called %d times without --yes, want 0", spy.updateCalls)
	}

	data := envelopeData(t, requireEnvelope(t, buf))
	if data["cancelled"] != true || data["updated"] != false {
		t.Errorf("unexpected envelope data: %+v", data)
	}
}

func TestSelfUpdateEOFDoesNotAutoApprove(t *testing.T) {
	spy := &spySelfUpdateUpdater{}
	orig := releaseUpdater
	releaseUpdater = spy
	t.Cleanup(func() { releaseUpdater = orig })

	buf := new(bytes.Buffer)
	rootCmd := newRootCmdForTest(t)
	rootCmd.SetIn(strings.NewReader(""))
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"self-update"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("self-update failed: %v", err)
	}
	if spy.updateCalls != 0 {
		t.Fatalf("SelfUpdate was called %d times on stdin EOF, want 0", spy.updateCalls)
	}
	if !strings.Contains(buf.String(), "Update cancelled") {
		t.Errorf("expected Update cancelled in output, got: %s", buf.String())
	}
}
