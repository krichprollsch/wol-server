// Package auth provides authentication and session management for the
// Wake-on-LAN server.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"wol-server/internal/db"

	"golang.org/x/crypto/bcrypt"
)

// ---------------------------------------------------------------------------
// Password hashing
// ---------------------------------------------------------------------------

const bcryptCost = 12

// HashPassword returns a bcrypt hash of the password at the configured cost.
func HashPassword(pw string) ([]byte, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	return hash, nil
}

// CheckPassword compares a password against a bcrypt hash using
// constant-time comparison. Always returns a bool; never leaks timing.
func CheckPassword(hash []byte, pw string) bool {
	return bcrypt.CompareHashAndPassword(hash, []byte(pw)) == nil
}

// ---------------------------------------------------------------------------
// Session management
// ---------------------------------------------------------------------------

// sessionToken generates a 32-byte random token hex-encoded (64 chars).
func sessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// GenerateSession generates a random token, creates a session in the database,
// and returns the raw token string. The caller is responsible for handing the
// token to the client (e.g. in a cookie).
func GenerateSession(e db.Execer, userID int64, ttlHours int) (token string, _ error) {
	token, err := sessionToken()
	if err != nil {
		return "", err
	}

	expiresAt := time.Now().Add(time.Duration(ttlHours) * time.Hour)
	if err := db.CreateSession(e, token, userID, expiresAt); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return token, nil
}

// ValidateSession checks whether the given token is a valid, non-expired
// session. Returns the session on success or (nil, nil) if the token is
// missing or expired.
func ValidateSession(q db.Queryer, token string) (*db.Session, error) {
	if token == "" {
		return nil, nil
	}

	s, err := db.GetSession(q, token)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("validate session: %w", err)
	}

	if time.Now().After(s.ExpiresAt) {
		// Expired — the cleanup goroutine will delete it.
		return nil, nil
	}

	return &s, nil
}

// RemoveSession removes a session by token. No error if token doesn't exist.
func RemoveSession(e db.Execer, token string) {
	if err := db.DeleteSession(e, token); err != nil {
		slog.Warn("delete session", "error", err)
	}
}

// ---------------------------------------------------------------------------
// API key generation & validation
// ---------------------------------------------------------------------------

// rawAPIKeyBytes generates 32 random bytes and returns the hex-encoded string
// (64 hex chars / 256 bits entropy).
func rawAPIKeyBytes() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate api key: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// GenerateAPIKey creates a new API key: generates 32 random bytes, stores
// the SHA-256 hash, returns the raw key (shown once to the user).
// If ttlDays > 0, the key expires after that many days; 0 means never.
func GenerateAPIKey(e db.Execer, label string, ttlDays int) (rawKey string, apiKey *db.APIKey, _ error) {
	raw, err := rawAPIKeyBytes()
	if err != nil {
		return "", nil, err
	}

	hash := sha256Hex(raw)

	var expiresAt *time.Time
	if ttlDays > 0 {
		t := time.Now().Add(time.Duration(ttlDays) * 24 * time.Hour)
		expiresAt = &t
	}

	id, err := db.CreateAPIKey(e, hash, label, expiresAt)
	if err != nil {
		return "", nil, fmt.Errorf("store api key: %w", err)
	}

	now := time.Now()
	apiKey = &db.APIKey{
		ID:        id,
		KeyHash:   hash,
		Label:     label,
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}
	return raw, apiKey, nil
}

// ValidateAPIKey SHA-256-hashes the raw key, looks up the hash in the
// database, and checks expiry. Returns the APIKey on success or nil if the
// key is unknown or expired.
func ValidateAPIKey(q db.Queryer, rawKey string) (*db.APIKey, error) {
	if rawKey == "" {
		return nil, nil
	}

	hash := sha256Hex(rawKey)
	k, err := db.GetAPIKeyByHash(q, hash)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("validate api key: %w", err)
	}

	if k.ExpiresAt != nil && time.Now().After(*k.ExpiresAt) {
		return nil, nil
	}

	return &k, nil
}

// sha256Hex returns the SHA-256 hash of s as a lowercase hex string.
func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ---------------------------------------------------------------------------
// Session cleanup background goroutine
// ---------------------------------------------------------------------------

// StartSessionCleanup launches a goroutine that runs DeleteExpiredSessions
// immediately and then every 6 hours until stop is closed.
func StartSessionCleanup(d *sql.DB, stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()

		// Run immediately on start.
		cleanupSessions(d)

		for {
			select {
			case <-ticker.C:
				cleanupSessions(d)
			case <-stop:
				return
			}
		}
	}()
}

func cleanupSessions(d *sql.DB) {
	n, err := db.DeleteExpiredSessions(d)
	if err != nil {
		slog.Warn("session cleanup error", "error", err)
		return
	}
	if n > 0 {
		slog.Info("deleted expired sessions", "count", n)
	}
}
