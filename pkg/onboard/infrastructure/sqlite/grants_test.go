package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/manovaspace/orbit-cli/pkg/onboard/infrastructure/sqlite"
	ownerdomain "github.com/manovaspace/orbit-cli/pkg/owner/domain"
)

func TestGrants_SaveAndGet(t *testing.T) {
	db := sqlite.NewTestDB(t)
	store := db.Grants()
	ctx := context.Background()

	email := "Sara@Manova.Space"
	code := "8492-0194"
	salt := "test-grant-salt-456"
	codeHash := ownerdomain.HashGrantCode(code, salt)
	now := time.Now().UTC()

	g := &ownerdomain.AdminGrant{
		Email:       email,
		CodeHash:    codeHash,
		Salt:        salt,
		Role:        "admin",
		CreatedBy:   "root@manova.space",
		IssuedAt:    now,
		ExpiresAt:   now.Add(15 * time.Minute),
		MaxAttempts: 3,
		Used:        false,
	}

	if err := store.SaveGrant(ctx, g); err != nil {
		t.Fatalf("SaveGrant failed: %v", err)
	}

	if g.ID == "" {
		t.Errorf("expected SaveGrant to generate ID if empty")
	}

	// 1. GetGrant with email & matching codeHash
	retrieved, err := store.GetGrant(ctx, "sara@manova.space", codeHash)
	if err != nil {
		t.Fatalf("GetGrant (with hash) failed: %v", err)
	}
	if retrieved.ID != g.ID {
		t.Errorf("expected grant ID %s, got %s", g.ID, retrieved.ID)
	}
	if retrieved.Email != "sara@manova.space" {
		t.Errorf("expected normalized email sara@manova.space, got %s", retrieved.Email)
	}
	if retrieved.Role != "admin" {
		t.Errorf("expected role admin, got %s", retrieved.Role)
	}
	if retrieved.CreatedBy != "root@manova.space" {
		t.Errorf("expected created_by root@manova.space, got %s", retrieved.CreatedBy)
	}
	if retrieved.Used {
		t.Errorf("expected grant to be unused")
	}
	if retrieved.Attempts != 0 {
		t.Errorf("expected attempts 0, got %d", retrieved.Attempts)
	}
	if retrieved.MaxAttempts != 3 {
		t.Errorf("expected max_attempts 3, got %d", retrieved.MaxAttempts)
	}

	// 2. GetGrant with email only (empty codeHash)
	byEmail, err := store.GetGrant(ctx, "sara@manova.space", "")
	if err != nil {
		t.Fatalf("GetGrant (empty hash) failed: %v", err)
	}
	if byEmail.ID != g.ID {
		t.Errorf("expected grant ID %s, got %s", g.ID, byEmail.ID)
	}

	// 3. Non-matching codeHash
	_, err = store.GetGrant(ctx, "sara@manova.space", "wrong-hash")
	if !errors.Is(err, ownerdomain.ErrGrantNotFound) {
		t.Fatalf("expected ErrGrantNotFound for non-matching hash, got %v", err)
	}

	// 4. Non-existent email
	_, err = store.GetGrant(ctx, "nonexistent@manova.space", "")
	if !errors.Is(err, ownerdomain.ErrGrantNotFound) {
		t.Fatalf("expected ErrGrantNotFound for non-existent email, got %v", err)
	}

	// 5. Empty email
	_, err = store.GetGrant(ctx, "", "")
	if !errors.Is(err, ownerdomain.ErrGrantNotFound) {
		t.Fatalf("expected ErrGrantNotFound for empty email, got %v", err)
	}
}

