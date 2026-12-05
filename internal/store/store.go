// Package store wraps the SQLite-backed contacts database: schema
// migration and every query behind both the admin UI and the
// phone-facing directory endpoint.
package store

import (
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Store wraps a single-connection SQLite database. MaxOpenConns is
// pinned to 1: expected traffic is occasional admin-UI edits plus a
// handful of directory lookups per call/search, so serializing all
// access sidesteps SQLITE_BUSY tuning entirely rather than reasoning
// about WAL + concurrent readers/writers.
type Store struct {
	db *sql.DB

	// CountryCode (digits only, e.g. "31") enables national/international
	// number matching in FindByNumber. Empty disables it. Set once after
	// Open, before serving requests.
	CountryCode string
}

// Open creates (if needed) and migrates the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)

	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}

	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

// DB exposes the underlying *sql.DB for the healthcheck's PingContext
// call - the only caller outside this package that needs raw access.
func (s *Store) DB() *sql.DB {
	return s.db
}
