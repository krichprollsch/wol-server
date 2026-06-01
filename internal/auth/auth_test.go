package auth

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"wol-server/internal/db"

	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func setupAuthDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.RunMigrations(d); err != nil {
		t.Fatal(err)
	}
	return d
}

func createUserForAuth(t *testing.T, d *sql.DB, username, password string) int64 {
	t.Helper()
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.CreateUser(d, username, hash)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// ---------------------------------------------------------------------------
// Password hashing & verification
// ---------------------------------------------------------------------------

func TestAuth_HashPassword_ReturnsHash(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	if len(hash) == 0 {
		t.Fatal("expected non-empty hash")
	}
	if strings.HasPrefix(string(hash), "$2a$") == false {
		t.Errorf("expected bcrypt hash prefix $2a$, got %q", string(hash[:4]))
	}
}

func TestAuth_CheckPassword_ValidMatch(t *testing.T) {
	hash, err := HashPassword("my-secret-password")
	if err != nil {
		t.Fatal(err)
	}

	if !CheckPassword(hash, "my-secret-password") {
		t.Error("expected password to match")
	}
}

func TestAuth_CheckPassword_WrongPassword(t *testing.T) {
	hash, err := HashPassword("real-password")
	if err != nil {
		t.Fatal(err)
	}

	if CheckPassword(hash, "wrong-password") {
		t.Error("expected wrong password to not match")
	}
}

func TestAuth_CheckPassword_EmptyPassword(t *testing.T) {
	hash, err := HashPassword("anything")
	if err != nil {
		t.Fatal(err)
	}

	if CheckPassword(hash, "") {
		t.Error("expected empty password to not match")
	}
}

func TestAuth_CheckPassword_NilHash(t *testing.T) {
	if CheckPassword(nil, "password") {
		t.Error("expected nil hash to not match")
	}
}

func TestAuth_CheckPassword_EmptyHash(t *testing.T) {
	if CheckPassword([]byte{}, "password") {
		t.Error("expected empty hash to not match")
	}
}

func TestAuth_CheckPassword_InvalidHash(t *testing.T) {
	if CheckPassword([]byte("not-a-valid-bcrypt-hash"), "password") {
		t.Error("expected invalid hash to not match")
	}
}

func TestAuth_HashPassword_DifferentEachTime(t *testing.T) {
	h1, _ := HashPassword("same-password")
	h2, _ := HashPassword("same-password")

	if string(h1) == string(h2) {
		t.Error("expected different hashes due to random salt")
	}
}

// ---------------------------------------------------------------------------
// Session lifecycle
// ---------------------------------------------------------------------------

func TestAuth_GenerateSession(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "sessionuser", "pass")

	token, err := GenerateSession(d, userID, 24) // 24 hour TTL
	if err != nil {
		t.Fatal(err)
	}
	if len(token) == 0 {
		t.Fatal("expected non-empty token")
	}
	if len(token) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(token))
	}
}

func TestAuth_ValidateSession_Valid(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "validuser", "pass")

	token, err := GenerateSession(d, userID, 24)
	if err != nil {
		t.Fatal(err)
	}

	session, err := ValidateSession(d, token)
	if err != nil {
		t.Fatal(err)
	}
	if session == nil {
		t.Fatal("expected valid session")
	}
	if session.UserID != userID {
		t.Errorf("expected UserID %d, got %d", userID, session.UserID)
	}
}

func TestAuth_ValidateSession_Expired(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "expireduser", "pass")

	// Create a session in the past directly.
	err := db.CreateSession(d, "expired-token", userID, time.Now().Add(-1*time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	session, err := ValidateSession(d, "expired-token")
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		t.Error("expected nil for expired session")
	}
}

func TestAuth_ValidateSession_InvalidToken(t *testing.T) {
	d := setupAuthDB(t)

	session, err := ValidateSession(d, "nonexistent-token")
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		t.Error("expected nil for invalid token")
	}
}

func TestAuth_ValidateSession_EmptyToken(t *testing.T) {
	d := setupAuthDB(t)

	session, err := ValidateSession(d, "")
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		t.Error("expected nil for empty token")
	}
}

