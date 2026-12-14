package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	invitedomain "github.com/manovaspace/orbit-cli/pkg/invite/domain"
	"github.com/manovaspace/orbit-cli/pkg/onboard/infrastructure/sqlite"
	ownerdomain "github.com/manovaspace/orbit-cli/pkg/owner/domain"
)

func TestServer_AdminGrants_MasterAuthOnly(t *testing.T) {
	secret := []byte("super-secret-master-key-32-bytes!")

	validInvToken, _, err := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "dev@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	if err != nil {
		t.Fatalf("GenerateToken valid failed: %v", err)
	}

	revokedInvToken, _, err := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "revoked@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	if err != nil {
		t.Fatalf("GenerateToken revoked failed: %v", err)
	}

	gm := ownerdomain.NewGrantManager()
	srv, err := NewServer(ServerConfig{
		Secret:           secret,
		GrantManager:     gm,
		DisableRateLimit: true,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Empty server secret must always fail closed.
	emptySecretSrv := &Server{}
	reqWithSecret, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/admin/grants", nil)
	reqWithSecret.Header.Set("Authorization", "Bearer ")
	if emptySecretSrv.requireAdminMasterAuth(reqWithSecret) {
		t.Fatalf("expected requireAdminMasterAuth to reject empty configured secret")
	}

	unauthorizedHeaders := []struct {
		name   string
		header string
	}{
		{"missing", ""},
		{"no_scheme_raw_secret", string(secret)},
		{"wrong_scheme_basic", "Basic " + string(secret)},
		{"lowercase_bearer", "bearer " + string(secret)},
		{"wrong_secret", "Bearer wrong-secret-value"},
		{"whitespace_wrapped_secret", "Bearer  " + string(secret) + " "},
		{"valid_invite_token", "Bearer " + validInvToken},
		{"revoked_invite_token", "Bearer " + revokedInvToken},
	}

	endpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/admin/grants", `{"email":"attacker@manova.space","role":"superadmin"}`},
		{http.MethodGet, "/api/v1/admin/grants", ""},
		{http.MethodGet, "/api/v1/admin/grants?email=target@manova.space", ""},
	}

	for _, ep := range endpoints {
		for _, tc := range unauthorizedHeaders {
			t.Run(ep.method+"_"+ep.path+"_"+tc.name, func(t *testing.T) {
				req, _ := http.NewRequest(ep.method, ts.URL+ep.path, strings.NewReader(ep.body))
				if tc.header != "" {
					req.Header.Set("Authorization", tc.header)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatalf("request failed: %v", err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusUnauthorized {
					body, _ := io.ReadAll(resp.Body)
					t.Fatalf("expected 401, got %d: %s", resp.StatusCode, string(body))
				}
			})
		}
	}

	// Disallowed roles rejected with 400.
	for _, badRole := range []string{"owner", "root", "superuser"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/grants", strings.NewReader(`{"email":"badrole@manova.space","role":"`+badRole+`"}`))
		req.Header.Set("Authorization", "Bearer "+string(secret))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("bad role request failed: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("role %q: expected 400, got %d", badRole, resp.StatusCode)
		}
	}

	// Allowed roles succeed (default empty, admin, maintainer, superadmin).
	for _, role := range []string{"", "admin", "maintainer", "superadmin"} {
		email := role + "@manova.space"
		if role == "" {
			email = "default@manova.space"
		}
		body, _ := json.Marshal(map[string]any{"email": email, "role": role})
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/grants", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+string(secret))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("role %q create failed: %v", role, err)
		}
		respBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("role %q: expected 201, got %d: %s", role, resp.StatusCode, string(respBody))
		}
		var created map[string]any
		if err := json.Unmarshal(respBody, &created); err != nil {
			t.Fatalf("decode created grant: %v", err)
		}
		if code, ok := created["code"].(string); !ok || code == "" {
			t.Errorf("role %q: expected plaintext code for master-secret caller", role)
		}
	}

	// GET by email and list must never expose code_hash or salt.
	for _, path := range []string{"/api/v1/admin/grants?email=admin@manova.space", "/api/v1/admin/grants"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+string(secret))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d: %s", path, resp.StatusCode, string(raw))
		}
		if strings.Contains(string(raw), "code_hash") || strings.Contains(string(raw), "salt") {
			t.Fatalf("GET %s leaked sensitive field in response: %s", path, string(raw))
		}
	}
}

func TestServer_AdminGrant_SQLiteThreeStrikeLockout(t *testing.T) {
	secret := []byte("secret-key-32-bytes-long-12345678")
	db, err := sqlite.NewDB(filepath.Join(t.TempDir(), "orbit.db"))
	if err != nil {
		t.Fatalf("NewDB failed: %v", err)
	}
	defer db.Close()

	gm := ownerdomain.NewPersistentGrantManager(db.Grants())
	srv, err := NewServer(ServerConfig{
		Secret:           secret,
		GrantManager:     gm,
		DisableRateLimit: true,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/grants", strings.NewReader(`{"email":"lock@manova.space","role":"admin","ttl_seconds":600}`))
	req.Header.Set("Authorization", "Bearer "+string(secret))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("create grant failed: %v", err)
	}
	var created struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created.Code == "" {
		t.Fatalf("unexpected create response: status=%d code=%q", resp.StatusCode, created.Code)
	}

	wrong := "0000-0000"
	if ownerdomain.CleanCode(created.Code) == ownerdomain.CleanCode(wrong) {
		wrong = "1111-1111"
	}

	for strike := 1; strike <= 3; strike++ {
		body, _ := json.Marshal(map[string]string{"email": "lock@manova.space", "code": wrong})
		vResp, err := http.Post(ts.URL+"/api/v1/admin/verify", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("strike %d verify failed: %v", strike, err)
		}
		raw, _ := io.ReadAll(vResp.Body)
		vResp.Body.Close()
		if vResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("strike %d expected 400, got %d: %s", strike, vResp.StatusCode, string(raw))
		}
		if strike == 3 && !strings.Contains(string(raw), ownerdomain.ErrGrantMaxAttempts.Error()) {
			t.Fatalf("strike 3 expected max attempts error, got %s", string(raw))
		}
	}

	// 4th attempt with the correct code must be rejected because the grant is burned in SQLite.
	goodBody, _ := json.Marshal(map[string]string{"email": "lock@manova.space", "code": created.Code})
	vResp, err := http.Post(ts.URL+"/api/v1/admin/verify", "application/json", bytes.NewReader(goodBody))
	if err != nil {
		t.Fatalf("4th verify failed: %v", err)
	}
	raw, _ := io.ReadAll(vResp.Body)
	vResp.Body.Close()
	if vResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for burned grant even with correct code, got %d: %s", vResp.StatusCode, string(raw))
	}
}
