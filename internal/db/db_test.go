package db

import (
	"database/sql"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func openMemoryDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func setupDB(t *testing.T) *sql.DB {
	t.Helper()
	db := openMemoryDB(t)
	if err := runMigrations(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// ---------------------------------------------------------------------------
// PRAGMA tests
// ---------------------------------------------------------------------------

func TestDB_PragmasAreApplied(t *testing.T) {
	db := openMemoryDB(t)
	if err := applyPragmas(db); err != nil {
		t.Fatal(err)
	}

	// WAL journal mode.
	var journalMode string
	err := db.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode)
	if err != nil {
		t.Fatal(err)
	}
	if journalMode != "wal" && journalMode != "memory" {
		t.Errorf("expected journal_mode=wal, got %q", journalMode)
	}

	// Foreign keys ON.
	var foreignKeys int
	err = db.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys)
	if err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Errorf("expected foreign_keys=1, got %d", foreignKeys)
	}

	// Busy timeout.
	var busyTimeout int
	err = db.QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if busyTimeout != 5000 {
		t.Errorf("expected busy_timeout=5000, got %d", busyTimeout)
	}
}

// ---------------------------------------------------------------------------
// Migration tests
// ---------------------------------------------------------------------------

func TestDB_TablesExistAfterRunMigrations(t *testing.T) {
	db := setupDB(t)

	expected := []string{"config", "users", "sessions", "api_keys"}
	for _, name := range expected {
		var count int
		err := db.QueryRow(
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name,
		).Scan(&count)
		if err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("table %q not found after migrations", name)
		}
	}
}

