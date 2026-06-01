// Command migrate is a standalone CLI for managing the wol-server SQLite
// database schema.
//
// Usage:
//
//	migrate up       – create all tables (idempotent)
//	migrate down     – drop all tables (destructive)
//	migrate status   – list tables and row counts
//
// Flags:
//
//	--db-path <path>   SQLite database file (default: ./wol.db)
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	"wol-server/internal/db"
)

func main() {
	dbPath := flag.String("db-path", "./wol.db", "path to SQLite database file")
	flag.Parse()

	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: migrate [up|down|status]")
		os.Exit(1)
	}

	d, err := db.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error opening database: %v\n", err)
		os.Exit(1)
	}
	defer d.Close()

	switch flag.Arg(0) {
	case "up":
		runUp(d)
	case "down":
		runDown(d)
	case "status":
		runStatus(d)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", flag.Arg(0))
		fmt.Fprintln(os.Stderr, "usage: migrate [up|down|status]")
		os.Exit(1)
	}
}

func runUp(d *sql.DB) {
	if err := db.RunMigrations(d); err != nil {
		fmt.Fprintf(os.Stderr, "migration error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("migrations complete")
}

func runDown(d *sql.DB) {
	tables := []string{"api_keys", "sessions", "users", "config"}
	for _, t := range tables {
		if _, err := d.Exec(`DROP TABLE IF EXISTS ` + t); err != nil {
			fmt.Fprintf(os.Stderr, "error dropping %s: %v\n", t, err)
			os.Exit(1)
		}
		fmt.Printf("dropped table %s\n", t)
	}
	fmt.Println("all tables dropped")
}

func runStatus(d *sql.DB) {
	rows, err := d.Query(
		`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error querying tables: %v\n", err)
		os.Exit(1)
	}
	defer rows.Close()

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TABLE\tROWS")
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			fmt.Fprintf(os.Stderr, "error scanning table name: %v\n", err)
			os.Exit(1)
		}
		var count int
		// Table names are safe here — they come from sqlite_master, not user input.
		if err := d.QueryRow(`SELECT COUNT(*) FROM ` + name).Scan(&count); err != nil {
			fmt.Fprintf(os.Stderr, "error counting %s: %v\n", name, err)
			os.Exit(1)
		}
		fmt.Fprintf(w, "%s\t%d\n", name, count)
	}
	rows.Close() // explicit close before Flush avoids "rows not closed" edge cases
	w.Flush()
}
