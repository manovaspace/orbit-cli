package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