func TestAuth_GenerateSession_TTLZero(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "ttlzero", "pass")

	token, err := GenerateSession(d, userID, 0)
	if err != nil {
		t.Fatal(err)
	}

	// TTL 0 means expires immediately.
	session, err := ValidateSession(d, token)
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		t.Error("expected nil for session with 0 TTL (immediately expired)")
	}
}

func TestAuth_GenerateSession_NegativeTTL(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "negttl", "pass")

	token, err := GenerateSession(d, userID, -1)
	if err != nil {
		t.Fatal(err)
	}

	session, err := ValidateSession(d, token)
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		t.Error("expected nil for session with negative TTL")
	}
}

// ---------------------------------------------------------------------------
// Session cleanup
// ---------------------------------------------------------------------------

func TestAuth_SessionCleanup_DeletesExpired(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "cleanupuser", "pass")

	db.CreateSession(d, "expired1", userID, time.Now().Add(-2*time.Hour))
	db.CreateSession(d, "expired2", userID, time.Now().Add(-1*time.Hour))
	db.CreateSession(d, "valid1", userID, time.Now().Add(1*time.Hour))

	n, err := db.DeleteExpiredSessions(d)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("expected 2 deleted, got %d", n)
	}
}

func TestAuth_SessionCleanup_NoExpired(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "nobody", "pass")

	db.CreateSession(d, "fresh", userID, time.Now().Add(24*time.Hour))

	n, err := db.DeleteExpiredSessions(d)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("expected 0 deleted, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// RemoveSession
// ---------------------------------------------------------------------------

func TestAuth_RemoveSession(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "rmuser", "pass")

	db.CreateSession(d, "remove-me", userID, time.Now().Add(1*time.Hour))

	RemoveSession(d, "remove-me")

	_, err := db.GetSession(d, "remove-me")
	if err != sql.ErrNoRows {
		t.Errorf("expected ErrNoRows after removal, got %v", err)
	}
}

func TestAuth_RemoveSession_Nonexistent(t *testing.T) {
	d := setupAuthDB(t)
	// Should not panic or error.
	RemoveSession(d, "never-created")
}

// ---------------------------------------------------------------------------
// API key generation & validation
// ---------------------------------------------------------------------------

func TestAuth_GenerateAPIKey_Returns64HexChars(t *testing.T) {
	d := setupAuthDB(t)

	raw, key, err := GenerateAPIKey(d, "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(raw))
	}
	if key == nil {
		t.Fatal("expected non-nil APIKey")
	}
}

func TestAuth_GenerateAPIKey_StoresHashCorrectly(t *testing.T) {
	d := setupAuthDB(t)

	raw, key, err := GenerateAPIKey(d, "hash-test", 0)
	if err != nil {
		t.Fatal(err)
	}

	// Validate that the stored hash matches the raw key.
	stored, err := db.GetAPIKeyByHash(d, key.KeyHash)
	if err != nil {
		t.Fatal(err)
	}

	// Re-derive the hash from the raw key.
	expectedHash := sha256Hex(raw)
	if stored.KeyHash != expectedHash {
		t.Errorf("hash mismatch: expected %q, got %q", expectedHash, stored.KeyHash)
	}
}

func TestAuth_ValidateAPIKey_ValidKey(t *testing.T) {
	d := setupAuthDB(t)

	raw, _, err := GenerateAPIKey(d, "valid-key", 0)
	if err != nil {
		t.Fatal(err)
	}

	apiKey, err := ValidateAPIKey(d, raw)
	if err != nil {
		t.Fatal(err)
	}
	if apiKey == nil {
		t.Fatal("expected non-nil APIKey")
	}
	if apiKey.Label != "valid-key" {
		t.Errorf("expected label valid-key, got %q", apiKey.Label)
	}
}

func TestAuth_ValidateAPIKey_WrongKey(t *testing.T) {
	d := setupAuthDB(t)

	_, _, err := GenerateAPIKey(d, "real-key", 0)
	if err != nil {
		t.Fatal(err)
	}

	apiKey, err := ValidateAPIKey(d, "wrong-key-that-does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != nil {
		t.Error("expected nil for wrong key")
	}
}

func TestAuth_ValidateAPIKey_EmptyKey(t *testing.T) {
	d := setupAuthDB(t)

	apiKey, err := ValidateAPIKey(d, "")
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != nil {
		t.Error("expected nil for empty key")
	}
}

