package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	invitedomain "github.com/manovaspace/orbit-cli/pkg/invite/domain"
	staffapp "github.com/manovaspace/orbit-cli/pkg/staff/application"
	staffdomain "github.com/manovaspace/orbit-cli/pkg/staff/domain"
)

func TestStaffOwnerGuard_Unverified(t *testing.T) {
	tempDir := t.TempDir()
	unverifiedOwnerPath := filepath.Join(tempDir, "nonexistent-owner.json")

	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "list",
		"--owner-store", unverifiedOwnerPath,
		"--server", "http://127.0.0.1:9",
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when owner is unverified")
	}
	if !strings.Contains(err.Error(), staffapp.UnverifiedOwner) {
		t.Fatalf("expected error %q, got %q", staffapp.UnverifiedOwner, err.Error())
	}
}

func TestStaffCmdRegistered(t *testing.T) {
	cmd := newRootCmdForTest(t)
	found := false
	for _, c := range cmd.Commands() {
		if c.Name() == "staff" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("staff command not registered")
	}
}

func TestPrintStaffCreateIncludesProfileNames(t *testing.T) {
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)

	printStaffCreate(cmd.OutOrStdout(), &staffdomain.CreateResult{Member: staffdomain.Member{
		UID:       "alirezaopmc",
		FirstName: "Alireza",
		LastName:  "J",
	}})

	got := stripANSI(buf.String())
	for _, want := range []string{"uid    alirezaopmc", "first  Alireza", "last   J"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
}

func TestStaffRecreateRegistered(t *testing.T) {
	staff := newStaffCmd()
	found := false
	for _, c := range staff.Commands() {
		if c.Name() == "recreate" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("recreate command not registered")
	}
}

func TestStaffRecreateRefusesWithoutDeleting(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "recreate",
		"--uid", "sara",
		"--forward", "sara@gmail.com",
		"--server", srv.URL,
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "staff recreate is disabled") {
		t.Fatalf("expected safe refusal, got err=%v output=%s", err, buf.String())
	}
	for _, step := range []string{
		"Before deleting any LLDAP identity, deploy /opt/orbit-infra/scripts/remove-keycloak-staff-user.py",
		"require its --preflight check for this UID to succeed",
		"stop if it is unavailable or preflight fails",
		"staff lifecycle guide",
		"reviewed dry run, confirmed Keycloak cleanup",
		"staff creation only after cleanup succeeds",
		"No identity was changed",
	} {
		if !strings.Contains(err.Error(), step) {
			t.Errorf("cleanup prerequisite missing %q: %v", step, err)
		}
	}
	if strings.Contains(err.Error(), "o staff delete sara") || strings.Contains(err.Error(), "--execute --confirm") {
		t.Fatalf("refusal should not offer commands that could start a half-reset: %v", err)
	}
	if called {
		t.Fatal("disabled recreate called the staff API")
	}
}

func TestStaffRecreateRejectsUnsafeUIDInInstructions(t *testing.T) {
	cmd := newRootCmdForTest(t)
	cmd.SetArgs([]string{"staff", "recreate", "--uid", "sara;echo unsafe"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "provide a valid --uid") {
		t.Fatalf("expected invalid UID refusal, got %v", err)
	}
	if strings.Contains(err.Error(), "echo unsafe") {
		t.Fatalf("untrusted UID echoed in command instructions: %v", err)
	}
}

func TestStaffRecreateAcceptsStaffUIDSyntaxForGuidance(t *testing.T) {
	for _, uid := range []string{"a", "a.b", "a_b", "a-" + strings.Repeat("b", 40)} {
		t.Run(uid, func(t *testing.T) {
			cmd := newRootCmdForTest(t)
			cmd.SetArgs([]string{"staff", "recreate", "--uid", uid})
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "staff recreate is disabled for "+uid) {
				t.Fatalf("valid staff UID should receive safe reset guidance, got %v", err)
			}
		})
	}
}

func TestStaffResetPasswordLDAP(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/staff/sara/reset-password" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ldap_password": "rotated-password",
			"warning":       "password rotated, but Telegram delivery failed; use the returned password securely",
		})
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "reset-password", "sara",
		"--ldap",
		"--owner-store", storePath,
		"--server", srv.URL,
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("reset-password: %v\n%s", err, buf.String())
	}
	if !strings.Contains(string(gotBody), `"ldap"`) || strings.Contains(string(gotBody), `"totp"`) {
		t.Fatalf("body = %s", gotBody)
	}
	got := stripANSI(buf.String())
	if !strings.Contains(got, "shared rotated-password") {
		t.Fatalf("output = %q", got)
	}
	if !strings.Contains(got, "password rotated, but Telegram delivery failed") {
		t.Fatalf("missing delivery warning: %q", got)
	}
}

