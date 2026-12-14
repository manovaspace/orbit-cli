package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/audit"
	"github.com/manovaspace/orbit-cli/pkg/audit/application"
	auditdomain "github.com/manovaspace/orbit-cli/pkg/audit/domain"
	"github.com/manovaspace/orbit-cli/pkg/output"
	"github.com/manovaspace/orbit-cli/pkg/render"
)

// auditFixtureRoot locates the audit package workspace fixture.
func auditFixtureRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "pkg", "audit", "testdata", "workspace"))
	if err != nil {
		t.Fatalf("fixture root: %v", err)
	}
	return root
}

// staticAuditWorkspace pins the repo list so command tests are deterministic.
type staticAuditWorkspace []application.Repo

func (w staticAuditWorkspace) Repos(string, string) ([]application.Repo, error) { return w, nil }

// quietVCS reports no origin tracking ref so clone checks stay silent.
type quietVCS struct{}

func (quietVCS) Head(string, string) (string, string, error) { return "", "", nil }

// stubAuditService replaces the wiring for one command test run.
func stubAuditService(t *testing.T, repos []application.Repo) {
	t.Helper()
	stubAuditServiceAt(t, auditFixtureRoot(t), repos)
}

// stubAuditServiceAt replaces the wiring and pins the workspace root.
func stubAuditServiceAt(t *testing.T, root string, repos []application.Repo) {
	t.Helper()
	previousService, previousPaths := auditNewService, auditWorkspacePaths
	t.Cleanup(func() { auditNewService, auditWorkspacePaths = previousService, previousPaths })

	auditWorkspacePaths = func() (string, string) { return root, filepath.Join(root, "workspace.yaml") }
	auditNewService = func(root, manifestPath string) *application.Service {
		service := audit.NewService(root, manifestPath)
		service.Workspace = staticAuditWorkspace(repos)
		service.VCS = quietVCS{}
		return service
	}
}

func executeAudit(t *testing.T, args ...string) (*bytes.Buffer, error) {
	t.Helper()
	cmd := newAuditCmd()
	out := new(bytes.Buffer)
	cmd.SetOut(out)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(args)
	return out, cmd.Execute()
}

func TestCleanExitsZero(t *testing.T) {
	root := auditFixtureRoot(t)
	stubAuditService(t, []application.Repo{{
		Name: "clean", Path: "orbit/clean", Dir: filepath.Join(root, "orbit", "clean"), DefaultBranch: "main",
	}})

	out, err := executeAudit(t, "versions")
	if err != nil {
		t.Fatalf("audit versions on a clean workspace: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("clean run printed %d lines, want only the summary:\n%s", len(lines), out)
	}
	if !strings.Contains(lines[0], "summary: 0 findings") {
		t.Errorf("summary = %q", lines[0])
	}
}

func TestJSONSchemaVersion(t *testing.T) {
	root := auditFixtureRoot(t)
	stubAuditService(t, []application.Repo{{
		Name: "clean", Path: "orbit/clean", Dir: filepath.Join(root, "orbit", "clean"), DefaultBranch: "main",
	}})

	out, err := executeAudit(t, "versions", "--json")
	if err != nil {
		t.Fatalf("audit versions --json: %v\n%s", err, out)
	}
	var envelope output.Envelope
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v\n%s", err, out)
	}
	if envelope.SchemaVersion != 2 {
		t.Fatalf("schemaVersion = %d, want 2", envelope.SchemaVersion)
	}
	if !envelope.OK {
		t.Fatalf("envelope = %+v", envelope)
	}
	data, err := json.Marshal(envelope.Data)
	if err != nil {
		t.Fatalf("re-encode data: %v", err)
	}
	var report audit.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, data)
	}
	if report.SchemaVersion != 1 {
		t.Errorf("report schemaVersion = %d, want 1", report.SchemaVersion)
	}
}

func TestAuditFindingsExitOne(t *testing.T) {
	stubAuditService(t, nil)
	auditNewService = func(root, manifestPath string) *application.Service {
		service := audit.NewService(root, manifestPath)
		service.VCS = quietVCS{}
		return service
	}

	out, err := executeAudit(t, "versions")
	if err == nil {
		t.Fatalf("drifting fixture exited 0:\n%s", out)
	}
	if got := exitCodeFor(err); got != 1 {
		t.Errorf("exit code = %d, want 1\n%s", got, out)
	}
}

func TestAuditUpstreamWithoutRemoteExitsTwo(t *testing.T) {
	stubAuditService(t, nil)

	out, err := executeAudit(t, "upstream")
	if err == nil {
		t.Fatalf("upstream without --remote exited 0:\n%s", out)
	}
	if got := exitCodeFor(err); got != 2 {
		t.Errorf("exit code = %d, want 2\n%s", got, out)
	}
	if !strings.Contains(out.String(), "remote checks need --remote") {
		t.Errorf("output does not carry the named reason:\n%s", out)
	}
}

