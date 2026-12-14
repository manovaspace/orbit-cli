package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type migration struct {
	version     int
	description string
	sql         string
}

var migrations = []migration{
	{
		version:     1,
		description: "001_initial_orbit_server",
		sql: `
CREATE TABLE IF NOT EXISTS invites (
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
CREATE INDEX IF NOT EXISTS idx_invites_email ON invites(email);
CREATE INDEX IF NOT EXISTS idx_invites_token ON invites(token);

CREATE TABLE IF NOT EXISTS challenges (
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
CREATE INDEX IF NOT EXISTS idx_challenges_email ON challenges(email);
CREATE INDEX IF NOT EXISTS idx_challenges_expires ON challenges(expires_at);

CREATE TABLE IF NOT EXISTS admin_grants (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    salt TEXT NOT NULL,
    role TEXT NOT NULL,
    created_by TEXT NOT NULL,
    used BOOLEAN NOT NULL DEFAULT 0,
    used_at TIMESTAMP,
    attempts INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_admin_grants_email ON admin_grants(email);

CREATE TABLE IF NOT EXISTS rate_limit_events (
    key TEXT NOT NULL,
    route TEXT NOT NULL,
    timestamp INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rate_limit_key_ts ON rate_limit_events(key, timestamp);
`,
	},
}

// runMigrations executes all pending migrations within transactions.
func runMigrations(ctx context.Context, db *sql.DB) error {
	createTableSQL := `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TIMESTAMP NOT NULL
);`
	if _, err := db.ExecContext(ctx, createTableSQL); err != nil {
		return fmt.Errorf("failed to create schema_migrations table: %w", err)
	}

	for _, m := range migrations {
		var count int
		err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version = ?", m.version).Scan(&count)
		if err != nil {
			return fmt.Errorf("failed to query migration version %d: %w", m.version, err)
		}
		if count > 0 {
			continue
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("failed to begin tx for migration %d: %w", m.version, err)
		}

		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to execute migration %d (%s): %w", m.version, m.description, err)
		}

		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)", m.version, time.Now().UTC()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to record migration %d: %w", m.version, err)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit migration %d: %w", m.version, err)
		}
	}

	if err := ensureAdminGrantColumns(ctx, db); err != nil {
		return err
	}

	return nil
}

// ensureAdminGrantColumns idempotently adds attempt tracking columns to
// pre-existing admin_grants tables created before attempts/max_attempts existed.
func ensureAdminGrantColumns(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA table_info(admin_grants);")
	if err != nil {
		return fmt.Errorf("failed to inspect admin_grants columns: %w", err)
	}

	hasAttempts := false
	hasMaxAttempts := false
	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("failed to scan admin_grants column info: %w", err)
		}
		switch name {
		case "attempts":
			hasAttempts = true
		case "max_attempts":
			hasMaxAttempts = true
		}
	}
	iterErr := rows.Err()
	_ = rows.Close()
	if iterErr != nil {
		return fmt.Errorf("error iterating admin_grants column info: %w", iterErr)
	}

	if !hasAttempts {
		if _, err := db.ExecContext(ctx, "ALTER TABLE admin_grants ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;"); err != nil {
			return fmt.Errorf("failed to add attempts column to admin_grants: %w", err)
		}
	}
	if !hasMaxAttempts {
		if _, err := db.ExecContext(ctx, "ALTER TABLE admin_grants ADD COLUMN max_attempts INTEGER NOT NULL DEFAULT 3;"); err != nil {
			return fmt.Errorf("failed to add max_attempts column to admin_grants: %w", err)
		}
	}
	return nil
}
