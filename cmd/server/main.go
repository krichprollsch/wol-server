package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"wol-server/internal/auth"
	"wol-server/internal/config"
	"wol-server/internal/db"
	"wol-server/internal/server"
	"wol-server/internal/wol"
)

func main() {
	// Structured logging (JSON).
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	// Database.
	dbPath := config.GetDBPath()
	d, err := db.Open(dbPath)
	if err != nil {
		slog.Error("open database", "path", dbPath, "error", err)
		os.Exit(1)
	}
	defer d.Close()
	slog.Info("database opened", "path", dbPath)

	// Ensure config defaults are present.
	if err := config.EnsureConfigDefaults(d); err != nil {
		slog.Error("ensure config defaults", "error", err)
		os.Exit(1)
	}
	slog.Info("config defaults ensured")

	// Start background session cleanup.
	stopCleanup := make(chan struct{})
	auth.StartSessionCleanup(d, stopCleanup)
	defer close(stopCleanup)

	// Read WOL config for the sender.
	broadcast, err := config.GetConfigKey(d, config.CfgBroadcastAddr)
	if err != nil {
		slog.Warn("read config", "key", config.CfgBroadcastAddr, "error", err)
	}
	if broadcast == "255.255.255.255" {
		slog.Warn("broadcast is 255.255.255.255 — this won't reach LAN hosts from inside Docker. Use your subnet broadcast address (e.g. 192.168.1.255).")
	}
	portStr, err := config.GetConfigKey(d, config.CfgWolPort)
	if err != nil {
		slog.Warn("read config", "key", config.CfgWolPort, "error", err)
	}
	port, _ := strconv.Atoi(portStr)
	if port <= 0 {
		port = 9
	}

	// Build dependencies.
	wolSender := wol.NewWolSender(broadcast, port)
	handlers := &server.Handlers{
		DB:  d,
		Wol: wolSender,
	}

	// Routes (Go 1.22+ method patterns).
	mux := http.NewServeMux()

	mux.HandleFunc("GET /", server.Recovery(server.RequestLogger(handlers.HandleIndex)))
	mux.HandleFunc("GET /login", server.Recovery(server.RequestLogger(handlers.HandleLoginPage)))
	mux.HandleFunc("GET /settings", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleSettingsPage))))
	mux.HandleFunc("GET /apikey", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleAPIKeysPage))))

	mux.HandleFunc("POST /api/setup", server.Recovery(server.RequestLogger(handlers.HandleSetup)))
	mux.HandleFunc("POST /api/login", server.Recovery(server.RequestLogger(handlers.HandleLogin)))
	mux.HandleFunc("POST /api/logout", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleLogout))))
	mux.HandleFunc("POST /api/wake", server.Recovery(server.RequestLogger(server.RequireAuth(d, handlers.HandleWake))))

	mux.HandleFunc("GET /api/config", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleGetConfig))))
	mux.HandleFunc("PUT /api/config", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleUpdateConfig))))

	mux.HandleFunc("GET /api/apikey", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleListAPIKeys))))
	mux.HandleFunc("POST /api/apikey", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleCreateAPIKey))))
	mux.HandleFunc("DELETE /api/apikey/{id}", server.Recovery(server.RequestLogger(server.RequireSession(d, handlers.HandleDeleteAPIKey))))

	mux.HandleFunc("GET /api/health", server.Recovery(server.RequestLogger(handlers.HealthCheck)))

	// Server.
	addr := fmt.Sprintf(":%d", config.GetPort())
	srv := &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("starting server", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down server")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("server shutdown error", "error", err)
	}

	slog.Info("server stopped")
}