func TestStaffDelete_MissingReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v1/staff/clitest" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "delete", "clitest",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error deleting missing staff member, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected 'not found' in error, got: %v", err)
	}
	if strings.Contains(buf.String(), "deleted clitest") {
		t.Fatalf("must not print 'deleted clitest' on failure: %s", buf.String())
	}
}

func TestStaffDelete_Success(t *testing.T) {
	deleted := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v1/staff/clitest0830" {
			deleted = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "delete", "clitest0830",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !deleted {
		t.Fatal("expected delete handler called")
	}
	if !strings.Contains(buf.String(), "deleted clitest0830") {
		t.Fatalf("expected 'deleted clitest0830', got: %s", buf.String())
	}
}

func TestStaffDisable_MissingReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/staff/missing/disable" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "disable", "missing",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error disabling missing staff member, got nil")
	}
	if strings.Contains(buf.String(), "disabled missing") {
		t.Fatalf("must not print 'disabled missing' on failure: %s", buf.String())
	}
}

func TestStaffEnable_MissingReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/staff/missing/enable" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "enable", "missing",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error enabling missing staff member, got nil")
	}
	if strings.Contains(buf.String(), "enabled missing") {
		t.Fatalf("must not print 'enabled missing' on failure: %s", buf.String())
	}
}

func TestStaffGet_MissingReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/staff/missing" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "get", "missing",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error getting missing staff member, got nil")
	}
}

func TestStaffUpdate_MissingReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/staff/missing" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "update", "missing",
		"--name", "Missing User",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error updating missing staff member, got nil")
	}
	if strings.Contains(buf.String(), "updated missing") {
		t.Fatalf("must not print 'updated missing' on failure: %s", buf.String())
	}
}

func TestStaffCreate_InviteWithWebSetupURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/staff" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"uid":              "newuser",
			"display_name":     "New User",
			"personal_forward": "newuser@example.com",
			"ldap_password":    "sso-password",
		})
	}))
	defer srv.Close()

	tempDir := t.TempDir()
	storePath, ownerRec := createTestVerifiedOwnerStore(t, tempDir)
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "create",
		"--uid", "newuser",
		"--name", "New User",
		"--forward", "newuser@example.com",
		"--invite",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("staff create --invite failed: %v\n%s", err, buf.String())
	}

	out := stripANSI(buf.String())
	if !strings.Contains(out, "web setup https://orbit.manova.space/setup?token=orbit-inv.") {
		t.Fatalf("expected web setup URL in output, got:\n%s", out)
	}

	var tokenStr string
	prefix := "web setup https://orbit.manova.space/setup?token="
	for _, line := range strings.Split(out, "\n") {
		if idx := strings.Index(line, prefix); idx >= 0 {
			tokenStr = strings.TrimSpace(line[idx+len(prefix):])
			break
		}
	}
	if tokenStr == "" {
		t.Fatalf("failed to extract token from output:\n%s", out)
	}

	claims, err := invitedomain.ValidateToken(tokenStr, []byte(ownerRec.RootSigningSecret))
	if err != nil {
		t.Fatalf("ValidateToken failed: %v", err)
	}
	if len(claims.Metadata) != 0 {
		t.Fatalf("expected no legacy MFA metadata, got %v", claims.Metadata)
	}
}

func TestStaffCreate_InviteWithNoSend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"uid":              "nosenduser",
			"display_name":     "No Send User",
			"mail":             "nosenduser@manova.space",
			"personal_forward": "nosenduser@example.com",
			"status":           "active",
		})
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "create",
		"--uid", "nosenduser",
		"--name", "No Send User",
		"--forward", "nosenduser@example.com",
		"--invite",
		"--no-send",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("staff create --invite --no-send failed: %v\n%s", err, buf.String())
	}

	out := stripANSI(buf.String())
	if !strings.Contains(out, "web setup https://orbit.manova.space/setup?token=orbit-inv.") {
		t.Fatalf("expected web setup URL in output, got:\n%s", out)
	}
	if strings.Contains(out, "mail      dispatched to") {
		t.Errorf("expected no email dispatch with --no-send, got:\n%s", out)
	}
}