func TestGrants_MarkUsed(t *testing.T) {
	db := sqlite.NewTestDB(t)
	store := db.Grants()
	ctx := context.Background()

	now := time.Now().UTC()
	g := &ownerdomain.AdminGrant{
		Email:     "burned@manova.space",
		CodeHash:  "hash-123",
		Salt:      "salt-123",
		Role:      "superadmin",
		CreatedBy: "root@manova.space",
		IssuedAt:  now,
		ExpiresAt: now.Add(15 * time.Minute),
	}

	if err := store.SaveGrant(ctx, g); err != nil {
		t.Fatalf("SaveGrant failed: %v", err)
	}

	if err := store.MarkUsed(ctx, g.ID); err != nil {
		t.Fatalf("MarkUsed failed: %v", err)
	}

	// Active lookup should return not found because used == 1
	_, err := store.GetGrant(ctx, "burned@manova.space", "")
	if !errors.Is(err, ownerdomain.ErrGrantNotFound) {
		t.Fatalf("expected ErrGrantNotFound after MarkUsed, got %v", err)
	}

	// MarkUsed on non-existent ID
	err = store.MarkUsed(ctx, "non-existent-grant-id")
	if !errors.Is(err, ownerdomain.ErrGrantNotFound) {
		t.Fatalf("expected ErrGrantNotFound for non-existent ID, got %v", err)
	}
}

func TestGrants_ListActiveGrants(t *testing.T) {
	db := sqlite.NewTestDB(t)
	store := db.Grants()
	ctx := context.Background()

	past := time.Now().UTC().Add(-20 * time.Minute)
	now := time.Now().UTC()

	// 1. Expired grant
	expired := &ownerdomain.AdminGrant{
		ID:        "grant-expired",
		Email:     "expired@manova.space",
		CodeHash:  "hash-exp",
		Salt:      "salt-exp",
		Role:      "admin",
		CreatedBy: "root",
		IssuedAt:  past.Add(-10 * time.Minute),
		ExpiresAt: past,
	}
	if err := store.SaveGrant(ctx, expired); err != nil {
		t.Fatal(err)
	}

	// 2. Used grant
	usedTime := now.Add(-1 * time.Minute)
	used := &ownerdomain.AdminGrant{
		ID:        "grant-used",
		Email:     "used@manova.space",
		CodeHash:  "hash-used",
		Salt:      "salt-used",
		Role:      "admin",
		CreatedBy: "root",
		IssuedAt:  now.Add(-5 * time.Minute),
		ExpiresAt: now.Add(15 * time.Minute),
		Used:      true,
		UsedAt:    &usedTime,
	}
	if err := store.SaveGrant(ctx, used); err != nil {
		t.Fatal(err)
	}

	// 3. Active grant 1 (older)
	active1 := &ownerdomain.AdminGrant{
		ID:        "grant-active-1",
		Email:     "active1@manova.space",
		CodeHash:  "hash-act1",
		Salt:      "salt-act1",
		Role:      "maintainer",
		CreatedBy: "root",
		IssuedAt:  now.Add(-2 * time.Minute),
		ExpiresAt: now.Add(15 * time.Minute),
	}
	if err := store.SaveGrant(ctx, active1); err != nil {
		t.Fatal(err)
	}

	// 4. Active grant 2 (newer)
	active2 := &ownerdomain.AdminGrant{
		ID:        "grant-active-2",
		Email:     "active2@manova.space",
		CodeHash:  "hash-act2",
		Salt:      "salt-act2",
		Role:      "admin",
		CreatedBy: "root",
		IssuedAt:  now,
		ExpiresAt: now.Add(15 * time.Minute),
	}
	if err := store.SaveGrant(ctx, active2); err != nil {
		t.Fatal(err)
	}

	// List active grants
	activeList, err := store.ListActiveGrants(ctx)
	if err != nil {
		t.Fatalf("ListActiveGrants failed: %v", err)
	}

	if len(activeList) != 2 {
		t.Fatalf("expected 2 active grants, got %d", len(activeList))
	}

	// Verify descending order by created_at
	if activeList[0].ID != "grant-active-2" {
		t.Errorf("expected newest grant first ('grant-active-2'), got %s", activeList[0].ID)
	}
	if activeList[1].ID != "grant-active-1" {
		t.Errorf("expected older active grant second ('grant-active-1'), got %s", activeList[1].ID)
	}
}

