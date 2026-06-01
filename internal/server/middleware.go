// Package server provides HTTP handlers and middleware for the
// Wake-on-LAN server.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"wol-server/internal/auth"
	"wol-server/internal/db"
)

// ---------------------------------------------------------------------------
// Context key types (unexported to prevent collisions)
// ---------------------------------------------------------------------------

type ctxKey int

const (
	ctxKeyUserID ctxKey = iota
	ctxKeyAPIKeyID
)

// ---------------------------------------------------------------------------
// Context helpers
// ---------------------------------------------------------------------------

// SetUserID stores the user ID in the request context.
func SetUserID(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, ctxKeyUserID, id)
}

// GetUserID retrieves the user ID from the request context. Returns 0 if not set.
func GetUserID(ctx context.Context) int64 {
	id, _ := ctx.Value(ctxKeyUserID).(int64)
	return id
}

// SetAPIKeyID stores the API key ID in the request context.
func SetAPIKeyID(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, ctxKeyAPIKeyID, id)
}

// GetAPIKeyID retrieves the API key ID from the request context. Returns 0 if not set.
func GetAPIKeyID(ctx context.Context) int64 {
	id, _ := ctx.Value(ctxKeyAPIKeyID).(int64)
	return id
}

// ---------------------------------------------------------------------------
// Auth middleware
// ---------------------------------------------------------------------------

// RequireSession extracts the session cookie, validates it, and adds the
// user ID to the request context. Returns 401 if the session is missing
// or invalid.
func RequireSession(q db.Queryer, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("wol_session")
		if err != nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		session, err := auth.ValidateSession(q, cookie.Value)
		if err != nil {
			slog.Warn("session validation error", "error", err)
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if session == nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		ctx := SetUserID(r.Context(), session.UserID)
		next(w, r.WithContext(ctx))
	}
}

// RequireAPIKey reads the X-API-Key header, validates it, and adds the
// API key ID to the request context. Returns 401 if the key is missing
// or invalid.
func RequireAPIKey(q db.Queryer, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawKey := r.Header.Get("X-API-Key")
		if rawKey == "" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		key, err := auth.ValidateAPIKey(q, rawKey)
		if err != nil {
			slog.Warn("api key validation error", "error", err)
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if key == nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		ctx := SetAPIKeyID(r.Context(), key.ID)
		next(w, r.WithContext(ctx))
	}
}

// RequireAuth tries session authentication first, falling through to API key
// authentication if the session cookie is absent, expired, or invalid.
// If a session cookie is present but invalid, it is treated the same as
// absent — the middleware falls through to API key auth.
// Returns 401 only if both authentication methods fail.
func RequireAuth(q db.Queryer, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Try session first.
		cookie, err := r.Cookie("wol_session")
		if err == nil && cookie.Value != "" {
			session, err := auth.ValidateSession(q, cookie.Value)
			if err == nil && session != nil {
				ctx := SetUserID(r.Context(), session.UserID)
				next(w, r.WithContext(ctx))
				return
			}
			// Session present but invalid — fall through to API key.
		}

		// Fall back to API key.
		rawKey := r.Header.Get("X-API-Key")
		if rawKey != "" {
			key, err := auth.ValidateAPIKey(q, rawKey)
			if err == nil && key != nil {
				ctx := SetAPIKeyID(r.Context(), key.ID)
				next(w, r.WithContext(ctx))
				return
			}
		}

		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}
}

// ---------------------------------------------------------------------------
// Recovery middleware
// ---------------------------------------------------------------------------

// Recovery catches panics in handlers, logs the stack trace, and returns a
// 500 Internal Server Error response. This prevents a single panicking
// handler from crashing the process.
func Recovery(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("handler panic",
					"method", r.Method,
					"path", r.URL.Path,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
			}
		}()
		next(w, r)
	}
}

// ---------------------------------------------------------------------------
// Request logger middleware
// ---------------------------------------------------------------------------

// responseWriter wraps http.ResponseWriter to capture the status code.
type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

// RequestLogger logs the HTTP method, path, response status, and duration
// for every request using structured slog.
func RequestLogger(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next(rw, r)
		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration", time.Since(start).String(),
		)
	}
}