func TestStaffList_TableRendering(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/staff" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"uid":              "sara",
				"display_name":     "Sara Connor",
				"mail":             "sara@manova.space",
				"personal_forward": "sara@gmail.com",
				"status":           "active",
			},
			{
				"uid":              "john",
				"display_name":     "John Doe",
				"mail":             "john@manova.space",
				"personal_forward": "john@example.com",
				"status":           "disabled",
			},
			{
				"uid":              "alex",
				"display_name":     "",
				"mail":             "alex@manova.space",
				"personal_forward": "alex@manova.space",
				"status":           "enabled",
			},
			{
				"uid":              "custom",
				"display_name":     "Custom User",
				"mail":             "custom@manova.space",
				"personal_forward": "custom@test.com",
				"status":           "pending",
			},
		})
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "list",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("staff list failed: %v\n%s", err, buf.String())
	}

	out := buf.String()

	// 1. Check no raw tab characters are present
	if strings.Contains(out, "\t") {
		t.Errorf("expected aligned table without raw tab characters, got: %q", out)
	}

	// 2. Check headers
	for _, header := range []string{"UID", "NAME", "STATUS", "FORWARD EMAIL"} {
		if !strings.Contains(out, header) {
			t.Errorf("expected header %q in output, got:\n%s", header, out)
		}
	}

	// 3. Check divider line
	if !strings.Contains(out, "─") {
		t.Errorf("expected horizontal divider line in table output, got:\n%s", out)
	}

	// 4. Check data rows and status formatting
	if !strings.Contains(out, "sara") || !strings.Contains(out, "Sara Connor") || !strings.Contains(out, "✔ active") || !strings.Contains(out, "sara@gmail.com") {
		t.Errorf("expected sara row with ✔ active, got:\n%s", out)
	}

	if !strings.Contains(out, "john") || !strings.Contains(out, "John Doe") || !strings.Contains(out, "✖ disabled") || !strings.Contains(out, "john@example.com") {
		t.Errorf("expected john row with ✖ disabled, got:\n%s", out)
	}

	if !strings.Contains(out, "alex") || !strings.Contains(out, "-") || !strings.Contains(out, "alex@manova.space") {
		t.Errorf("expected alex row with '-' for empty name, got:\n%s", out)
	}

	if !strings.Contains(out, "custom") || !strings.Contains(out, "Custom User") || !strings.Contains(out, "pending") || !strings.Contains(out, "custom@test.com") {
		t.Errorf("expected custom row with plain status 'pending', got:\n%s", out)
	}
}

func TestStaffList_Empty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{})
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "list",
		"--owner-store", storePath,
		"--server", srv.URL,
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("staff list empty failed: %v\n%s", err, buf.String())
	}

	out := buf.String()
	if strings.Contains(out, "\t") {
		t.Errorf("unexpected tab in output: %q", out)
	}
	if !strings.Contains(out, "UID") || !strings.Contains(out, "NAME") {
		t.Errorf("expected headers in empty list output, got:\n%s", out)
	}
}

func TestStaffList_Pagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"uid": "user1", "display_name": "User One", "mail": "user1@manova.space", "personal_forward": "u1@gmail.com", "status": "active"},
			{"uid": "user2", "display_name": "User Two", "mail": "user2@manova.space", "personal_forward": "u2@gmail.com", "status": "active"},
			{"uid": "user3", "display_name": "User Three", "mail": "user3@manova.space", "personal_forward": "u3@gmail.com", "status": "active"},
		})
	}))
	defer srv.Close()

	storePath, _ := createTestVerifiedOwnerStore(t, t.TempDir())
	buf := new(bytes.Buffer)
	cmd := newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "list",
		"--owner-store", storePath,
		"--server", srv.URL,
		"--page", "1",
		"--limit", "2",
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("staff list pagination failed: %v\n%s", err, buf.String())
	}

	out := buf.String()
	if !strings.Contains(out, "user1") || !strings.Contains(out, "user2") {
		t.Errorf("expected user1 and user2 on page 1, got:\n%s", out)
	}
	if strings.Contains(out, "user3") {
		t.Errorf("expected user3 NOT to be on page 1, got:\n%s", out)
	}
	if !strings.Contains(out, "Showing 1-2 of 3 rows (Page 1/2)") {
		t.Errorf("expected pagination footer, got:\n%s", out)
	}

	buf.Reset()
	cmd = newRootCmdForTest(t)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs([]string{
		"staff", "list",
		"--owner-store", storePath,
		"--server", srv.URL,
		"--page", "2",
		"--limit", "2",
		"--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("staff list JSON pagination failed: %v\n%s", err, buf.String())
	}
	env := decodeEnvelope(t, buf.String())
	var page struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
		Page  int              `json:"page"`
		Limit int              `json:"limit"`
	}
	if err := json.Unmarshal(env.Data, &page); err != nil {
		t.Fatalf("decode staff page: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0]["uid"] != "user3" || page.Total != 3 || page.Page != 2 || page.Limit != 2 {
		t.Errorf("page = %+v, want user3 alone on page 2 of 3 with limit 2", page)
	}
}
