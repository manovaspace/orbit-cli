package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	invitedomain "github.com/manovaspace/orbit-cli/pkg/invite/domain"
	invitefilestore "github.com/manovaspace/orbit-cli/pkg/invite/infrastructure/filestore"
	onboarddomain "github.com/manovaspace/orbit-cli/pkg/onboard/domain"
	"github.com/manovaspace/orbit-cli/pkg/onboard/infrastructure/devprovisioner"
	"github.com/manovaspace/orbit-cli/pkg/onboard/infrastructure/sqlite"
	ownerdomain "github.com/manovaspace/orbit-cli/pkg/owner/domain"
)

func TestServer_AdminGrants_MasterAuthOnly(t *testing.T) {
	secret := []byte("super-secret-master-key-32-bytes!")
	invStore, err := invitefilestore.NewStore(filepath.Join(t.TempDir(), "invites.json"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	validInvToken, validClaims, err := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "dev@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	if err != nil {
		t.Fatalf("GenerateToken valid failed: %v", err)
	}
	_ = invStore.SaveInvite(&invitedomain.InviteRecord{
		ID:        validClaims.ID,
		Email:     validClaims.Email,
		Token:     validInvToken,
		IssuedAt:  validClaims.IssuedAt,
		ExpiresAt: validClaims.ExpiresAt,
	})

	revokedInvToken, revokedClaims, err := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "revoked@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	if err != nil {
		t.Fatalf("GenerateToken revoked failed: %v", err)
	}
	_ = invStore.SaveInvite(&invitedomain.InviteRecord{
		ID:        revokedClaims.ID,
		Email:     revokedClaims.Email,
		Token:     revokedInvToken,
		Revoked:   true,
		IssuedAt:  revokedClaims.IssuedAt,
		ExpiresAt: revokedClaims.ExpiresAt,
	})

	gm := ownerdomain.NewGrantManager()
	srv, err := NewServer(ServerConfig{
		Secret:           secret,
		InviteStore:      invStore,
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

func TestServer_Claim_IdempotencyAuthFirstAndScoped(t *testing.T) {
	secret := testSecret()
	invStore, err := invitefilestore.NewStore(filepath.Join(t.TempDir(), "invites.json"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	mockProv := devprovisioner.NewMockProvisioner()
	callNum := 0
	mockProv.ProvisionFunc = func(ctx context.Context, req onboarddomain.ClaimRequest) (*onboarddomain.ClaimResponse, error) {
		callNum++
		return &onboarddomain.ClaimResponse{
			Status: "success",
			User:   onboarddomain.User{UID: req.DesiredUID, Email: req.Email},
			Credentials: onboarddomain.Credentials{
				ForgejoMCPToken: "tok-" + req.Email + "-" + string(rune('0'+callNum)),
			},
		}, nil
	}

	srv, err := NewServer(ServerConfig{
		Secret:           secret,
		Provisioner:      mockProv,
		InviteStore:      invStore,
		IdempotencyTTL:   time.Hour,
		DisableRateLimit: true,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	tokenA, claimsA, _ := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "alice@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	tokenB, claimsB, _ := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "bob@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	tokenRevoked, claimsRev, _ := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "rev@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	tokenExpired, _, _ := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "exp@manova.space",
		Scope: "core",
		TTL:   -time.Minute,
	}, secret)
	tokenBadSig, _, _ := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "bad@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, []byte("other-secret-key-32-bytes-long!!"))

	_ = invStore.SaveInvite(&invitedomain.InviteRecord{ID: claimsA.ID, Email: claimsA.Email, Token: tokenA, IssuedAt: claimsA.IssuedAt, ExpiresAt: claimsA.ExpiresAt})
	_ = invStore.SaveInvite(&invitedomain.InviteRecord{ID: claimsB.ID, Email: claimsB.Email, Token: tokenB, IssuedAt: claimsB.IssuedAt, ExpiresAt: claimsB.ExpiresAt})
	_ = invStore.SaveInvite(&invitedomain.InviteRecord{ID: claimsRev.ID, Email: claimsRev.Email, Token: tokenRevoked, Revoked: true, IssuedAt: claimsRev.IssuedAt, ExpiresAt: claimsRev.ExpiresAt})

	sharedKey := "shared-client-idemp-key"
	doClaim := func(req onboarddomain.ClaimRequest) (*http.Response, []byte) {
		body, _ := json.Marshal(req)
		httpReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/onboard/claim", bytes.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Idempotency-Key", sharedKey)
		resp, err := http.DefaultClient.Do(httpReq)
		if err != nil {
			t.Fatalf("claim request failed: %v", err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, raw
	}

	// Seed cache with Alice's claim on fp-A.
	respA, rawA := doClaim(onboarddomain.ClaimRequest{InviteToken: tokenA, MachineFingerprint: "fp-A", DesiredUID: "alice"})
	if respA.StatusCode != http.StatusOK {
		t.Fatalf("Alice claim failed: %d %s", respA.StatusCode, string(rawA))
	}
	var aliceClaim onboarddomain.ClaimResponse
	_ = json.Unmarshal(rawA, &aliceClaim)
	aliceTok := aliceClaim.Credentials.ForgejoMCPToken

	// Unauthenticated / invalid / revoked callers reusing sharedKey must never see Alice's credentials.
	rejectCases := []struct {
		name string
		tok  string
		want int
	}{
		{"empty_token", "", http.StatusBadRequest},
		{"malformed_token", "not-a-token", http.StatusBadRequest},
		{"bad_sig_token", tokenBadSig, http.StatusUnauthorized},
		{"expired_token", tokenExpired, http.StatusUnauthorized},
		{"revoked_token", tokenRevoked, http.StatusForbidden},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, raw := doClaim(onboarddomain.ClaimRequest{InviteToken: tc.tok, MachineFingerprint: "fp-A"})
			if resp.StatusCode != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, resp.StatusCode, string(raw))
			}
			if strings.Contains(string(raw), aliceTok) {
				t.Fatalf("leaked Alice's cached credential: %s", string(raw))
			}
		})
	}

	// Different valid token reusing sharedKey must miss cache and provision Bob separately.
	respB, rawB := doClaim(onboarddomain.ClaimRequest{InviteToken: tokenB, MachineFingerprint: "fp-A", DesiredUID: "bob"})
	if respB.StatusCode != http.StatusOK {
		t.Fatalf("Bob claim failed: %d %s", respB.StatusCode, string(rawB))
	}
	var bobClaim onboarddomain.ClaimResponse
	_ = json.Unmarshal(rawB, &bobClaim)
	if bobClaim.IdempotentReplay || bobClaim.Credentials.ForgejoMCPToken == aliceTok {
		t.Fatalf("Bob must not receive Alice's cached response: %+v", bobClaim)
	}

	// Same token with different machine fingerprint must miss cache.
	respA2, rawA2 := doClaim(onboarddomain.ClaimRequest{InviteToken: tokenA, MachineFingerprint: "fp-B", DesiredUID: "alice"})
	if respA2.StatusCode != http.StatusOK {
		t.Fatalf("Alice fp-B claim failed: %d %s", respA2.StatusCode, string(rawA2))
	}
	var aliceFPB onboarddomain.ClaimResponse
	_ = json.Unmarshal(rawA2, &aliceFPB)
	if aliceFPB.IdempotentReplay {
		t.Fatalf("different machine fingerprint must not hit cached replay")
	}

	// Exact same token + fingerprint + key hits cache.
	beforeCalls := len(mockProv.ProvisionCalls)
	respReplay, rawReplay := doClaim(onboarddomain.ClaimRequest{InviteToken: tokenA, MachineFingerprint: "fp-A", DesiredUID: "alice"})
	if respReplay.StatusCode != http.StatusOK {
		t.Fatalf("replay failed: %d %s", respReplay.StatusCode, string(rawReplay))
	}
	if respReplay.Header.Get("Idempotent-Replay") != "true" {
		t.Errorf("expected Idempotent-Replay header true")
	}
	var replayClaim onboarddomain.ClaimResponse
	_ = json.Unmarshal(rawReplay, &replayClaim)
	if !replayClaim.IdempotentReplay || replayClaim.Credentials.ForgejoMCPToken != aliceTok {
		t.Fatalf("unexpected replay payload: %+v", replayClaim)
	}
	if len(mockProv.ProvisionCalls) != beforeCalls {
		t.Fatalf("expected provisioner not to be re-invoked on valid replay")
	}
}

func TestIdempotencyCache_EvictsExpiredAndCapsSize(t *testing.T) {
	c := newIdempotencyCache(3)
	resp := func(uid string) *onboarddomain.ClaimResponse {
		return &onboarddomain.ClaimResponse{User: onboarddomain.User{UID: uid}}
	}

	c.Set("expired", resp("exp"), 15*time.Millisecond)
	time.Sleep(25 * time.Millisecond)

	c.Set("k1", resp("u1"), 1*time.Minute)
	if _, exists := c.items["expired"]; exists {
		t.Fatalf("expected expired entry to be swept on Set")
	}

	c.Set("k2", resp("u2"), 2*time.Minute)
	c.Set("k3", resp("u3"), 3*time.Minute)
	c.Set("k4", resp("u4"), 4*time.Minute)

	if len(c.items) != 3 {
		t.Fatalf("expected cache capped at 3 entries, got %d", len(c.items))
	}
	if _, ok := c.Get("k1"); ok {
		t.Errorf("expected earliest-expiring entry k1 to be evicted")
	}
	for _, k := range []string{"k2", "k3", "k4"} {
		if _, ok := c.Get(k); !ok {
			t.Errorf("expected entry %s to remain in cache", k)
		}
	}
}

type stubStore struct {
	invites onboarddomain.InviteStore
}

func (s *stubStore) Invites() onboarddomain.InviteStore       { return s.invites }
func (s *stubStore) Challenges() onboarddomain.ChallengeStore { return nil }
func (s *stubStore) Grants() onboarddomain.GrantStore         { return nil }
func (s *stubStore) RateLimits() onboarddomain.RateLimitStore { return nil }
func (s *stubStore) Close() error                             { return nil }

type stubInviteStore struct {
	getFunc func(ctx context.Context, tokenOrID string) (*invitedomain.InviteRecord, error)
}

func (s *stubInviteStore) SaveInvite(context.Context, *invitedomain.InviteRecord) error { return nil }
func (s *stubInviteStore) GetInvite(ctx context.Context, tokenOrID string) (*invitedomain.InviteRecord, error) {
	return s.getFunc(ctx, tokenOrID)
}
func (s *stubInviteStore) ListInvites(context.Context) ([]*invitedomain.InviteRecord, error) {
	return nil, nil
}
func (s *stubInviteStore) RevokeInvite(context.Context, string) (*invitedomain.InviteRecord, error) {
	return nil, nil
}
func (s *stubInviteStore) RevokeAll(context.Context) ([]*invitedomain.InviteRecord, error) {
	return nil, nil
}

func TestServer_Claim_RevocationFailClosed(t *testing.T) {
	secret := testSecret()
	tokenStr, _, err := invitedomain.GenerateToken(invitedomain.InviteRequest{
		Email: "user@manova.space",
		Scope: "core",
		TTL:   time.Hour,
	}, secret)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	cases := []struct {
		name     string
		getFunc  func(context.Context, string) (*invitedomain.InviteRecord, error)
		wantCode int
		wantCall bool
	}{
		{
			name: "store_io_error_fails_closed",
			getFunc: func(context.Context, string) (*invitedomain.InviteRecord, error) {
				return nil, errors.New("sqlite disk I/O error")
			},
			wantCode: http.StatusServiceUnavailable,
			wantCall: false,
		},
		{
			name: "nil_record_fails_closed",
			getFunc: func(context.Context, string) (*invitedomain.InviteRecord, error) {
				return nil, nil
			},
			wantCode: http.StatusServiceUnavailable,
			wantCall: false,
		},
		{
			name: "revoked_returns_403",
			getFunc: func(context.Context, string) (*invitedomain.InviteRecord, error) {
				return &invitedomain.InviteRecord{Revoked: true}, nil
			},
			wantCode: http.StatusForbidden,
			wantCall: false,
		},
		{
			name: "not_found_allows_stateless_invite",
			getFunc: func(context.Context, string) (*invitedomain.InviteRecord, error) {
				return nil, invitedomain.ErrInviteNotFound
			},
			wantCode: http.StatusOK,
			wantCall: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockProv := devprovisioner.NewMockProvisioner()
			srv, err := NewServer(ServerConfig{
				Secret:           secret,
				Provisioner:      mockProv,
				Store:            &stubStore{invites: &stubInviteStore{getFunc: tc.getFunc}},
				DisableRateLimit: true,
			})
			if err != nil {
				t.Fatalf("NewServer failed: %v", err)
			}
			ts := httptest.NewServer(srv.Handler())
			defer ts.Close()

			body, _ := json.Marshal(onboarddomain.ClaimRequest{InviteToken: tokenStr, DesiredUID: "user"})
			resp, err := http.Post(ts.URL+"/api/v1/onboard/claim", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("POST claim failed: %v", err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			if resp.StatusCode != tc.wantCode {
				t.Fatalf("expected %d, got %d: %s", tc.wantCode, resp.StatusCode, string(raw))
			}
			called := len(mockProv.ProvisionCalls) > 0
			if called != tc.wantCall {
				t.Fatalf("expected provisioner called=%v, got %v", tc.wantCall, called)
			}
		})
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
