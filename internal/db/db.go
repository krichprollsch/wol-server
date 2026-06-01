// Package db provides the database layer for the Wake-on-LAN server.
package db

import (
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// PRAGMAs
// ---------------------------------------------------------------------------

const pragmasSQL = `
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=5000;
PRAGMA foreign_keys=ON;
`

// ---------------------------------------------------------------------------
// Schema DDL (idempotent — CREATE TABLE IF NOT EXISTS)
// ---------------------------------------------------------------------------

const createConfigSQL = `
CREATE TABLE IF NOT EXISTS config (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);`

const createUsersSQL = `
CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT NOT NULL UNIQUE,
    password_hash BLOB NOT NULL,
    created_at    TEXT NOT NULL DEFAULT (datetime('now'))
);`

const createSessionsSQL = `
CREATE TABLE IF NOT EXISTS sessions (
    token      TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT NOT NULL
);`

const createAPIKeysSQL = `
CREATE TABLE IF NOT EXISTS api_keys (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    key_hash   TEXT NOT NULL UNIQUE,
    label      TEXT NOT NULL DEFAULT 'default',
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT
);`

// ---------------------------------------------------------------------------
// Domain types
// ---------------------------------------------------------------------------

// User represents a row in the users table.
type User struct {
	ID           int64
	Username     string
	PasswordHash []byte
	CreatedAt    time.Time
}

// Session represents a row in the sessions table.
type Session struct {
	Token     string
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
}

// APIKey represents a row in the api_keys table.
type APIKey struct {
	ID        int64
	KeyHash   string
	Label     string
	CreatedAt time.Time
	ExpiresAt *time.Time // nil = never expires
}

// ---------------------------------------------------------------------------
// Open — initialise SQLite, apply PRAGMAs, run auto-migrations.
// ---------------------------------------------------------------------------

// Open opens the SQLite database at path, applies performance and safety
// PRAGMAs, and runs auto-migrations (CREATE TABLE IF NOT EXISTS).
// The caller is responsible for closing the returned *sql.DB.
func Open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	if err := applyPragmas(db); err != nil {
		db.Close()
		return nil, err
	}

	if err := runMigrations(db); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}

// RunMigrations is the public alias used by cmd/migrate.
func RunMigrations(db *sql.DB) error {
	return runMigrations(db)
}

func applyPragmas(db *sql.DB) error {
	if _, err := db.Exec(pragmasSQL); err != nil {
		return fmt.Errorf("apply pragmas: %w", err)
	}
	return nil
}

