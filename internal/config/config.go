// Package config provides configuration management for the Wake-on-LAN server.
package config

import (
	"database/sql"
	"fmt"
	"os"
	"strconv"

	"wol-server/internal/db"
)

// ---------------------------------------------------------------------------
// Environment variable names
// ---------------------------------------------------------------------------

const (
	EnvWolDBPath = "WOL_DB_PATH"
	EnvSrvPort   = "SRV_PORT"
)

// ---------------------------------------------------------------------------
// Default values
// ---------------------------------------------------------------------------

const (
	DefaultDBPath = "./wol.db"
	DefaultPort   = 8080
)

// ---------------------------------------------------------------------------
// Config table keys
// ---------------------------------------------------------------------------

const (
	CfgMacAddress      = "mac_address"
	CfgBroadcastAddr   = "broadcast_addr"
	CfgWolPort         = "wol_port"
	CfgSessionTTLHours = "session_ttl_hours"
	CfgAPIKeyTTLDays   = "api_key_ttl_days"
)

// ConfigDefaults holds the factory default value for every known config key.
var ConfigDefaults = map[string]string{
	CfgMacAddress:      "",
	CfgBroadcastAddr:   "255.255.255.255",
	CfgWolPort:         "9",
	CfgSessionTTLHours: "168",
	CfgAPIKeyTTLDays:   "0",
}

// ---------------------------------------------------------------------------
// Env helpers
// ---------------------------------------------------------------------------

// GetDBPath returns the SQLite database file path from WOL_DB_PATH or the
// default ("./wol.db").
func GetDBPath() string {
	if p := os.Getenv(EnvWolDBPath); p != "" {
		return p
	}
	return DefaultDBPath
}

// GetPort returns the HTTP listen port from SRV_PORT or the default (8080).
func GetPort() int {
	if s := os.Getenv(EnvSrvPort); s != "" {
		if port, err := strconv.Atoi(s); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return DefaultPort
}

// ---------------------------------------------------------------------------
// Config table operations with factory‑default fallback
// ---------------------------------------------------------------------------

// GetConfigKey returns the value for a config key. If the key is missing from
// the database the factory default is returned. Callers receive ("", nil) for
// unrecognised keys.
func GetConfigKey(q db.Queryer, key string) (string, error) {
	val, err := db.GetConfig(q, key)
	if err != nil {
		return "", err
	}
	if val != "" {
		return val, nil
	}
	// Key not in DB — return factory default if known.
	if def, ok := ConfigDefaults[key]; ok {
		return def, nil
	}
	return "", nil
}

// SetConfigKey upserts a single config key/value pair.
func SetConfigKey(e db.Execer, key, value string) error {
	return db.SetConfig(e, key, value)
}

// GetAllConfigResolved returns every known config key with its effective
// value: database value if set, otherwise the factory default.
func GetAllConfigResolved(q db.Queryer) (map[string]string, error) {
	dbValues, err := db.GetAllConfig(q)
	if err != nil {
		return nil, err
	}

	out := make(map[string]string, len(ConfigDefaults))
	for k, def := range ConfigDefaults {
		if v, ok := dbValues[k]; ok {
			out[k] = v
		} else {
			out[k] = def
		}
	}
	return out, nil
}

// EnsureConfigDefaults inserts factory defaults for any config keys that are
// not yet present in the database. Safe to call on every startup.
func EnsureConfigDefaults(d *sql.DB) error {
	for key, value := range ConfigDefaults {
		exists, err := configKeyExists(d, key)
		if err != nil {
			return fmt.Errorf("ensure defaults: %w", err)
		}
		if exists {
			continue
		}
		if err := db.SetConfig(d, key, value); err != nil {
			return err
		}
	}
	return nil
}

func configKeyExists(q db.Queryer, key string) (bool, error) {
	var count int
	err := q.QueryRow(`SELECT COUNT(*) FROM config WHERE key = ?`, key).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