// ---------------------------------------------------------------------------
// API key expiry
// ---------------------------------------------------------------------------

func TestAuth_GenerateAPIKey_ZeroTTLNeverExpires(t *testing.T) {
	d := setupAuthDB(t)

	raw, key, err := GenerateAPIKey(d, "never-expires", 0)
	if err != nil {
		t.Fatal(err)
	}
	if key.ExpiresAt != nil {
		t.Error("expected nil ExpiresAt for TTL=0")
	}

	apiKey, err := ValidateAPIKey(d, raw)
	if err != nil {
		t.Fatal(err)
	}
	if apiKey == nil {
		t.Fatal("expected key to be valid (never expires)")
	}
}

func TestAuth_GenerateAPIKey_PositiveTTL(t *testing.T) {
	d := setupAuthDB(t)

	raw, key, err := GenerateAPIKey(d, "temp-key", 1) // 1 day
	if err != nil {
		t.Fatal(err)
	}
	if key.ExpiresAt == nil {
		t.Fatal("expected non-nil ExpiresAt for TTL=1")
	}
	if !key.ExpiresAt.After(time.Now()) {
		t.Error("expected ExpiresAt to be in the future")
	}

	// Key should be valid immediately.
	apiKey, err := ValidateAPIKey(d, raw)
	if err != nil {
		t.Fatal(err)
	}
	if apiKey == nil {
		t.Fatal("expected key to be valid")
	}
}

func TestAuth_ValidateAPIKey_AlreadyExpired(t *testing.T) {
	d := setupAuthDB(t)

	// Insert a key with an already-expired date.
	past := time.Now().Add(-24 * time.Hour)
	_, err := db.CreateAPIKey(d, "expired-hash", "expired-key", &past)
	if err != nil {
		t.Fatal(err)
	}

	// Validate with the raw key — we need to pass the hash, but ValidateAPIKey
	// hashes the input and looks up. So we compute the hash of a known input.
	rawKey := "some-expired-raw-key"
	db.CreateAPIKey(d, sha256Hex(rawKey), "expired", &past)

	apiKey, err := ValidateAPIKey(d, rawKey)
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != nil {
		t.Error("expected nil for expired key")
	}
}

// ---------------------------------------------------------------------------
// StartSessionCleanup (smoke test — launch and signal stop)
// ---------------------------------------------------------------------------

func TestAuth_StartSessionCleanup_StartsAndStops(t *testing.T) {
	d := setupAuthDB(t)
	userID := createUserForAuth(t, d, "goroutine-user", "pass")
	db.CreateSession(d, "will-expire", userID, time.Now().Add(-2*time.Hour))

	stop := make(chan struct{})
	StartSessionCleanup(d, stop)

	// Poll up to 2 seconds for the cleanup goroutine to delete the expired session.
	var err error
	for range 100 {
		_, err = db.GetSession(d, "will-expire")
		if err == sql.ErrNoRows {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err != sql.ErrNoRows {
		t.Error("cleanup goroutine did not delete expired session within 2 seconds")
	}

	// Stop the goroutine.
	close(stop)
	time.Sleep(50 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// Hex token length verification
// ---------------------------------------------------------------------------

func TestAuth_SessionTokenLength(t *testing.T) {
	token, err := sessionToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(token))
	}
}

func TestAuth_RawAPIKeyBytesLength(t *testing.T) {
	key, err := rawAPIKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(key))
	}
}

func TestAuth_sha256Hex_Deterministic(t *testing.T) {
	h1 := sha256Hex("hello")
	h2 := sha256Hex("hello")
	if h1 != h2 {
		t.Error("sha256Hex should be deterministic")
	}
}

func TestAuth_sha256Hex_DifferentInputs(t *testing.T) {
	h1 := sha256Hex("hello")
	h2 := sha256Hex("world")
	if h1 == h2 {
		t.Error("different inputs should produce different hashes")
	}
}

func TestAuth_sha256Hex_NotEmpty(t *testing.T) {
	h := sha256Hex("anything")
	if len(h) == 0 {
		t.Error("expected non-empty hash")
	}
}

func TestAuth_sha256Hex_EmptyString(t *testing.T) {
	h := sha256Hex("")
	if len(h) == 0 {
		t.Error("expected non-empty hash even for empty input")
	}
}
