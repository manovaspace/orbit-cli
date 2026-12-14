package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/staffhmac"
)

func TestStaffClientCreateSignsHeaders(t *testing.T) {
	secret := "test-hmac-secret-for-staff-client"
	var gotTS int64
	var gotSig string
	var gotBody []byte
	var gotMethod, gotPath string
	var gotIdem string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		if r.URL.RawQuery != "" {
			t.Fatal("query string must be empty")
		}
		gotIdem = r.Header.Get("Idempotency-Key")
		tsHeader := r.Header.Get("X-Orbit-Timestamp")
		gotSig = r.Header.Get("X-Orbit-Signature")
		var err error
		gotTS, err = strconv.ParseInt(tsHeader, 10, 64)
		if err != nil {
			t.Fatalf("bad timestamp: %v", err)
		}
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		want := staffhmac.Sign(secret, gotTS, r.Method, r.URL.Path, gotBody)
		if gotSig != want {
			t.Fatalf("signature mismatch: got %s want %s", gotSig, want)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffCreateResult{
			StaffMember: StaffMember{
				UID:             "sara",
				DisplayName:     "Sara",
				Mail:            "sara@manova.space",
				PersonalForward: "sara@gmail.com",
				Groups:          []string{"dev"},
				Status:          "active",
			},
			LDAPPassword: "ldap-pass",
			Idempotent:   false,
		})
	}))
	defer srv.Close()

	c := NewStaffClient(srv.URL, secret)
	res, err := c.Create(context.Background(), StaffCreateInput{
		UID:             "sara",
		DisplayName:     "Sara",
		PersonalForward: "sara@gmail.com",
		Groups:          []string{"dev"},
		IdempotencyKey:  "idem-1",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/v1/staff" {
		t.Fatalf("got %s %s", gotMethod, gotPath)
	}
	if gotIdem != "idem-1" {
		t.Fatalf("idempotency key: %q", gotIdem)
	}
	if time.Now().Unix()-gotTS > 5 {
		t.Fatalf("timestamp too old: %d", gotTS)
	}
	wantSig := staffhmac.Sign(secret, gotTS, http.MethodPost, "/api/v1/staff", gotBody)
	if gotSig != wantSig {
		t.Fatalf("client signature %s != recomputed %s", gotSig, wantSig)
	}
	if res.UID != "sara" || res.LDAPPassword != "ldap-pass" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestStaffClientResetPasswordTargets(t *testing.T) {
	secret := "test-hmac-secret-for-staff-client"
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/staff/sara/reset-password" {
			t.Fatalf("got %s %s", r.Method, r.URL.Path)
		}
		var err error
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffResetResult{LDAPPassword: "rotated"})
	}))
	defer srv.Close()

	c := NewStaffClient(srv.URL, secret)
	res, err := c.ResetPassword(context.Background(), "sara", true, false)
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	var payload map[string][]string
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload["targets"]) != 1 || payload["targets"][0] != "ldap" {
		t.Fatalf("targets = %v", payload["targets"])
	}
	if res.LDAPPassword != "rotated" {
		t.Fatalf("ldap password = %q", res.LDAPPassword)
	}
}

func TestStaffClientHTMLResponseIsNetworkError(t *testing.T) {
	secret := "test-hmac-secret-for-staff-client"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!doctype html><html><body>login</body></html>")
	}))
	defer srv.Close()

	c := NewStaffClient(srv.URL, secret)
	_, err := c.List(context.Background())
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	var cErr *clierr.Error
	if !errors.As(err, &cErr) {
		t.Fatalf("error is not a *clierr.Error: %v", err)
	}
	if cErr.Code != clierr.CodeNetwork || cErr.Exit != clierr.ExitNetwork {
		t.Errorf("code/exit = %q/%d, want %q/%d", cErr.Code, cErr.Exit, clierr.CodeNetwork, clierr.ExitNetwork)
	}
	if cErr.Message != "staff server returned HTML instead of JSON" {
		t.Errorf("Message = %q", cErr.Message)
	}
	if cErr.Hint != staffHTMLHint {
		t.Errorf("Hint = %q, want %q", cErr.Hint, staffHTMLHint)
	}
}

func TestStaffUpdateInputOmitsEmptyDisplayName(t *testing.T) {
	body, err := json.Marshal(StaffUpdateInput{
		PersonalForward: "sara@proton.me",
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["display_name"]; ok {
		t.Fatalf("display_name must be omitted from forward-only PATCH: %s", body)
	}
	if m["personal_forward"] != "sara@proton.me" {
		t.Fatalf("personal_forward = %v", m["personal_forward"])
	}
}

func TestStaffUpdateInputCarriesProfileNames(t *testing.T) {
	body, err := json.Marshal(StaffUpdateInput{FirstName: "Alireza", LastName: "J"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got["first_name"] != "Alireza" || got["last_name"] != "J" {
		t.Fatalf("request = %s", body)
	}
}

func TestStaffUpdateReturnsServerRecordUnchanged(t *testing.T) {
	secret := "test-hmac-secret-for-staff-client"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/v1/staff/alirezaopmc" {
			t.Fatalf("got %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"uid":"alirezaopmc","display_name":"Alireza J"}`)
	}))
	defer srv.Close()

	c := NewStaffClient(srv.URL, secret)
	member, err := c.Update(context.Background(), "alirezaopmc", StaffUpdateInput{
		FirstName: "Alireza",
		LastName:  "J",
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if member.UID != "alirezaopmc" {
		t.Fatalf("member = %+v", member)
	}
}

func TestStaffClientBaseURLNormalization(t *testing.T) {
	if got := NewStaffClient("staff.example.com", "s").baseURL; got != "https://staff.example.com" {
		t.Fatalf("remote baseURL = %q", got)
	}
	if got := NewStaffClient("localhost:8080/", "s").baseURL; got != "http://localhost:8080" {
		t.Fatalf("loopback baseURL = %q", got)
	}
}

func TestStaffClientRejectsInvalidUIDAndEscapes(t *testing.T) {
	c := NewStaffClient("https://staff.example.com", "secret")
	for _, bad := range []string{"", "   ", "../admin", "a/b", `a\b`, "a?b=1", "a#frag", "a..b", "a\x00b"} {
		if _, err := c.Get(context.Background(), bad); err == nil {
			t.Fatalf("Get(%q) expected error, got nil", bad)
		}
		if _, err := c.Update(context.Background(), bad, StaffUpdateInput{}); err == nil {
			t.Fatalf("Update(%q) expected error, got nil", bad)
		}
		if err := c.Disable(context.Background(), bad); err == nil {
			t.Fatalf("Disable(%q) expected error, got nil", bad)
		}
		if err := c.Enable(context.Background(), bad); err == nil {
			t.Fatalf("Enable(%q) expected error, got nil", bad)
		}
		if err := c.Delete(context.Background(), bad); err == nil {
			t.Fatalf("Delete(%q) expected error, got nil", bad)
		}
		if _, err := c.ResetPassword(context.Background(), bad, true, false); err == nil {
			t.Fatalf("ResetPassword(%q) expected error, got nil", bad)
		}
	}

	p, err := staffPath("alice dev")
	if err != nil || p != "/api/v1/staff/alice%20dev" {
		t.Fatalf("staffPath(\"alice dev\") = %q, %v", p, err)
	}
}

func TestStaffClientOversizedResponseRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("x", maxResponseBytes+1)))
	}))
	defer srv.Close()

	c := NewStaffClient(srv.URL, "secret")
	_, err := c.List(context.Background())
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected oversized response error, got %v", err)
	}
}
