package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/manovaspace/orbit-cli/pkg/onboard/domain"
	ownerdomain "github.com/manovaspace/orbit-cli/pkg/owner/domain"
)

// GrantStore implements domain.GrantStore backed by SQLite.
type GrantStore struct {
	db *sql.DB
}

// NewGrantStore creates a new SQLite-backed GrantStore.
func NewGrantStore(db *sql.DB) *GrantStore {
	return &GrantStore{db: db}
}

// Ensure GrantStore implements domain.GrantStore, owner.GrantStore, and owner.GrantAttemptRecorder.
var (
	_ domain.GrantStore                = (*GrantStore)(nil)
	_ ownerdomain.GrantStore           = (*GrantStore)(nil)
	_ ownerdomain.GrantAttemptRecorder = (*GrantStore)(nil)
)

// SaveGrant inserts or updates an admin grant record in SQLite.
func (s *GrantStore) SaveGrant(ctx context.Context, g *ownerdomain.AdminGrant) error {
	if g == nil {
		return errors.New("cannot save nil grant")
	}

	normEmail := strings.ToLower(strings.TrimSpace(g.Email))
	if normEmail == "" {
		return errors.New("grant email cannot be empty")
	}
	g.Email = normEmail

	if g.ID == "" {
		rawID := make([]byte, 16)
		if _, err := rand.Read(rawID); err != nil {
			return fmt.Errorf("failed to generate grant ID: %w", err)
		}
		g.ID = hex.EncodeToString(rawID)
	}

	createdAt := g.IssuedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
		g.IssuedAt = createdAt
	} else {
		createdAt = createdAt.UTC()
	}

	expiresAt := g.ExpiresAt.UTC()

	role := g.Role
	if role == "" {
		role = ownerdomain.DefaultGrantRole
		g.Role = role
	}

	maxAttempts := g.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = ownerdomain.DefaultGrantMaxAttempts
		g.MaxAttempts = maxAttempts
	}

	var usedAt *time.Time
	if g.Used {
		if g.UsedAt != nil {
			t := g.UsedAt.UTC()
			usedAt = &t
		} else {
			t := time.Now().UTC()
			usedAt = &t
		}
	}

	query := `
INSERT INTO admin_grants (
    id, email, code_hash, salt, role, created_by, used, used_at, attempts, max_attempts, created_at, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    email = excluded.email,
    code_hash = excluded.code_hash,
    salt = excluded.salt,
    role = excluded.role,
    created_by = excluded.created_by,
    used = excluded.used,
    used_at = excluded.used_at,
    attempts = excluded.attempts,
    max_attempts = excluded.max_attempts,
    created_at = excluded.created_at,
    expires_at = excluded.expires_at;`

	_, err := s.db.ExecContext(ctx, query,
		g.ID,
		g.Email,
		g.CodeHash,
		g.Salt,
		role,
		g.CreatedBy,
		g.Used,
		usedAt,
		g.Attempts,
		maxAttempts,
		createdAt,
		expiresAt,
	)
	if err != nil {
		return fmt.Errorf("failed to save grant %s: %w", g.ID, err)
	}

	return nil
}

// GetGrant finds an active or matching grant by email and optional code hash.
func (s *GrantStore) GetGrant(ctx context.Context, email, codeHash string) (*ownerdomain.AdminGrant, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if normEmail == "" {
		return nil, ownerdomain.ErrGrantNotFound
	}

	now := time.Now().UTC()
	var (
		query string
		args  []any
	)

	if codeHash != "" {
		query = `
SELECT id, email, code_hash, salt, role, created_by, used, used_at, attempts, max_attempts, created_at, expires_at
FROM admin_grants
WHERE email = ? AND code_hash = ? AND used = 0 AND expires_at > ?
ORDER BY created_at DESC
LIMIT 1;`
		args = []any{normEmail, codeHash, now}
	} else {
		query = `
SELECT id, email, code_hash, salt, role, created_by, used, used_at, attempts, max_attempts, created_at, expires_at
FROM admin_grants
WHERE email = ? AND used = 0 AND expires_at > ?
ORDER BY created_at DESC
LIMIT 1;`
		args = []any{normEmail, now}
	}

	row := s.db.QueryRowContext(ctx, query, args...)
	g, err := scanGrantRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ownerdomain.ErrGrantNotFound
		}
		return nil, fmt.Errorf("failed to get admin grant: %w", err)
	}

	return g, nil
}

