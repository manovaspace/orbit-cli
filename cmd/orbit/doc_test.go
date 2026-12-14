package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra/doc"
)

func TestDocManDefaultDateMatchesCheckedInPublicationDate(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "")
	t.Setenv("ORBIT_SKIP_HOSTGATE", "1")
	dir := t.TempDir()
	cmd := newRootCmd()
	cmd.SetOut(io.Discard)
	cmd.SetArgs([]string{"doc", "-f", "man", "-o", dir})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	generated, err := os.ReadFile(filepath.Join(dir, "orbit-version.1"))
	if err != nil {
		t.Fatal(err)
	}
	checkedIn, err := os.ReadFile(filepath.Join("..", "..", "docs", "cli", "man", "orbit-version.1"))
	if err != nil {
		t.Fatal(err)
	}
	generatedHeader := strings.Split(string(generated), "\n")[1]
	checkedInHeader := strings.Split(string(checkedIn), "\n")[1]
	if generatedHeader != checkedInHeader {
		t.Fatalf("man header changes with wall clock: got %q, want %q", generatedHeader, checkedInHeader)
	}
}

func TestGeneratedManPagesIncludeStaffRecreate(t *testing.T) {
	dir := t.TempDir()
	header := &doc.GenManHeader{
		Title:   "ORBIT",
		Section: "1",
		Source:  "Orbit Developer Platform",
		Manual:  "Orbit Platform Manual",
	}
	if err := doc.GenManTree(newRootCmd(), header, dir); err != nil {
		t.Fatalf("GenManTree: %v", err)
	}
	path := filepath.Join(dir, "orbit-staff-recreate.1")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(body)
	if !strings.Contains(text, "recreate") {
		t.Fatalf("man page missing recreate: %s", text)
	}
	if strings.Contains(text, "--totp") {
		t.Fatalf("staff recreate man page contains retired --totp flag: %s", text)
	}
}

func TestGeneratedMarkdownOmitsStaffResetTOTP(t *testing.T) {
	dir := t.TempDir()
	if err := doc.GenMarkdownTree(newRootCmd(), dir); err != nil {
		t.Fatalf("GenMarkdownTree: %v", err)
	}
	path := filepath.Join(dir, "orbit_staff_reset-password.md")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if strings.Contains(string(body), "--totp") {
		t.Fatalf("staff reset markdown contains retired --totp flag: %s", body)
	}
	if !strings.Contains(string(body), "deprecated alias for the shared LLDAP password") {
		t.Fatalf("staff reset documentation must explain the mailbox alias: %s", body)
	}
}

func TestDocJSONEnvelope(t *testing.T) {
	dir := t.TempDir()
	out := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(out)
	cmd.SetArgs([]string{"doc", "-f", "markdown", "-o", dir, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("doc --json: %v", err)
	}
	data := envelopeData(t, requireEnvelope(t, out))
	if data["format"] != "markdown" || data["outputDir"] != dir {
		t.Errorf("data = %v", data)
	}
}

func TestDocInvalidFormatDoesNotCreateOutputDir(t *testing.T) {
	target := filepath.Join(t.TempDir(), "should-not-exist")
	cmd := newRootCmdForTest(t)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"doc", "-f", "invalid", "-o", target})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected usage error for invalid format")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("output directory %s created before format validation: %v", target, err)
	}
}

func TestDocTreeParity(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "")
	t.Setenv("ORBIT_SKIP_HOSTGATE", "1")
	t.Setenv("HOME", "/home/orbit-test")
	t.Setenv("COLUMNS", "100")
	t.Setenv("NO_COLOR", "1")

	mdDir := t.TempDir()
	if err := doc.GenMarkdownTree(newRootCmd(), mdDir); err != nil {
		t.Fatalf("GenMarkdownTree: %v", err)
	}
	assertDirParity(t, mdDir, filepath.Join("..", "..", "docs", "cli"), map[string]bool{"man": true})

	manDir := t.TempDir()
	publicationDate := time.Date(2026, time.August, 31, 0, 0, 0, 0, time.UTC)
	header := &doc.GenManHeader{
		Title:   "ORBIT",
		Section: "1",
		Source:  "Orbit Developer Platform",
		Manual:  "Orbit Platform Manual",
		Date:    &publicationDate,
	}
	if err := doc.GenManTree(newRootCmd(), header, manDir); err != nil {
		t.Fatalf("GenManTree: %v", err)
	}
	assertDirParity(t, manDir, filepath.Join("..", "..", "docs", "cli", "man"), nil)
}

func assertDirParity(t *testing.T, generatedDir, checkedInDir string, allowedDirs map[string]bool) {
	t.Helper()

	genEntries, err := os.ReadDir(generatedDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", generatedDir, err)
	}
	checkedEntries, err := os.ReadDir(checkedInDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", checkedInDir, err)
	}

	genFiles := make(map[string]struct{}, len(genEntries))
	for _, entry := range genEntries {
		if entry.IsDir() {
			t.Fatalf("unexpected generated directory %s in %s", entry.Name(), generatedDir)
		}
		genFiles[entry.Name()] = struct{}{}
	}

	checkedFiles := make(map[string]struct{}, len(checkedEntries))
	for _, entry := range checkedEntries {
		if entry.IsDir() {
			if allowedDirs[entry.Name()] {
				continue
			}
			t.Fatalf("unexpected directory %s in %s", entry.Name(), checkedInDir)
		}
		name := entry.Name()
		checkedFiles[name] = struct{}{}
		if _, ok := genFiles[name]; !ok {
			t.Errorf("stale or orphaned doc file in %s: %s", checkedInDir, name)
		}
	}

	for name := range genFiles {
		if _, ok := checkedFiles[name]; !ok {
			t.Errorf("missing checked-in doc file in %s: %s", checkedInDir, name)
			continue
		}
		want, err := os.ReadFile(filepath.Join(generatedDir, name))
		if err != nil {
			t.Fatalf("read generated %s: %v", name, err)
		}
		got, err := os.ReadFile(filepath.Join(checkedInDir, name))
		if err != nil {
			t.Fatalf("read checked-in %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("doc file %s/%s is out of sync with generated output (regenerate with `orbit doc`)", checkedInDir, name)
		}
	}
}
