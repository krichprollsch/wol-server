package server_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"wol-server/internal/auth"
	"wol-server/internal/config"
	"wol-server/internal/db"
	"wol-server/internal/server"

	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func setupMiddlewareDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	require.NoError(t, db.RunMigrations(d))
	require.NoError(t, config.EnsureConfigDefaults(d))
	return d
}

func createSessionForMiddleware(t *testing.T, d *sql.DB) (token string, userID int64) {
	t.Helper()
	hash, err := auth.HashPassword("testpass")
	require.NoError(t, err)
	userID, err = db.CreateUser(d, "middlewareuser", hash)
	require.NoError(t, err)
	token, err = auth.GenerateSession(d, userID, 24)
	require.NoError(t, err)
	return token, userID
}

func createAPIKeyForMiddleware(t *testing.T, d *sql.DB) string {
	t.Helper()
	raw, _, err := auth.GenerateAPIKey(d, "middleware-key", 0)
	require.NoError(t, err)
	return raw
}

// makeAPIKeyExpired updates an existing API key's expires_at to the past.
func makeAPIKeyExpired(t *testing.T, d *sql.DB, rawKey string) {
	t.Helper()
	hash := sha256HexTest(rawKey)
	_, err := d.Exec(`UPDATE api_keys SET expires_at = datetime('now', '-1 day') WHERE key_hash = ?`, hash)
	require.NoError(t, err)
}

func sha256HexTest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func okHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}
}

// ---------------------------------------------------------------------------
// RequireSession
// ---------------------------------------------------------------------------

func TestRequireSession_ValidCookie_Passes(t *testing.T) {
	d := setupMiddlewareDB(t)
	token, _ := createSessionForMiddleware(t, d)

	handler := server.RequireSession(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: token})
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}

func TestRequireSession_MissingCookie_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	handler := server.RequireSession(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireSession_ExpiredCookie_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	hash, err := auth.HashPassword("test")
	require.NoError(t, err)
	userID, err := db.CreateUser(d, "expireduser", hash)
	require.NoError(t, err)
	err = db.CreateSession(d, "expired-token", userID, time.Now().Add(-1*time.Hour))
	require.NoError(t, err)

	handler := server.RequireSession(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: "expired-token"})
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireSession_GarbageCookie_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	handler := server.RequireSession(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: "some-garbage-not-a-token"})
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireSession_SetsUserIDInContext(t *testing.T) {
	d := setupMiddlewareDB(t)
	token, userID := createSessionForMiddleware(t, d)

	var capturedUserID int64
	checkHandler := func(w http.ResponseWriter, r *http.Request) {
		capturedUserID = server.GetUserID(r.Context())
		w.WriteHeader(http.StatusOK)
	}

	handler := server.RequireSession(d, checkHandler)

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: token})
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, userID, capturedUserID)
}

// ---------------------------------------------------------------------------
// RequireAPIKey
// ---------------------------------------------------------------------------

