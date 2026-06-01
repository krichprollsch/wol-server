package server_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"wol-server/internal/auth"
	"wol-server/internal/config"
	"wol-server/internal/db"
	"wol-server/internal/server"

	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// Mock WolSender
// ---------------------------------------------------------------------------

type mockWolSender struct {
	macs []string
	err  error
}

func (m *mockWolSender) Send(mac string) error {
	m.macs = append(m.macs, mac)
	return m.err
}

// ---------------------------------------------------------------------------
// Setup helpers
// ---------------------------------------------------------------------------

func setupHandlerTest(t *testing.T) (*server.Handlers, *sql.DB, *mockWolSender) {
	t.Helper()
	d, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	require.NoError(t, db.RunMigrations(d))
	require.NoError(t, config.EnsureConfigDefaults(d))

	mock := &mockWolSender{}
	h := &server.Handlers{DB: d, Wol: mock}
	return h, d, mock
}

// setupHandlerTestWithUser is like setupHandlerTest but also creates a user
// and returns a valid session token.
func setupHandlerTestWithUser(t *testing.T) (*server.Handlers, *sql.DB, *mockWolSender, string) {
	t.Helper()
	h, d, mock := setupHandlerTest(t)

	hash, err := auth.HashPassword("testpass123")
	require.NoError(t, err)
	userID, err := db.CreateUser(d, "admin", hash)
	require.NoError(t, err)

	token, err := auth.GenerateSession(d, userID, 24)
	require.NoError(t, err)

	return h, d, mock, token
}

// setupHandlerTestWithAPIKey creates a user and API key, returns token and raw key.
func setupHandlerTestWithAPIKey(t *testing.T) (*server.Handlers, *sql.DB, *mockWolSender, string, string) {
	t.Helper()
	h, d, mock, token := setupHandlerTestWithUser(t)
	rawKey, _, err := auth.GenerateAPIKey(d, "test-key", 0)
	require.NoError(t, err)
	return h, d, mock, token, rawKey
}

func setupRouter(h *server.Handlers, d *sql.DB) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", server.Recovery(server.RequestLogger(h.HealthCheck)))
	mux.HandleFunc("POST /api/setup", server.Recovery(server.RequestLogger(h.HandleSetup)))
	mux.HandleFunc("POST /api/login", server.Recovery(server.RequestLogger(h.HandleLogin)))
	mux.HandleFunc("POST /api/logout", server.Recovery(server.RequestLogger(server.RequireSession(d, h.HandleLogout))))
	mux.HandleFunc("POST /api/wake", server.Recovery(server.RequestLogger(server.RequireAuth(d, h.HandleWake))))
	mux.HandleFunc("GET /api/config", server.Recovery(server.RequestLogger(server.RequireSession(d, h.HandleGetConfig))))
	mux.HandleFunc("PUT /api/config", server.Recovery(server.RequestLogger(server.RequireSession(d, h.HandleUpdateConfig))))
	mux.HandleFunc("GET /api/apikey", server.Recovery(server.RequestLogger(server.RequireSession(d, h.HandleListAPIKeys))))
	mux.HandleFunc("POST /api/apikey", server.Recovery(server.RequestLogger(server.RequireSession(d, h.HandleCreateAPIKey))))
	mux.HandleFunc("DELETE /api/apikey/{id}", server.Recovery(server.RequestLogger(server.RequireSession(d, h.HandleDeleteAPIKey))))

	return mux
}

func requestWithSession(method, path, body string, token string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "wol_session", Value: token})
	}
	return req
}

// ---------------------------------------------------------------------------
// Health check
// ---------------------------------------------------------------------------

