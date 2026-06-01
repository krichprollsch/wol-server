package config

import (
	"database/sql"
	"testing"

	"wol-server/internal/db"

	_ "modernc.org/sqlite"
)

func setupConfigDB(t *testing.T) *sql.DB {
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

func TestConfig_GetConfigKeyWithFactoryDefault(t *testing.T) {
	d := setupConfigDB(t)

	// Key not in DB — should return factory default.
	val, err := GetConfigKey(d, CfgBroadcastAddr)
	if err != nil {
		t.Fatal(err)
	}
	if val != "255.255.255.255" {
		t.Errorf("expected factory default 255.255.255.255, got %q", val)
	}
}

func TestConfig_GetConfigKeyWithDBValue(t *testing.T) {
	d := setupConfigDB(t)

	db.SetConfig(d, CfgBroadcastAddr, "10.0.0.255")

	val, err := GetConfigKey(d, CfgBroadcastAddr)
	if err != nil {
		t.Fatal(err)
	}
	if val != "10.0.0.255" {
		t.Errorf("expected 10.0.0.255, got %q", val)
	}
}

func TestConfig_GetConfigKeyEmptyReturnsFactoryDefault(t *testing.T) {
	d := setupConfigDB(t)

	// Store empty string explicitly.
	db.SetConfig(d, CfgMacAddress, "")

	val, err := GetConfigKey(d, CfgMacAddress)
	if err != nil {
		t.Fatal(err)
	}
	// Factory default is also "" for mac_address.
	if val != "" {
		t.Errorf("expected empty, got %q", val)
	}
}

func TestConfig_GetConfigKeyUnknown(t *testing.T) {
	d := setupConfigDB(t)

	val, err := GetConfigKey(d, "unknown_key")
	if err != nil {
		t.Fatal(err)
	}
	if val != "" {
		t.Errorf("expected empty for unknown key, got %q", val)
	}
}