func TestRequireAPIKey_ValidKey_Passes(t *testing.T) {
	d := setupMiddlewareDB(t)
	rawKey := createAPIKeyForMiddleware(t, d)

	handler := server.RequireAPIKey(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}

func TestRequireAPIKey_MissingHeader_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	handler := server.RequireAPIKey(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireAPIKey_WrongKey_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)
	createAPIKeyForMiddleware(t, d)

	handler := server.RequireAPIKey(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("X-API-Key", "wrong-key-that-does-not-exist")
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireAPIKey_ExpiredKey_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	rawKey := createAPIKeyForMiddleware(t, d)
	makeAPIKeyExpired(t, d, rawKey)

	handler := server.RequireAPIKey(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireAPIKey_EmptyHeader_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	handler := server.RequireAPIKey(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("X-API-Key", "")
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireAPIKey_SetsAPIKeyIDInContext(t *testing.T) {
	d := setupMiddlewareDB(t)
	rawKey := createAPIKeyForMiddleware(t, d)

	var capturedKeyID int64
	checkHandler := func(w http.ResponseWriter, r *http.Request) {
		capturedKeyID = server.GetAPIKeyID(r.Context())
		w.WriteHeader(http.StatusOK)
	}

	handler := server.RequireAPIKey(d, checkHandler)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, capturedKeyID > 0, "expected positive API key ID")
}

// ---------------------------------------------------------------------------
// RequireAuth (session-first, then API key fallback)
// ---------------------------------------------------------------------------

func TestRequireAuth_ValidSession_Passes(t *testing.T) {
	d := setupMiddlewareDB(t)
	token, _ := createSessionForMiddleware(t, d)

	handler := server.RequireAuth(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: token})
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestRequireAuth_ValidAPIKey_Passes(t *testing.T) {
	d := setupMiddlewareDB(t)
	rawKey := createAPIKeyForMiddleware(t, d)

	handler := server.RequireAuth(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestRequireAuth_BothAbsent_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	handler := server.RequireAuth(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireAuth_ExpiredSessionWithValidAPIKey_FallsThroughAndPasses(t *testing.T) {
	d := setupMiddlewareDB(t)
	rawKey := createAPIKeyForMiddleware(t, d)

	hash, err := auth.HashPassword("test")
	require.NoError(t, err)
	userID, err := db.CreateUser(d, "fallthroughuser", hash)
	require.NoError(t, err)
	err = db.CreateSession(d, "expired-token", userID, time.Now().Add(-1*time.Hour))
	require.NoError(t, err)

	handler := server.RequireAuth(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: "expired-token"})
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestRequireAuth_ExpiredSessionWithoutAPIKey_Returns401(t *testing.T) {
	d := setupMiddlewareDB(t)

	hash, err := auth.HashPassword("test")
	require.NoError(t, err)
	userID, err := db.CreateUser(d, "expiredonlyuser", hash)
	require.NoError(t, err)
	err = db.CreateSession(d, "expired-token", userID, time.Now().Add(-1*time.Hour))
	require.NoError(t, err)

	handler := server.RequireAuth(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: "expired-token"})
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRequireAuth_GarbageCookieWithValidAPIKey_FallsThrough(t *testing.T) {
	d := setupMiddlewareDB(t)
	rawKey := createAPIKeyForMiddleware(t, d)

	handler := server.RequireAuth(d, okHandler())

	req := httptest.NewRequest("GET", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: "garbage"})
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

// ---------------------------------------------------------------------------
// Recovery middleware
// ---------------------------------------------------------------------------

func TestRecovery_CatchesPanicAndReturns500(t *testing.T) {
	panicHandler := func(w http.ResponseWriter, r *http.Request) {
		panic("something went wrong")
	}

	handler := server.Recovery(panicHandler)

	req := httptest.NewRequest("GET", "/panic", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestRecovery_NormalHandlerPassesThrough(t *testing.T) {
	handler := server.Recovery(okHandler())

	req := httptest.NewRequest("GET", "/normal", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}

func TestRecovery_ResponseWrittenBeforePanic(t *testing.T) {
	panicHandler := func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("partial"))
		panic("boom")
	}

	handler := server.Recovery(panicHandler)

	req := httptest.NewRequest("GET", "/panic2", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	// Once headers/data are written, status cannot be changed — recovery logs but
	// the original 200 status stands. This is Go http.ResponseWriter behavior.
	assert.Equal(t, http.StatusOK, w.Code)
}

// ---------------------------------------------------------------------------
// RequestLogger middleware
// ---------------------------------------------------------------------------

func TestRequestLogger_DoesNotPanic(t *testing.T) {
	handler := server.RequestLogger(okHandler())

	req := httptest.NewRequest("GET", "/log-test", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}

func TestRequestLogger_CapturesStatus(t *testing.T) {
	notFoundHandler := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("not found"))
	}

	handler := server.RequestLogger(notFoundHandler)

	req := httptest.NewRequest("GET", "/notfound", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestRequestLogger_ChainedWithRecovery(t *testing.T) {
	inner := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("chained"))
	}

	handler := server.Recovery(server.RequestLogger(inner))

	req := httptest.NewRequest("GET", "/chain", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "chained", w.Body.String())
}

// ---------------------------------------------------------------------------
// Context helpers
// ---------------------------------------------------------------------------

func TestContextHelpers_SetGetUserID(t *testing.T) {
	ctx := context.Background()

	assert.Equal(t, int64(0), server.GetUserID(ctx))

	ctx = server.SetUserID(ctx, 42)
	assert.Equal(t, int64(42), server.GetUserID(ctx))

	ctx = server.SetUserID(ctx, 100)
	assert.Equal(t, int64(100), server.GetUserID(ctx))
}

func TestContextHelpers_SetGetAPIKeyID(t *testing.T) {
	ctx := context.Background()

	assert.Equal(t, int64(0), server.GetAPIKeyID(ctx))

	ctx = server.SetAPIKeyID(ctx, 7)
	assert.Equal(t, int64(7), server.GetAPIKeyID(ctx))

	ctx = server.SetAPIKeyID(ctx, 99)
	assert.Equal(t, int64(99), server.GetAPIKeyID(ctx))
}

func TestContextHelpers_UserIDAndAPIKeyIDAreIndependent(t *testing.T) {
	ctx := context.Background()

	ctx = server.SetUserID(ctx, 10)
	ctx = server.SetAPIKeyID(ctx, 20)

	assert.Equal(t, int64(10), server.GetUserID(ctx))
	assert.Equal(t, int64(20), server.GetAPIKeyID(ctx))
}

// ---------------------------------------------------------------------------
// ResponseWriter wrapper (indirect via RequestLogger)
// ---------------------------------------------------------------------------

func TestRequestLogger_WriteHeaderCapturesCreated(t *testing.T) {
	handler := server.RequestLogger(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("created"))
	})

	req := httptest.NewRequest("POST", "/create", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
}