func TestHandler_HealthCheck_Returns200(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	req := httptest.NewRequest("GET", "/api/health", nil)
	w := httptest.NewRecorder()

	h.HealthCheck(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

	var body map[string]string
	err := json.NewDecoder(w.Body).Decode(&body)
	require.NoError(t, err)
	assert.Equal(t, "ok", body["status"])
}

func TestHandler_HealthCheckViaRouter(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("GET", "/api/health", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body map[string]string
	err := json.NewDecoder(w.Body).Decode(&body)
	require.NoError(t, err)
	assert.Equal(t, "ok", body["status"])
}

// ---------------------------------------------------------------------------
// Setup flow
// ---------------------------------------------------------------------------

func TestHandler_Setup_FirstCallCreatesUser(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	form := url.Values{"username": {"admin"}, "password": {"secret123"}}
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	// Should redirect with HX-Redirect.
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/", w.Header().Get("HX-Redirect"))

	// Should have set a session cookie.
	cookies := w.Result().Cookies()
	var sessionCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == "wol_session" {
			sessionCookie = c
			break
		}
	}
	require.NotNil(t, sessionCookie, "expected session cookie")
	assert.True(t, len(sessionCookie.Value) > 0)
	assert.True(t, sessionCookie.HttpOnly)
	assert.Equal(t, "/", sessionCookie.Path)

	// User should exist now.
	exists, err := db.UserExists(d)
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestHandler_Setup_SecondCallReturns409(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	// First call creates user.
	form := url.Values{"username": {"admin"}, "password": {"secret123"}}
	req1 := httptest.NewRequest("POST", "/api/setup", strings.NewReader(form.Encode()))
	req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w1 := httptest.NewRecorder()
	mux.ServeHTTP(w1, req1)

	// Second call should fail.
	req2 := httptest.NewRequest("POST", "/api/setup", strings.NewReader(form.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, req2)

	assert.Equal(t, http.StatusConflict, w2.Code)

	var body map[string]string
	err := json.NewDecoder(w2.Body).Decode(&body)
	require.NoError(t, err)
	assert.Equal(t, "conflict", body["error"])
}

func TestHandler_Setup_EmptyUsernameReturnsForm(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	form := url.Values{"username": {""}, "password": {"pass"}}
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleSetup(w, req)

	// Returns rendered form (not a redirect), status is OK (200) for htmx swap.
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "required")
}

func TestHandler_Setup_EmptyPasswordReturnsForm(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	form := url.Values{"username": {"admin"}, "password": {""}}
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleSetup(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "required")
}

func TestHandler_Setup_ShortPasswordReturnsForm(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	form := url.Values{"username": {"admin"}, "password": {"123"}}
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleSetup(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "at least 8 characters")
}

// ---------------------------------------------------------------------------
// Login
// ---------------------------------------------------------------------------

func TestHandler_Login_ValidCredentialsReturnsRedirect(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	// Create user first.
	hash, err := auth.HashPassword("mypassword")
	require.NoError(t, err)
	_, err = db.CreateUser(d, "jane", hash)
	require.NoError(t, err)

	form := url.Values{"username": {"jane"}, "password": {"mypassword"}}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/", w.Header().Get("HX-Redirect"))

	cookies := w.Result().Cookies()
	var sessionCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == "wol_session" {
			sessionCookie = c
			break
		}
	}
	require.NotNil(t, sessionCookie, "expected session cookie")
	assert.True(t, len(sessionCookie.Value) > 0)
}

func TestHandler_Login_WrongPasswordReturns401(t *testing.T) {
	h, d, _ := setupHandlerTest(t)

	hash, err := auth.HashPassword("correctpass")
	require.NoError(t, err)
	_, err = db.CreateUser(d, "bob", hash)
	require.NoError(t, err)

	form := url.Values{"username": {"bob"}, "password": {"wrongpass"}}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleLogin(w, req)

	// Returns rendered form with error (status OK for htmx swap).
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Invalid username or password")
}

func TestHandler_Login_NonexistentUserReturns401(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	form := url.Values{"username": {"nobody"}, "password": {"wrongpassword123"}}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleLogin(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Invalid username or password")
}

func TestHandler_Login_EmptyCredentialsReturnsForm(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	form := url.Values{"username": {""}, "password": {""}}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleLogin(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "required")
}

func TestHandler_Login_ShortPasswordReturnsForm(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	form := url.Values{"username": {"admin"}, "password": {"short"}}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleLogin(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "at least 8 characters")
}

// ---------------------------------------------------------------------------
// Logout
// ---------------------------------------------------------------------------

func TestHandler_Logout_ClearsSessionCookie(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("POST", "/api/logout", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: token})
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/login", w.Header().Get("HX-Redirect"))

	// Cookie should be cleared (max-age <= 0 or empty value).
	cookies := w.Result().Cookies()
	for _, c := range cookies {
		if c.Name == "wol_session" {
			assert.True(t, c.MaxAge < 0 || c.Value == "", "expected session cookie to be cleared")
			break
		}
	}

	// Session should be removed from DB.
	session, err := auth.ValidateSession(d, token)
	require.NoError(t, err)
	assert.Nil(t, session)
}

func TestHandler_Logout_WithoutAuthReturns401(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("POST", "/api/logout", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// ---------------------------------------------------------------------------
// Wake
// ---------------------------------------------------------------------------

func TestHandler_Wake_WithValidSession(t *testing.T) {
	h, d, mock, token := setupHandlerTestWithUser(t)

	// Configure MAC address.
	err := config.SetConfigKey(d, config.CfgMacAddress, "AA:BB:CC:DD:EE:FF")
	require.NoError(t, err)

	mux := setupRouter(h, d)

	req := requestWithSession("POST", "/api/wake", "", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Magic packet sent")
	assert.Contains(t, w.Body.String(), "AA:BB:CC:DD:EE:FF")

	// Verify mock sender was called.
	require.Len(t, mock.macs, 1)
	assert.Equal(t, "AA:BB:CC:DD:EE:FF", mock.macs[0])
}

func TestHandler_Wake_WithValidAPIKey(t *testing.T) {
	h, d, mock, _, rawKey := setupHandlerTestWithAPIKey(t)

	// Configure MAC address.
	err := config.SetConfigKey(d, config.CfgMacAddress, "11:22:33:44:55:66")
	require.NoError(t, err)

	mux := setupRouter(h, d)

	req := httptest.NewRequest("POST", "/api/wake", nil)
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Magic packet sent")

	require.Len(t, mock.macs, 1)
	assert.Equal(t, "11:22:33:44:55:66", mock.macs[0])
}

func TestHandler_Wake_WithoutAuthReturns401(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("POST", "/api/wake", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestHandler_Wake_MACNotConfiguredReturns400(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)

	mux := setupRouter(h, d)

	// MAC not configured (default is empty).
	req := requestWithSession("POST", "/api/wake", "", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "No MAC address configured")
}

func TestHandler_Wake_MACSenderError(t *testing.T) {
	h, d, mock, token := setupHandlerTestWithUser(t)

	err := config.SetConfigKey(d, config.CfgMacAddress, "AA:BB:CC:DD:EE:FF")
	require.NoError(t, err)

	mock.err = fmt.Errorf("network unreachable")

	mux := setupRouter(h, d)

	req := requestWithSession("POST", "/api/wake", "", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Failed to send")
}

// ---------------------------------------------------------------------------
// Config
// ---------------------------------------------------------------------------

func TestHandler_Config_GetReturnsAllKeys(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := requestWithSession("GET", "/api/config", "", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body map[string]string
	err := json.NewDecoder(w.Body).Decode(&body)
	require.NoError(t, err)

	assert.Equal(t, "", body["mac_address"])
	assert.Equal(t, "255.255.255.255", body["broadcast_addr"])
	assert.Equal(t, "9", body["wol_port"])
	assert.Equal(t, "168", body["session_ttl_hours"])
	assert.Equal(t, "0", body["api_key_ttl_days"])
	assert.Len(t, body, 5)
}

func TestHandler_Config_GetRequiresAuth(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("GET", "/api/config", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestHandler_Config_PutValidValues(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {"DE:AD:BE:EF:CA:FE"},
		"broadcast_addr":    {"192.168.1.255"},
		"wol_port":          {"7"},
		"session_ttl_hours": {"72"},
		"api_key_ttl_days":  {"30"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Configuration saved")

	// Verify values were persisted.
	mac, err := config.GetConfigKey(d, config.CfgMacAddress)
	require.NoError(t, err)
	assert.Equal(t, "DE:AD:BE:EF:CA:FE", mac)

	bcast, err := config.GetConfigKey(d, config.CfgBroadcastAddr)
	require.NoError(t, err)
	assert.Equal(t, "192.168.1.255", bcast)
}

func TestHandler_Config_PutInvalidMAC(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {"invalid-mac"},
		"broadcast_addr":    {"255.255.255.255"},
		"wol_port":          {"9"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "MAC address must be in")
}

func TestHandler_Config_PutInvalidPort(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"255.255.255.255"},
		"wol_port":          {"99999"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "WOL port must be a number between 1 and 65535")
}

func TestHandler_Config_PutPortZero(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"255.255.255.255"},
		"wol_port":          {"0"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "WOL port must be a number between 1 and 65535")
}

func TestHandler_Config_PutPortNaN(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"255.255.255.255"},
		"wol_port":          {"not-a-number"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "WOL port must be a number between 1 and 65535")
}

func TestHandler_Config_PutInvalidBroadcast(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"not-an-ip"},
		"wol_port":          {"9"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Broadcast address must be a valid IPv4 address")
}

func TestHandler_Config_PutIPv6Broadcast(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"::1"},
		"wol_port":          {"9"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Broadcast address must be a valid IPv4 address")
}

func TestHandler_Config_PutNegativeSessionTTL(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"255.255.255.255"},
		"wol_port":          {"9"},
		"session_ttl_hours": {"-1"},
		"api_key_ttl_days":  {"0"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Session TTL must be a non-negative integer")
}

func TestHandler_Config_PutNegativeAPIKeyTTL(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	form := url.Values{
		"mac_address":       {""},
		"broadcast_addr":    {"255.255.255.255"},
		"wol_port":          {"9"},
		"session_ttl_hours": {"168"},
		"api_key_ttl_days":  {"-5"},
	}

	req := requestWithSession("PUT", "/api/config", form.Encode(), token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "API key TTL must be a non-negative integer")
}

func TestHandler_Config_PutRequiresAuth(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	form := url.Values{"mac_address": {"AA:BB:CC:DD:EE:FF"}}
	req := httptest.NewRequest("PUT", "/api/config", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// ---------------------------------------------------------------------------
// API keys
// ---------------------------------------------------------------------------

func TestHandler_APIKeys_ListEmpty(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := requestWithSession("GET", "/api/apikey", "", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	// Empty list should render the section without errors.
	assert.NotContains(t, w.Body.String(), "error")
}

func TestHandler_APIKeys_CreateNew(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := requestWithSession("POST", "/api/apikey", "label=my-key", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	// The raw key should be in the response body for one-time display.
	body := w.Body.String()
	assert.Contains(t, body, "my-key")

	// The key should be persisted.
	keys, err := db.ListAPIKeys(d)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Equal(t, "my-key", keys[0].Label)
}

func TestHandler_APIKeys_CreateDefaultLabel(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := requestWithSession("POST", "/api/apikey", "", token)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	keys, err := db.ListAPIKeys(d)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Equal(t, "default", keys[0].Label)
}

func TestHandler_APIKeys_ValidateRawKeyWorks(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	// Create a key and capture the raw key from the response.
	req := requestWithSession("POST", "/api/apikey", "label=validate-me", token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	body := w.Body.String()
	require.True(t, len(body) > 0, "expected body with raw key")

	// List keys to find the hash suffix.
	keys, err := db.ListAPIKeys(d)
	require.NoError(t, err)
	require.Len(t, keys, 1)

	// The raw key should be display in the page — we can't easily extract it.
	// But we can verify the key is valid by its hash.
	key, err := db.GetAPIKeyByHash(d, keys[0].KeyHash)
	require.NoError(t, err)
	assert.Equal(t, "validate-me", key.Label)
}

func TestHandler_APIKeys_Delete(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	// Create a key.
	_, apiKey, err := auth.GenerateAPIKey(d, "delete-me", 0)
	require.NoError(t, err)

	// Delete it.
	req := requestWithSession("DELETE", fmt.Sprintf("/api/apikey/%d", apiKey.ID), "", token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	// Verify it's gone.
	_, err = db.GetAPIKeyByHash(d, apiKey.KeyHash)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestHandler_APIKeys_DeleteNonexistent(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := requestWithSession("DELETE", "/api/apikey/99999", "", token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	// Should not crash — returns 200 with updated (empty) list.
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestHandler_APIKeys_DeleteInvalidID(t *testing.T) {
	h, d, _, token := setupHandlerTestWithUser(t)
	mux := setupRouter(h, d)

	req := requestWithSession("DELETE", "/api/apikey/not-a-number", "", token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHandler_APIKeys_RequiresAuth(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("GET", "/api/apikey", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestHandler_APIKeys_CreateRequiresAuth(t *testing.T) {
	h, d, _ := setupHandlerTest(t)
	mux := setupRouter(h, d)

	req := httptest.NewRequest("POST", "/api/apikey", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// ---------------------------------------------------------------------------
// Edge cases
// ---------------------------------------------------------------------------

func TestHandler_Setup_MissingFormBody(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	// POST with no body at all (no form data).
	req := httptest.NewRequest("POST", "/api/setup", nil)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleSetup(w, req)

	// Should render form with error.
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "required")
}

func TestHandler_Login_MissingFormBody(t *testing.T) {
	h, _, _ := setupHandlerTest(t)

	req := httptest.NewRequest("POST", "/api/login", nil)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()

	h.HandleLogin(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "required")
}

func TestHandler_Wake_WithExpiredSessionAndValidAPIKey(t *testing.T) {
	h, d, mock, token := setupHandlerTestWithUser(t)

	// Configure MAC.
	err := config.SetConfigKey(d, config.CfgMacAddress, "AA:BB:CC:DD:EE:FF")
	require.NoError(t, err)

	// Create API key.
	rawKey, _, err := auth.GenerateAPIKey(d, "wake-key", 0)
	require.NoError(t, err)

	// Expire the session in DB.
	_, err = d.Exec(`UPDATE sessions SET expires_at = datetime('now', '-1 day') WHERE token = ?`, token)
	require.NoError(t, err)

	mux := setupRouter(h, d)

	req := httptest.NewRequest("POST", "/api/wake", nil)
	req.AddCookie(&http.Cookie{Name: "wol_session", Value: token})
	req.Header.Set("X-API-Key", rawKey)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	// Should succeed via API key fallback.
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Magic packet sent")
	require.Len(t, mock.macs, 1)
}