func TestDB_RunMigrationsIsIdempotent(t *testing.T) {
	db := setupDB(t)
	if err := runMigrations(db); err != nil {
		t.Fatal(err)
	}
	// Second run should not error.
	if err := runMigrations(db); err != nil {
		t.Fatalf("migrations not idempotent: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Config CRUD
// ---------------------------------------------------------------------------

func TestConfig_SetAndGet(t *testing.T) {
	db := setupDB(t)

	err := SetConfig(db, "test_key", "test_value")
	if err != nil {
		t.Fatal(err)
	}

	val, err := GetConfig(db, "test_key")
	if err != nil {
		t.Fatal(err)
	}
	if val != "test_value" {
		t.Errorf("expected test_value, got %q", val)
	}
}

func TestConfig_GetMissingReturnsEmpty(t *testing.T) {
	db := setupDB(t)

	val, err := GetConfig(db, "nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	if val != "" {
		t.Errorf("expected empty string for missing key, got %q", val)
	}
}

func TestConfig_UpsertOverwrites(t *testing.T) {
	db := setupDB(t)

	SetConfig(db, "key", "original")
	SetConfig(db, "key", "updated")

	val, err := GetConfig(db, "key")
	if err != nil {
		t.Fatal(err)
	}
	if val != "updated" {
		t.Errorf("expected updated, got %q", val)
	}
}

func TestConfig_SetEmptyValue(t *testing.T) {
	db := setupDB(t)

	err := SetConfig(db, "empty_key", "")
	if err != nil {
		t.Fatal(err)
	}

	val, err := GetConfig(db, "empty_key")
	if err != nil {
		t.Fatal(err)
	}
	if val != "" {
		t.Errorf("expected empty, got %q", val)
	}
}

func TestConfig_GetAllConfig(t *testing.T) {
	db := setupDB(t)

	SetConfig(db, "k1", "v1")
	SetConfig(db, "k2", "v2")

	cfg, err := GetAllConfig(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(cfg))
	}
	if cfg["k1"] != "v1" {
		t.Errorf("expected v1, got %q", cfg["k1"])
	}
	if cfg["k2"] != "v2" {
		t.Errorf("expected v2, got %q", cfg["k2"])
	}
}

func TestConfig_GetAllConfigEmpty(t *testing.T) {
	db := setupDB(t)

	cfg, err := GetAllConfig(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg) != 0 {
		t.Errorf("expected empty map, got %d entries", len(cfg))
	}
}

// ---------------------------------------------------------------------------
// Users CRUD
// ---------------------------------------------------------------------------

func TestUsers_CreateAndGetByID(t *testing.T) {
	db := setupDB(t)

	id, err := CreateUser(db, "alice", []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Fatalf("expected positive ID, got %d", id)
	}

	user, err := GetUserByID(db, id)
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "alice" {
		t.Errorf("expected alice, got %q", user.Username)
	}
}

func TestUsers_CreateAndGetByUsername(t *testing.T) {
	db := setupDB(t)

	_, err := CreateUser(db, "bob", []byte("hash2"))
	if err != nil {
		t.Fatal(err)
	}

	user, err := GetUserByUsername(db, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "bob" {
		t.Errorf("expected bob, got %q", user.Username)
	}
}

func TestUsers_GetByIDNotFound(t *testing.T) {
	db := setupDB(t)

	_, err := GetUserByID(db, 999)
	if err != sql.ErrNoRows {
		t.Errorf("expected sql.ErrNoRows, got %v", err)
	}
}

func TestUsers_GetByUsernameNotFound(t *testing.T) {
	db := setupDB(t)

	_, err := GetUserByUsername(db, "nobody")
	if err != sql.ErrNoRows {
		t.Errorf("expected sql.ErrNoRows, got %v", err)
	}
}

func TestUsers_DuplicateUsername(t *testing.T) {
	db := setupDB(t)

	_, err := CreateUser(db, "alice", []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = CreateUser(db, "alice", []byte("hash2"))
	if err == nil {
		t.Fatal("expected error for duplicate username")
	}
}

func TestUsers_UserExistsFalseInitially(t *testing.T) {
	db := setupDB(t)

	exists, err := UserExists(db)
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Error("expected false before any user is created")
	}
}

func TestUsers_UserExistsTrueAfterCreation(t *testing.T) {
	db := setupDB(t)

	CreateUser(db, "charlie", []byte("hash"))

	exists, err := UserExists(db)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Error("expected true after user creation")
	}
}

func TestUsers_CreatedAtIsPopulated(t *testing.T) {
	db := setupDB(t)

	id, err := CreateUser(db, "tim", []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}

	user, err := GetUserByID(db, id)
	if err != nil {
		t.Fatal(err)
	}
	if user.CreatedAt.IsZero() {
		t.Error("expected created_at to be populated")
	}
}

// ---------------------------------------------------------------------------
// Sessions CRUD
// ---------------------------------------------------------------------------

func TestSessions_CreateAndGet(t *testing.T) {
	db := setupDB(t)

	userID := createTestUser(t, db)
	expiresAt := time.Now().Add(1 * time.Hour)

	err := CreateSession(db, "test-token", userID, expiresAt)
	if err != nil {
		t.Fatal(err)
	}

	session, err := GetSession(db, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if session.Token != "test-token" {
		t.Errorf("expected test-token, got %q", session.Token)
	}
	if session.UserID != userID {
		t.Errorf("expected userID %d, got %d", userID, session.UserID)
	}
}

func TestSessions_GetExpiredSession(t *testing.T) {
	db := setupDB(t)

	userID := createTestUser(t, db)
	expiresAt := time.Now().Add(-1 * time.Hour) // Already expired

	err := CreateSession(db, "expired-token", userID, expiresAt)
	if err != nil {
		t.Fatal(err)
	}

	session, err := GetSession(db, "expired-token")
	if err != nil {
		t.Fatal(err)
	}
	if !session.ExpiresAt.Before(time.Now()) {
		t.Error("expected session to be expired")
	}
}

func TestSessions_GetInvalidToken(t *testing.T) {
	db := setupDB(t)

	_, err := GetSession(db, "nonexistent")
	if err != sql.ErrNoRows {
		t.Errorf("expected sql.ErrNoRows, got %v", err)
	}
}

func TestSessions_Delete(t *testing.T) {
	db := setupDB(t)

	userID := createTestUser(t, db)
	CreateSession(db, "delete-me", userID, time.Now().Add(1*time.Hour))

	err := DeleteSession(db, "delete-me")
	if err != nil {
		t.Fatal(err)
	}

	_, err = GetSession(db, "delete-me")
	if err != sql.ErrNoRows {
		t.Errorf("expected ErrNoRows after delete, got %v", err)
	}
}

func TestSessions_DeleteNonexistent(t *testing.T) {
	db := setupDB(t)

	err := DeleteSession(db, "never-existed")
	if err != nil {
		t.Errorf("expected no error deleting nonexistent session, got %v", err)
	}
}

func TestSessions_DeleteExpiredSessions(t *testing.T) {
	db := setupDB(t)

	userID := createTestUser(t, db)
	CreateSession(db, "expired", userID, time.Now().Add(-1*time.Hour))
	CreateSession(db, "valid", userID, time.Now().Add(1*time.Hour))

	n, err := DeleteExpiredSessions(db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("expected 1 deleted session, got %d", n)
	}

	// Valid session should still exist.
	_, err = GetSession(db, "valid")
	if err != nil {
		t.Errorf("valid session should still exist: %v", err)
	}

	// Expired session should be gone.
	_, err = GetSession(db, "expired")
	if err != sql.ErrNoRows {
		t.Errorf("expected ErrNoRows for expired session, got %v", err)
	}
}

func TestSessions_DeleteExpiredNoExpired(t *testing.T) {
	db := setupDB(t)

	userID := createTestUser(t, db)
	CreateSession(db, "fresh", userID, time.Now().Add(1*time.Hour))

	n, err := DeleteExpiredSessions(db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("expected 0 deleted, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// API Keys CRUD
// ---------------------------------------------------------------------------

func TestAPIKeys_CreateAndGetByHash(t *testing.T) {
	db := setupDB(t)

	now := time.Now().Add(24 * time.Hour)
	id, err := CreateAPIKey(db, "abc123hash", "test-key", &now)
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Fatalf("expected positive ID, got %d", id)
	}

	key, err := GetAPIKeyByHash(db, "abc123hash")
	if err != nil {
		t.Fatal(err)
	}
	if key.Label != "test-key" {
		t.Errorf("expected test-key, got %q", key.Label)
	}
	if key.KeyHash != "abc123hash" {
		t.Errorf("expected abc123hash, got %q", key.KeyHash)
	}
	if key.ExpiresAt == nil {
		t.Error("expected non-nil ExpiresAt")
	}
}

func TestAPIKeys_CreateWithNullExpiry(t *testing.T) {
	db := setupDB(t)

	_, err := CreateAPIKey(db, "never-expires", "permanent", nil)
	if err != nil {
		t.Fatal(err)
	}

	key, err := GetAPIKeyByHash(db, "never-expires")
	if err != nil {
		t.Fatal(err)
	}
	if key.ExpiresAt != nil {
		t.Error("expected nil ExpiresAt for permanent key")
	}
}

func TestAPIKeys_GetByHashNotFound(t *testing.T) {
	db := setupDB(t)

	_, err := GetAPIKeyByHash(db, "nohash")
	if err != sql.ErrNoRows {
		t.Errorf("expected sql.ErrNoRows, got %v", err)
	}
}

func TestAPIKeys_ListKeys(t *testing.T) {
	db := setupDB(t)

	CreateAPIKey(db, "hash1", "key1", nil)
	CreateAPIKey(db, "hash2", "key2", nil)

	keys, err := ListAPIKeys(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Fatalf("expected 2 keys, got %d", len(keys))
	}
}

func TestAPIKeys_ListKeysEmpty(t *testing.T) {
	db := setupDB(t)

	keys, err := ListAPIKeys(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Errorf("expected 0 keys, got %d", len(keys))
	}
}

func TestAPIKeys_Delete(t *testing.T) {
	db := setupDB(t)

	id, err := CreateAPIKey(db, "delete-me", "deletable", nil)
	if err != nil {
		t.Fatal(err)
	}

	err = DeleteAPIKey(db, id)
	if err != nil {
		t.Fatal(err)
	}

	_, err = GetAPIKeyByHash(db, "delete-me")
	if err != sql.ErrNoRows {
		t.Errorf("expected ErrNoRows after delete, got %v", err)
	}
}

func TestAPIKeys_DeleteNonexistent(t *testing.T) {
	db := setupDB(t)

	err := DeleteAPIKey(db, 999)
	if err != nil {
		t.Errorf("expected no error deleting nonexistent key, got %v", err)
	}
}

func TestAPIKeys_DuplicateHash(t *testing.T) {
	db := setupDB(t)

	_, err := CreateAPIKey(db, "unique-hash", "first", nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = CreateAPIKey(db, "unique-hash", "second", nil)
	if err == nil {
		t.Fatal("expected error for duplicate key hash")
	}
}

func TestAPIKeys_ListOrderedByID(t *testing.T) {
	db := setupDB(t)

	CreateAPIKey(db, "hash-a", "alpha", nil)
	CreateAPIKey(db, "hash-b", "beta", nil)

	keys, err := ListAPIKeys(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) >= 2 {
		if keys[0].ID >= keys[1].ID {
			t.Error("expected keys ordered by ID ascending")
		}
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func createTestUser(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("testpass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	id, err := CreateUser(db, "testuser", hash)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