func TestGrants_Validation(t *testing.T) {
	db := sqlite.NewTestDB(t)
	store := db.Grants()
	ctx := context.Background()

	if err := store.SaveGrant(ctx, nil); err == nil {
		t.Errorf("expected error saving nil grant, got nil")
	}

	if err := store.SaveGrant(ctx, &ownerdomain.AdminGrant{Email: ""}); err == nil {
		t.Errorf("expected error saving grant with empty email, got nil")
	}
}

func TestGrants_ThreeStrikeLockoutPersistent(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "orbit.db")
	email := "lockout@manova.space"

	db, err := sqlite.NewDB(dbPath)
	if err != nil {
		t.Fatalf("NewDB failed: %v", err)
	}
	gm := ownerdomain.NewPersistentGrantManager(db.Grants())
	rec, code, err := gm.CreateGrant(email, "admin", "root@manova.space", 15*time.Minute)
	if err != nil {
		_ = db.Close()
		t.Fatalf("CreateGrant failed: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	wrong := "00000000"
	if ownerdomain.CleanCode(code) == wrong {
		wrong = "11111111"
	}

	// Reopen DB on every attempt so attempts cannot rely on in-memory state.
	for strike := 1; strike <= 3; strike++ {
		db, err := sqlite.NewDB(dbPath)
		if err != nil {
			t.Fatalf("strike %d NewDB failed: %v", strike, err)
		}
		gm := ownerdomain.NewPersistentGrantManager(db.Grants())
		got, verifyErr := gm.VerifyGrant(email, wrong)
		if got != nil {
			_ = db.Close()
			t.Fatalf("strike %d expected nil grant, got %+v", strike, got)
		}
		if strike < 3 {
			if !errors.Is(verifyErr, ownerdomain.ErrInvalidGrantCode) {
				_ = db.Close()
				t.Fatalf("strike %d expected ErrInvalidGrantCode, got %v", strike, verifyErr)
			}
		} else {
			if !errors.Is(verifyErr, ownerdomain.ErrGrantMaxAttempts) {
				_ = db.Close()
				t.Fatalf("strike 3 expected ErrGrantMaxAttempts, got %v", verifyErr)
			}
		}

		var (
			attempts int
			used     bool
			usedAt   sql.NullTime
		)
		if err := db.SQLDB().QueryRow("SELECT attempts, used, used_at FROM admin_grants WHERE id = ?", rec.ID).Scan(&attempts, &used, &usedAt); err != nil {
			_ = db.Close()
			t.Fatalf("strike %d query failed: %v", strike, err)
		}
		if attempts != strike {
			_ = db.Close()
			t.Fatalf("strike %d expected attempts=%d, got %d", strike, strike, attempts)
		}
		if strike < 3 && used {
			_ = db.Close()
			t.Fatalf("strike %d expected used=false", strike)
		}
		if strike == 3 && (!used || !usedAt.Valid) {
			_ = db.Close()
			t.Fatalf("strike 3 expected used=true and non-null used_at, got used=%v valid=%v", used, usedAt.Valid)
		}
		_ = db.Close()
	}

	// 4th attempt with the correct code must be rejected after burn.
	db, err = sqlite.NewDB(dbPath)
	if err != nil {
		t.Fatalf("4th attempt NewDB failed: %v", err)
	}
	defer db.Close()

	gm = ownerdomain.NewPersistentGrantManager(db.Grants())
	got, err := gm.VerifyGrant(email, code)
	if err == nil || got != nil {
		t.Fatalf("4th attempt with correct code must fail after burn: got rec=%+v err=%v", got, err)
	}
}

func TestGrants_ConcurrentConsumeSucceedsOnce(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")
	db, err := sqlite.NewDB(dbPath)
	if err != nil {
		t.Fatalf("NewDB failed: %v", err)
	}
	defer db.Close()

	email := "race@manova.space"
	seedMgr := ownerdomain.NewPersistentGrantManager(db.Grants())
	_, code, err := seedMgr.CreateGrant(email, "admin", "root@manova.space", 15*time.Minute)
	if err != nil {
		t.Fatalf("CreateGrant failed: %v", err)
	}

	const workers = 6
	start := make(chan struct{})
	var wg sync.WaitGroup
	successes := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mgr := ownerdomain.NewPersistentGrantManager(db.Grants())
			<-start
			_, verifyErr := mgr.VerifyGrant(email, code)
			successes <- verifyErr
		}()
	}

	close(start)
	wg.Wait()
	close(successes)

	var okCount int
	for verifyErr := range successes {
		if verifyErr == nil {
			okCount++
		}
	}
	if okCount != 1 {
		t.Fatalf("expected exactly 1 successful concurrent VerifyGrant, got %d", okCount)
	}
}

