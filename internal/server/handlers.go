package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"wol-server/internal/auth"
	"wol-server/internal/config"
	"wol-server/internal/db"
	"wol-server/internal/wol"
	"wol-server/views"
)

// ---------------------------------------------------------------------------
// Handlers — dependency injection via struct
// ---------------------------------------------------------------------------

// Handlers holds shared dependencies for all HTTP handlers.
type Handlers struct {
	DB  *sql.DB
	Wol wol.WolSender
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

var macRegex = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}$`)

// setSessionCookie writes the session cookie on the response.
func setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     "wol_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// clearSessionCookie removes the session cookie by setting max-age=0.
func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "wol_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// hxRedirect sets the HX-Redirect header for htmx client-side redirect.
func hxRedirect(w http.ResponseWriter, url string) {
	w.Header().Set("HX-Redirect", url)
}

// renderJSON writes a JSON response with the given status code.
func renderJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// renderComponent renders a templ component directly.
func renderComponent(ctx context.Context, w http.ResponseWriter, comp templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := comp.Render(ctx, w); err != nil {
		slog.Error("render component", "error", err)
	}
}

// ---------------------------------------------------------------------------
// Public endpoints
// ---------------------------------------------------------------------------

// HealthCheck returns a simple JSON health check.
func (h *Handlers) HealthCheck(w http.ResponseWriter, r *http.Request) {
	renderJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---------------------------------------------------------------------------
// Session auth endpoints
// ---------------------------------------------------------------------------

// HandleSetup creates the first admin user.
// POST /api/setup
func (h *Handlers) HandleSetup(w http.ResponseWriter, r *http.Request) {
	exists, err := db.UserExists(h.DB)
	if err != nil {
		slog.Error("setup: user exists check", "error", err)
		renderJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if exists {
		renderJSON(w, http.StatusConflict, map[string]string{"error": "conflict"})
		return
	}

	if err := r.ParseForm(); err != nil {
		renderComponent(r.Context(), w, views.SetupForm(views.SetupData{Error: "Invalid form data."}))
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")

	if username == "" || password == "" {
		renderComponent(r.Context(), w, views.SetupForm(views.SetupData{Error: "Username and password are required."}))
		return
	}

	if len(password) < 8 {
		renderComponent(r.Context(), w, views.SetupForm(views.SetupData{Error: "Password must be at least 8 characters."}))
		return
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		slog.Error("setup: hash password", "error", err)
		renderComponent(r.Context(), w, views.SetupForm(views.SetupData{Error: "Internal error."}))
		return
	}

	userID, err := db.CreateUser(h.DB, username, hash)
	if err != nil {
		slog.Error("setup: create user", "error", err)
		renderComponent(r.Context(), w, views.SetupForm(views.SetupData{Error: "Could not create user."}))
		return
	}

	ttlStr, err := config.GetConfigKey(h.DB, config.CfgSessionTTLHours)
	if err != nil {
		slog.Warn("read config", "key", config.CfgSessionTTLHours, "error", err)
	}
	ttl, _ := strconv.Atoi(ttlStr)
	if ttl <= 0 {
		ttl = 168 // default 7 days
	}

	token, err := auth.GenerateSession(h.DB, userID, ttl)
	if err != nil {
		slog.Error("setup: create session", "error", err)
		renderComponent(r.Context(), w, views.SetupForm(views.SetupData{Error: "Internal error."}))
		return
	}

	setSessionCookie(w, token)
	hxRedirect(w, "/")

	slog.Info("admin user created", "username", username)
}

// HandleLogin authenticates a user and creates a session.
// POST /api/login
func (h *Handlers) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		renderComponent(r.Context(), w, views.LoginForm(views.LoginData{Error: "Invalid form data."}))
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")

	if username == "" || password == "" {
		renderComponent(r.Context(), w, views.LoginForm(views.LoginData{Error: "Username and password are required."}))
		return
	}

	if len(password) < 8 {
		renderComponent(r.Context(), w, views.LoginForm(views.LoginData{Error: "Password must be at least 8 characters."}))
		return
	}

	user, err := db.GetUserByUsername(h.DB, username)
	if err != nil {
		slog.Warn("login: user not found", "username", username)
		renderComponent(r.Context(), w, views.LoginForm(views.LoginData{Error: "Invalid username or password."}))
		return
	}

	if !auth.CheckPassword(user.PasswordHash, password) {
		slog.Warn("login: invalid password", "username", username)
		renderComponent(r.Context(), w, views.LoginForm(views.LoginData{Error: "Invalid username or password."}))
		return
	}

	ttlStr, err := config.GetConfigKey(h.DB, config.CfgSessionTTLHours)
	if err != nil {
		slog.Warn("read config", "key", config.CfgSessionTTLHours, "error", err)
	}
	ttl, _ := strconv.Atoi(ttlStr)
	if ttl <= 0 {
		ttl = 168
	}

	token, err := auth.GenerateSession(h.DB, user.ID, ttl)
	if err != nil {
		slog.Error("login: create session", "error", err)
		renderComponent(r.Context(), w, views.LoginForm(views.LoginData{Error: "Internal error."}))
		return
	}

	setSessionCookie(w, token)
	hxRedirect(w, "/")

	slog.Info("user logged in", "username", username)
}

// HandleLogout clears the session and cookie.
// POST /api/logout
func (h *Handlers) HandleLogout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("wol_session")
	if err == nil && cookie.Value != "" {
		auth.RemoveSession(h.DB, cookie.Value)
	}
	clearSessionCookie(w)
	hxRedirect(w, "/login")

	slog.Info("user logged out", "user_id", GetUserID(r.Context()))
}

// ---------------------------------------------------------------------------
// Both auth methods
// ---------------------------------------------------------------------------

// HandleWake sends a WOL magic packet to the configured MAC address.
// POST /api/wake
func (h *Handlers) HandleWake(w http.ResponseWriter, r *http.Request) {
	mac, err := config.GetConfigKey(h.DB, config.CfgMacAddress)
	if err != nil {
		slog.Error("wake: get mac config", "error", err)
		renderComponent(r.Context(), w, views.WakeStatus(false, "Internal error."))
		return
	}
	if mac == "" {
		renderComponent(r.Context(), w, views.WakeStatus(false, "No MAC address configured."))
		return
	}

	if err := h.Wol.Send(mac); err != nil {
		slog.Error("wake: send magic packet", "error", err)
		renderComponent(r.Context(), w, views.WakeStatus(false, fmt.Sprintf("Failed to send wake packet: %s", err)))
		return
	}

	// Log who triggered the wake.
	userID := GetUserID(r.Context())
	apiKeyID := GetAPIKeyID(r.Context())
	if userID > 0 {
		slog.Info("wake triggered", "mac", mac, "user_id", userID)
	} else if apiKeyID > 0 {
		slog.Info("wake triggered", "mac", mac, "api_key_id", apiKeyID)
	}

	renderComponent(r.Context(), w, views.WakeStatus(true, fmt.Sprintf("Magic packet sent to %s", mac)))
}

// ---------------------------------------------------------------------------
// Session-only: config
// ---------------------------------------------------------------------------

// HandleGetConfig returns all config values as JSON.
// GET /api/config
func (h *Handlers) HandleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.GetAllConfigResolved(h.DB)
	if err != nil {
		slog.Error("get config", "error", err)
		renderJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	renderJSON(w, http.StatusOK, cfg)
}

// HandleUpdateConfig validates and saves config values.
// PUT /api/config
func (h *Handlers) HandleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		renderComponent(r.Context(), w, settingsFormWithError("Invalid form data."))
		return
	}

	// Read current config to pre-fill on error.
	currentCfg, err := config.GetAllConfigResolved(h.DB)
	if err != nil {
		slog.Warn("read config", "error", err)
	}

	// Validate fields.
	mac := strings.TrimSpace(r.FormValue(config.CfgMacAddress))
	broadcast := strings.TrimSpace(r.FormValue(config.CfgBroadcastAddr))
	portStr := strings.TrimSpace(r.FormValue(config.CfgWolPort))
	sessionTTLStr := strings.TrimSpace(r.FormValue(config.CfgSessionTTLHours))
	apiKeyTTLStr := strings.TrimSpace(r.FormValue(config.CfgAPIKeyTTLDays))

	var errors []string

	// MAC address: must be empty (will show warning on dashboard) or valid format.
	if mac != "" && !macRegex.MatchString(mac) {
		errors = append(errors, "MAC address must be in AA:BB:CC:DD:EE:FF or AA-BB-CC-DD-EE-FF format.")
	}

	// Broadcast: must be empty (use default) or valid IPv4.
	if broadcast != "" {
		if ip := net.ParseIP(broadcast); ip == nil || ip.To4() == nil {
			errors = append(errors, "Broadcast address must be a valid IPv4 address.")
		}
	}

	// WOL port: 1-65535.
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		errors = append(errors, "WOL port must be a number between 1 and 65535.")
	}

	// Session TTL: positive integer or 0.
	sessionTTL, err := strconv.Atoi(sessionTTLStr)
	if err != nil || sessionTTL < 0 {
		errors = append(errors, "Session TTL must be a non-negative integer.")
	}

	// API key TTL: positive integer or 0.
	apiKeyTTL, err := strconv.Atoi(apiKeyTTLStr)
	if err != nil || apiKeyTTL < 0 {
		errors = append(errors, "API key TTL must be a non-negative integer.")
	}

	if len(errors) > 0 {
		sd := views.SettingsData{
			MACAddress:      mac,
			BroadcastAddr:   broadcast,
			WOLPort:         portStr,
			SessionTTLHours: sessionTTLStr,
			APIKeyTTLDays:   apiKeyTTLStr,
			Error:           strings.Join(errors, " "),
		}
		// Fall back to current values for fields that weren't submitted.
		if sd.MACAddress == "" {
			sd.MACAddress = currentCfg[config.CfgMacAddress]
		}
		if sd.BroadcastAddr == "" {
			sd.BroadcastAddr = currentCfg[config.CfgBroadcastAddr]
		}
		if sd.WOLPort == "" {
			sd.WOLPort = currentCfg[config.CfgWolPort]
		}
		if sd.SessionTTLHours == "" {
			sd.SessionTTLHours = currentCfg[config.CfgSessionTTLHours]
		}
		if sd.APIKeyTTLDays == "" {
			sd.APIKeyTTLDays = currentCfg[config.CfgAPIKeyTTLDays]
		}

		renderComponent(r.Context(), w, views.SettingsForm(sd))
		return
	}

	// Save valid values.
	saves := map[string]string{
		config.CfgMacAddress:      mac,
		config.CfgBroadcastAddr:   broadcast,
		config.CfgWolPort:         portStr,
		config.CfgSessionTTLHours: sessionTTLStr,
		config.CfgAPIKeyTTLDays:   apiKeyTTLStr,
	}
	for key, value := range saves {
		if err := config.SetConfigKey(h.DB, key, value); err != nil {
			slog.Error("save config", "key", key, "error", err)
			renderComponent(r.Context(), w, settingsFormWithError("Failed to save configuration."))
			return
		}
	}

	slog.Info("config updated",
		"user_id", GetUserID(r.Context()),
		"mac", mac,
		"broadcast", broadcast,
		"port", port,
	)

	sd := views.SettingsData{
		MACAddress:      mac,
		BroadcastAddr:   broadcast,
		WOLPort:         portStr,
		SessionTTLHours: sessionTTLStr,
		APIKeyTTLDays:   apiKeyTTLStr,
		Success:         "Configuration saved.",
	}
	renderComponent(r.Context(), w, views.SettingsForm(sd))
}

// settingsFormWithError returns a SettingsForm with all-empty values and an
// error message. Useful for fallback rendering when we can't read config.
func settingsFormWithError(errMsg string) templ.Component {
	return views.SettingsForm(views.SettingsData{Error: errMsg})
}

// ---------------------------------------------------------------------------
// Session-only: API keys
// ---------------------------------------------------------------------------

// HandleListAPIKeys returns the API keys list page or fragment.
// GET /api/apikey
func (h *Handlers) HandleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := db.ListAPIKeys(h.DB)
	if err != nil {
		slog.Error("list api keys", "error", err)
		renderJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}

	rows := make([]views.APIKeyRow, 0, len(keys))
	for _, k := range keys {
		hash := k.KeyHash
		suffix := ""
		if len(hash) > 8 {
			suffix = hash[len(hash)-8:]
		}
		rows = append(rows, views.APIKeyRow{
			ID:         k.ID,
			Label:      k.Label,
			CreatedAt:  k.CreatedAt.Format("2006-01-02 15:04"),
			HashSuffix: suffix,
		})
	}

	renderComponent(r.Context(), w, views.APIKeySection(views.APIKeySectionData{Keys: rows}))
}

// HandleCreateAPIKey generates a new API key.
// POST /api/apikey
func (h *Handlers) HandleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	label := r.FormValue("label")
	if label == "" {
		label = "default"
	}

	ttlStr, err := config.GetConfigKey(h.DB, config.CfgAPIKeyTTLDays)
	if err != nil {
		slog.Warn("read config", "key", config.CfgAPIKeyTTLDays, "error", err)
	}
	ttl, _ := strconv.Atoi(ttlStr)

	rawKey, apiKey, err := auth.GenerateAPIKey(h.DB, label, ttl)
	if err != nil {
		slog.Error("create api key", "error", err)
		renderJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}

	slog.Info("api key created", "label", label, "key_id", apiKey.ID, "user_id", GetUserID(r.Context()))

	// Return the full API key section with the new key displayed.
	keys, err := db.ListAPIKeys(h.DB)
	if err != nil {
		slog.Error("list api keys after create", "error", err)
		renderComponent(r.Context(), w, views.APIKeySection(views.APIKeySectionData{
			NewKey:   rawKey,
			NewLabel: label,
		}))
		return
	}

	rows := make([]views.APIKeyRow, 0, len(keys))
	for _, k := range keys {
		hash := k.KeyHash
		suffix := ""
		if len(hash) > 8 {
			suffix = hash[len(hash)-8:]
		}
		rows = append(rows, views.APIKeyRow{
			ID:         k.ID,
			Label:      k.Label,
			CreatedAt:  k.CreatedAt.Format("2006-01-02 15:04"),
			HashSuffix: suffix,
		})
	}

	renderComponent(r.Context(), w, views.APIKeySection(views.APIKeySectionData{
		Keys:     rows,
		NewKey:   rawKey,
		NewLabel: label,
	}))
}

// HandleDeleteAPIKey deletes an API key by ID.
// DELETE /api/apikey/{id}
func (h *Handlers) HandleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		renderJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	if err := db.DeleteAPIKey(h.DB, id); err != nil {
		slog.Error("delete api key", "id", id, "error", err)
		renderJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}

	slog.Info("api key deleted", "id", id, "user_id", GetUserID(r.Context()))

	// Return updated key list.
	h.HandleListAPIKeys(w, r)
}

// ---------------------------------------------------------------------------
// Page handlers (templ rendering)
// ---------------------------------------------------------------------------

// HandleIndex serves the setup page (no user), login redirect (unauthenticated),
// or dashboard (authenticated).
// GET /
func (h *Handlers) HandleIndex(w http.ResponseWriter, r *http.Request) {
	exists, err := db.UserExists(h.DB)
	if err != nil {
		slog.Error("index: user exists check", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	if !exists {
		renderComponent(r.Context(), w, views.SetupPage(views.SetupData{}))
		return
	}

	// Check if authenticated via session.
	cookie, err := r.Cookie("wol_session")
	if err == nil && cookie.Value != "" {
		session, err := auth.ValidateSession(h.DB, cookie.Value)
		if err == nil && session != nil {
			// Authenticated — render dashboard.
			cfg, _ := config.GetAllConfigResolved(h.DB)
			mac := cfg[config.CfgMacAddress]

			renderComponent(r.Context(), w, views.DashboardPage(
				views.DashboardData{
					MACAddress:    mac,
					BroadcastAddr: cfg[config.CfgBroadcastAddr],
					WOLPort:       cfg[config.CfgWolPort],
					HasMAC:        mac != "",
				},
				views.FlashData{},
			))
			return
		}
	}

	// Not authenticated — redirect to login.
	http.Redirect(w, r, "/login", http.StatusFound)
}

// HandleLoginPage renders the login page.
// GET /login
func (h *Handlers) HandleLoginPage(w http.ResponseWriter, r *http.Request) {
	renderComponent(r.Context(), w, views.LoginPage(views.LoginData{}))
}

// HandleSettingsPage renders the settings page.
// GET /settings (requires session)
func (h *Handlers) HandleSettingsPage(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.GetAllConfigResolved(h.DB)
	if err != nil {
		slog.Error("settings: get config", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	renderComponent(r.Context(), w, views.SettingsPage(
		views.SettingsData{
			MACAddress:      cfg[config.CfgMacAddress],
			BroadcastAddr:   cfg[config.CfgBroadcastAddr],
			WOLPort:         cfg[config.CfgWolPort],
			SessionTTLHours: cfg[config.CfgSessionTTLHours],
			APIKeyTTLDays:   cfg[config.CfgAPIKeyTTLDays],
		},
		views.FlashData{},
	))
}

// HandleAPIKeysPage renders the API keys page.
// GET /apikey (requires session)
func (h *Handlers) HandleAPIKeysPage(w http.ResponseWriter, r *http.Request) {
	keys, err := db.ListAPIKeys(h.DB)
	if err != nil {
		slog.Error("apikey page: list keys", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	rows := make([]views.APIKeyRow, 0, len(keys))
	for _, k := range keys {
		hash := k.KeyHash
		suffix := ""
		if len(hash) > 8 {
			suffix = hash[len(hash)-8:]
		}
		rows = append(rows, views.APIKeyRow{
			ID:         k.ID,
			Label:      k.Label,
			CreatedAt:  k.CreatedAt.Format("2006-01-02 15:04"),
			HashSuffix: suffix,
		})
	}

	renderComponent(r.Context(), w, views.APIKeysPage(
		views.APIKeySectionData{Keys: rows},
		views.FlashData{},
	))
}