func TestAuditMergesRejectsNonPositiveDays(t *testing.T) {
	stubAuditService(t, nil)

	_, err := executeAudit(t, "merges", "--days", "0")
	if err == nil {
		t.Fatal("merges --days 0 exited 0")
	}
	if got := exitCodeFor(err); got != 3 {
		t.Errorf("exit code = %d, want 3", got)
	}
}

func TestAuditJSONFindingsCarryData(t *testing.T) {
	root := auditFixtureRoot(t)
	stubAuditService(t, []application.Repo{{
		Name: "go-drift", Path: "orbit/go-drift", Dir: filepath.Join(root, "orbit", "go-drift"), DefaultBranch: "main",
	}})

	out, err := executeAudit(t, "versions", "--json")
	if err == nil {
		t.Fatalf("drifting fixture exited 0")
	}
	if got := exitCodeFor(err); got != 1 {
		t.Errorf("exit code = %d, want 1", got)
	}
	var envelope output.Envelope
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v\n%s", err, out)
	}
	if envelope.OK || envelope.SchemaVersion != 2 || envelope.Data == nil {
		t.Fatalf("failure envelope = %+v", envelope)
	}
}

// acceptedWorkspace writes a minimal accepted-unverified file under root.
func acceptedWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "handbook", "agents", "workspace", "audit-accepted.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create accepted dir: %v", err)
	}
	content := `accepted:
  - check: versions
    match: versions.env
    reason: pins absent on this host
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write accepted file: %v", err)
	}
	return root
}

func TestAuditAcceptedUnverifiedRendersAndExitsZero(t *testing.T) {
	stubAuditServiceAt(t, acceptedWorkspace(t), nil)

	out, err := executeAudit(t, "versions")
	if err != nil {
		t.Fatalf("accepted unverified exited with %v:\n%s", err, out)
	}
	text := out.String()
	if !strings.Contains(text, "ACCEPTED ") || !strings.Contains(text, "(pins absent on this host)") {
		t.Errorf("accepted line missing:\n%s", text)
	}
	if strings.Contains(text, "UNVERIFIED ") {
		t.Errorf("accepted item still printed as unverified:\n%s", text)
	}
	if !strings.Contains(text, "1 accepted") {
		t.Errorf("summary does not count accepted items:\n%s", text)
	}
}

func TestAuditAcceptedJSONCarriesItems(t *testing.T) {
	stubAuditServiceAt(t, acceptedWorkspace(t), nil)

	out, err := executeAudit(t, "versions", "--json")
	if err != nil {
		t.Fatalf("accepted unverified exited with %v:\n%s", err, out)
	}
	var envelope output.Envelope
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v\n%s", err, out)
	}
	if !envelope.OK {
		t.Fatalf("envelope = %+v", envelope)
	}
	data, err := json.Marshal(envelope.Data)
	if err != nil {
		t.Fatalf("re-encode data: %v", err)
	}
	var report audit.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, data)
	}
	if len(report.Accepted) != 1 || report.Accepted[0].Check != "versions" {
		t.Errorf("accepted = %+v, want the versions entry", report.Accepted)
	}
	if len(report.Unverified) != 0 {
		t.Errorf("unverified = %+v, want none", report.Unverified)
	}
}

// TestRenderAuditReportPlainFormat pins the plain audit text format. Audit
// output is grepped by scripts and CI logs, so the line shapes are a
// contract: severity and id first, then subject, actual, expected and fix.
func TestRenderAuditReportPlainFormat(t *testing.T) {
	result := audit.Result{Report: auditdomain.NewReport(), Detail: "2 repos"}
	result.Findings = []auditdomain.Finding{
		{ID: "versions.go", Severity: auditdomain.SeverityError, Subject: "orbit/x", Actual: "go 1.27.4", Expected: "go 1.27.5", Fix: "o sync"},
		{ID: "ports.free", Severity: auditdomain.SeverityWarn, Subject: "10000"},
	}
	result.Accepted = []auditdomain.Accepted{
		{Check: "versions", Message: "versions pin absent", Reason: "pins absent on this host"},
	}
	result.Unverified = []string{"network probe skipped"}

	var buf bytes.Buffer
	p := render.NewPrinter(&buf)
	renderAuditReport(p, result)
	if err := p.Err(); err != nil {
		t.Fatalf("render err: %v", err)
	}

	want := "ERROR versions.go  orbit/x  actual go 1.27.4  expected go 1.27.5  fix: o sync\n" +
		"WARN  ports.free  10000\n" +
		"ACCEPTED versions pin absent (pins absent on this host)\n" +
		"UNVERIFIED network probe skipped\n" +
		"summary: 2 findings (1 errors, 1 warnings), 1 unverified, 1 accepted — 2 repos\n"
	if buf.String() != want {
		t.Errorf("audit text =\n%q\nwant\n%q", buf.String(), want)
	}
}