func TestGrants_SchemaMigrationAddsAttemptColumns(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}

	legacySchema := `
CREATE TABLE schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TIMESTAMP NOT NULL
);
INSERT INTO schema_migrations (version, applied_at) VALUES (1, CURRENT_TIMESTAMP);
CREATE TABLE invites (
    id TEXT PRIMARY KEY,
    token TEXT UNIQUE NOT NULL,
    email TEXT NOT NULL,
    display_name TEXT,
    scope TEXT NOT NULL,
    created_by TEXT,
    revoked BOOLEAN NOT NULL DEFAULT 0,
    revoked_at TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP NOT NULL,
    metadata_json TEXT
);
CREATE TABLE challenges (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL,
    otp_hash TEXT NOT NULL,
    salt TEXT NOT NULL,
    attempts_count INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    verified BOOLEAN NOT NULL DEFAULT 0,
    verified_at TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP NOT NULL
);
CREATE TABLE admin_grants (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    salt TEXT NOT NULL,
    role TEXT NOT NULL,
    created_by TEXT NOT NULL,
    used BOOLEAN NOT NULL DEFAULT 0,
    used_at TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP NOT NULL
);
CREATE TABLE rate_limit_events (
    key TEXT NOT NULL,
    route TEXT NOT NULL,
    timestamp INTEGER NOT NULL
);`
	if _, err := rawDB.Exec(legacySchema); err != nil {
		_ = rawDB.Close()
		t.Fatalf("legacy schema init failed: %v", err)
	}

	now := time.Now().UTC()
	salt := "legacy-salt"
	code := "1234-5678"
	if _, err := rawDB.Exec(
		`INSERT INTO admin_grants (id, email, code_hash, salt, role, created_by, used, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		"legacy-grant-1",
		"legacy@manova.space",
		ownerdomain.HashGrantCode(code, salt),
		salt,
		"admin",
		"root@manova.space",
		now,
		now.Add(15*time.Minute),
	); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert legacy grant failed: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close legacy db failed: %v", err)
	}

	// Open with sqlite.NewDB: idempotent migration must add attempts and max_attempts.
	db, err := sqlite.NewDB(dbPath)
	if err != nil {
		t.Fatalf("sqlite.NewDB on legacy db failed: %v", err)
	}
	defer db.Close()

	rec, err := db.Grants().GetGrant(context.Background(), "legacy@manova.space", "")
	if err != nil {
		t.Fatalf("GetGrant after migration failed: %v", err)
	}
	if rec.Attempts != 0 || rec.MaxAttempts != 3 {
		t.Fatalf("expected migrated defaults attempts=0 max_attempts=3, got attempts=%d max_attempts=%d", rec.Attempts, rec.MaxAttempts)
	}

	gm := ownerdomain.NewPersistentGrantManager(db.Grants())
	for strike := 1; strike <= 2; strike++ {
		if _, err := gm.VerifyGrant("legacy@manova.space", "9999-9999"); !errors.Is(err, ownerdomain.ErrInvalidGrantCode) {
			t.Fatalf("strike %d expected ErrInvalidGrantCode, got %v", strike, err)
		}
	}
	if _, err := gm.VerifyGrant("legacy@manova.space", "9999-9999"); !errors.Is(err, ownerdomain.ErrGrantMaxAttempts) {
		t.Fatalf("strike 3 expected ErrGrantMaxAttempts, got %v", err)
	}
}