func runMigrations(db *sql.DB) error {
	ddl := []struct {
		name string
		sql  string
	}{
		{"config", createConfigSQL},
		{"users", createUsersSQL},
		{"sessions", createSessionsSQL},
		{"api_keys", createAPIKeysSQL},
	}
	for _, m := range ddl {
		if _, err := db.Exec(m.sql); err != nil {
			return fmt.Errorf("migrate %s: %w", m.name, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Config CRUD
// ---------------------------------------------------------------------------

// GetConfig reads a single config value. Returns ("", nil) when the key is
// not present in the database.
func GetConfig(db Queryer, key string) (string, error) {
	var value string
	err := db.QueryRow(`SELECT value FROM config WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get config %q: %w", key, err)
	}
	return value, nil
}

// SetConfig upserts a single config key/value pair.
func SetConfig(db Execer, key, value string) error {
	_, err := db.Exec(
		`INSERT INTO config (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("set config %q: %w", key, err)
	}
	return nil
}

// GetAllConfig returns all config entries as a map. Keys missing from the
// database are absent from the map — callers should overlay factory defaults.
func GetAllConfig(db Queryer) (map[string]string, error) {
	rows, err := db.Query(`SELECT key, value FROM config`)
	if err != nil {
		return nil, fmt.Errorf("get all config: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("scan config row: %w", err)
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Users CRUD
// ---------------------------------------------------------------------------

// CreateUser inserts a new user and returns the generated ID.
func CreateUser(db Execer, username string, passwordHash []byte) (int64, error) {
	res, err := db.Exec(
		`INSERT INTO users (username, password_hash) VALUES (?, ?)`,
		username, passwordHash,
	)
	if err != nil {
		return 0, fmt.Errorf("create user: %w", err)
	}
	return res.LastInsertId()
}

// GetUserByID returns the user with the given ID, or sql.ErrNoRows.
func GetUserByID(db Queryer, id int64) (User, error) {
	return scanUser(db.QueryRow(
		`SELECT id, username, password_hash, created_at FROM users WHERE id = ?`, id,
	))
}

// GetUserByUsername returns the user with the given username, or sql.ErrNoRows.
func GetUserByUsername(db Queryer, username string) (User, error) {
	return scanUser(db.QueryRow(
		`SELECT id, username, password_hash, created_at FROM users WHERE username = ?`, username,
	))
}

// UserExists returns true if at least one user row exists in the database.
func UserExists(db Queryer) (bool, error) {
	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("user exists check: %w", err)
	}
	return count > 0, nil
}

func scanUser(row *sql.Row) (User, error) {
	var u User
	var createdAt string
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &createdAt); err != nil {
		return u, err
	}
	var errParse error
	u.CreatedAt, errParse = time.Parse("2006-01-02 15:04:05", createdAt)
	if errParse != nil {
		slog.Warn("scanUser: parse created_at", "user_id", u.ID, "value", createdAt, "error", errParse)
	}
	return u, nil
}

// ---------------------------------------------------------------------------
// Sessions CRUD
// ---------------------------------------------------------------------------

// CreateSession inserts a new session row.
func CreateSession(db Execer, token string, userID int64, expiresAt time.Time) error {
	_, err := db.Exec(
		`INSERT INTO sessions (token, user_id, expires_at) VALUES (?, ?, ?)`,
		token, userID, expiresAt.UTC().Format("2006-01-02 15:04:05"),
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSession returns the session for the given token, or sql.ErrNoRows.
func GetSession(db Queryer, token string) (Session, error) {
	var s Session
	var createdAt, expiresAt string
	err := db.QueryRow(
		`SELECT token, user_id, created_at, expires_at FROM sessions WHERE token = ?`, token,
	).Scan(&s.Token, &s.UserID, &createdAt, &expiresAt)
	if err != nil {
		return s, err
	}
	var parseErr error
	s.CreatedAt, parseErr = time.Parse("2006-01-02 15:04:05", createdAt)
	if parseErr != nil {
		slog.Warn("GetSession: parse created_at", "session_token", s.Token, "user_id", s.UserID, "value", createdAt, "error", parseErr)
	}
	s.ExpiresAt, parseErr = time.Parse("2006-01-02 15:04:05", expiresAt)
	if parseErr != nil {
		slog.Warn("GetSession: parse expires_at", "session_token", s.Token, "user_id", s.UserID, "value", expiresAt, "error", parseErr)
	}
	return s, nil
}

// DeleteSession removes a session by token. No error if token doesn't exist.
func DeleteSession(db Execer, token string) error {
	_, err := db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteExpiredSessions deletes all sessions whose expires_at is in the past
// and returns the number of rows removed.
func DeleteExpiredSessions(db Execer) (int64, error) {
	res, err := db.Exec(`DELETE FROM sessions WHERE expires_at < datetime('now')`)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ---------------------------------------------------------------------------
// API Keys CRUD
// ---------------------------------------------------------------------------

// CreateAPIKey inserts a new API key row and returns the generated ID.
func CreateAPIKey(db Execer, keyHash, label string, expiresAt *time.Time) (int64, error) {
	var expVal any
	if expiresAt != nil {
		expVal = expiresAt.UTC().Format("2006-01-02 15:04:05")
	}
	res, err := db.Exec(
		`INSERT INTO api_keys (key_hash, label, expires_at) VALUES (?, ?, ?)`,
		keyHash, label, expVal,
	)
	if err != nil {
		return 0, fmt.Errorf("create api key: %w", err)
	}
	return res.LastInsertId()
}

// GetAPIKeyByHash returns the API key matching the given SHA-256 hash, or
// sql.ErrNoRows.
func GetAPIKeyByHash(db Queryer, keyHash string) (APIKey, error) {
	var k APIKey
	var createdAt string
	var expiresAt sql.NullString
	err := db.QueryRow(
		`SELECT id, key_hash, label, created_at, expires_at FROM api_keys WHERE key_hash = ?`, keyHash,
	).Scan(&k.ID, &k.KeyHash, &k.Label, &createdAt, &expiresAt)
	if err != nil {
		return k, err
	}
	var parseErr error
	k.CreatedAt, parseErr = time.Parse("2006-01-02 15:04:05", createdAt)
	if parseErr != nil {
		slog.Warn("GetAPIKeyByHash: parse created_at", "key_hash", k.KeyHash, "value", createdAt, "error", parseErr)
	}
	if expiresAt.Valid {
		t, parseErr := time.Parse("2006-01-02 15:04:05", expiresAt.String)
		if parseErr != nil {
			slog.Warn("GetAPIKeyByHash: parse expires_at", "key_hash", k.KeyHash, "value", expiresAt.String, "error", parseErr)
		} else {
			k.ExpiresAt = &t
		}
	}
	return k, nil
}

// ListAPIKeys returns all API keys (hashes only, never raw values).
func ListAPIKeys(db Queryer) ([]APIKey, error) {
	rows, err := db.Query(`SELECT id, key_hash, label, created_at, expires_at FROM api_keys ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()

	var keys []APIKey
	for rows.Next() {
		var k APIKey
		var createdAt string
		var expiresAt sql.NullString
		if err := rows.Scan(&k.ID, &k.KeyHash, &k.Label, &createdAt, &expiresAt); err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		var parseErr error
		k.CreatedAt, parseErr = time.Parse("2006-01-02 15:04:05", createdAt)
		if parseErr != nil {
			slog.Warn("ListAPIKeys: parse created_at", "key_id", k.ID, "key_hash", k.KeyHash, "value", createdAt, "error", parseErr)
		}
		if expiresAt.Valid {
			t, parseErr := time.Parse("2006-01-02 15:04:05", expiresAt.String)
			if parseErr != nil {
				slog.Warn("ListAPIKeys: parse expires_at", "key_id", k.ID, "key_hash", k.KeyHash, "value", expiresAt.String, "error", parseErr)
			} else {
				k.ExpiresAt = &t
			}
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// DeleteAPIKey removes an API key by ID. No error if ID doesn't exist.
func DeleteAPIKey(db Execer, id int64) error {
	_, err := db.Exec(`DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete api key %d: %w", id, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Interfaces for testability
// ---------------------------------------------------------------------------

// Queryer abstracts *sql.DB and *sql.Tx for read operations.
type Queryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

// Execer abstracts *sql.DB and *sql.Tx for write operations.
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}