// MarkUsed marks a grant as used and sets the used timestamp.
func (s *GrantStore) MarkUsed(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ownerdomain.ErrGrantNotFound
	}

	now := time.Now().UTC()
	query := `UPDATE admin_grants SET used = 1, used_at = ? WHERE id = ?;`
	res, err := s.db.ExecContext(ctx, query, now, id)
	if err != nil {
		return fmt.Errorf("failed to mark grant used: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to check rows affected: %w", err)
	}
	if rows == 0 {
		return ownerdomain.ErrGrantNotFound
	}

	return nil
}

// RecordFailedAttempt atomically increments a grant's failed attempt counter and
// burns the grant (sets used = 1 and used_at) once attempts reach max_attempts.
func (s *GrantStore) RecordFailedAttempt(ctx context.Context, id string) (int, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return 0, false, ownerdomain.ErrGrantNotFound
	}

	now := time.Now().UTC()
	query := `
UPDATE admin_grants
SET attempts = attempts + 1,
    used = CASE WHEN attempts + 1 >= max_attempts THEN 1 ELSE used END,
    used_at = CASE WHEN attempts + 1 >= max_attempts THEN ? ELSE used_at END
WHERE id = ? AND used = 0
RETURNING attempts, used;`

	var (
		attempts int
		burned   bool
	)
	err := s.db.QueryRowContext(ctx, query, now, id).Scan(&attempts, &burned)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, ownerdomain.ErrGrantNotFound
		}
		return 0, false, fmt.Errorf("failed to record failed grant attempt: %w", err)
	}

	return attempts, burned, nil
}

// ConsumeGrant atomically marks an active, unburned, unexpired grant as used.
func (s *GrantStore) ConsumeGrant(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ownerdomain.ErrGrantNotFound
	}

	now := time.Now().UTC()
	query := `
UPDATE admin_grants
SET used = 1, used_at = ?
WHERE id = ? AND used = 0 AND attempts < max_attempts AND expires_at > ?;`
	res, err := s.db.ExecContext(ctx, query, now, id, now)
	if err != nil {
		return fmt.Errorf("failed to consume grant: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to check rows affected: %w", err)
	}
	if rows == 0 {
		return ownerdomain.ErrGrantAlreadyUsed
	}

	return nil
}

// ListActiveGrants retrieves all active, unused, unexpired admin grants ordered by created_at DESC.
func (s *GrantStore) ListActiveGrants(ctx context.Context) ([]*ownerdomain.AdminGrant, error) {
	now := time.Now().UTC()
	query := `
SELECT id, email, code_hash, salt, role, created_by, used, used_at, attempts, max_attempts, created_at, expires_at
FROM admin_grants
WHERE used = 0 AND expires_at > ?
ORDER BY created_at DESC;`

	rows, err := s.db.QueryContext(ctx, query, now)
	if err != nil {
		return nil, fmt.Errorf("failed to list active grants: %w", err)
	}
	defer func() { _ = rows.Close() }()

	grants := make([]*ownerdomain.AdminGrant, 0)
	for rows.Next() {
		g, err := scanGrantRows(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan grant record: %w", err)
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating grant rows: %w", err)
	}

	return grants, nil
}

func scanGrantRow(row *sql.Row) (*ownerdomain.AdminGrant, error) {
	return scanGrant(row)
}

func scanGrantRows(rows *sql.Rows) (*ownerdomain.AdminGrant, error) {
	return scanGrant(rows)
}

func scanGrant(s rowScanner) (*ownerdomain.AdminGrant, error) {
	var (
		g         ownerdomain.AdminGrant
		usedAt    sql.NullTime
		createdAt time.Time
		expiresAt time.Time
	)

	err := s.Scan(
		&g.ID,
		&g.Email,
		&g.CodeHash,
		&g.Salt,
		&g.Role,
		&g.CreatedBy,
		&g.Used,
		&usedAt,
		&g.Attempts,
		&g.MaxAttempts,
		&createdAt,
		&expiresAt,
	)
	if err != nil {
		return nil, err
	}

	if usedAt.Valid {
		t := usedAt.Time.UTC()
		g.UsedAt = &t
	}
	g.IssuedAt = createdAt.UTC()
	g.ExpiresAt = expiresAt.UTC()
	if g.MaxAttempts <= 0 {
		g.MaxAttempts = ownerdomain.DefaultGrantMaxAttempts
	}

	return &g, nil
}
