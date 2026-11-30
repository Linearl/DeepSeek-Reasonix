package tasklist

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

// createSchema mirrors tl.py's _MIN_SCHEMA (scripts/tl.py): the minimal tasks
// table + three indexes a fresh project-level database needs. Kept in sync by
// hand — the script remains the SSOT for writes, this only bootstraps an EMPTY
// file so the read-only panel can open it (no rows, no data written).
const createSchema = `
CREATE TABLE IF NOT EXISTS tasks (
  num             INTEGER PRIMARY KEY,
  title           TEXT NOT NULL,
  status          TEXT NOT NULL,
  domain          TEXT,
  priority        TEXT,
  prio_mark       TEXT,
  created_at      TEXT,
  done_at         TEXT,
  leftover        TEXT,
  watching_since  TEXT,
  watch_days      INTEGER,
  watch_until     TEXT,
  block_reason    TEXT,
  group_tag       TEXT,
  deps            TEXT,
  upstream_ref    TEXT,
  commit_ref      TEXT,
  report_path     TEXT,
  is_experimental INTEGER DEFAULT 0,
  source_file     TEXT,
  line            INTEGER,
  dup_files       TEXT,
  body            TEXT,
  scanned_at      TEXT
);
CREATE INDEX IF NOT EXISTS idx_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_domain ON tasks(domain);
CREATE INDEX IF NOT EXISTS idx_prio   ON tasks(priority);
`

// Create makes an empty tasklist database at path (mkdir -p + schema, all
// idempotent) and returns the resolved path. tl1872: the panel's error-card
// "create empty database" action — writing the EMPTY file is not a task-data
// write (the read-only red line stays: this tool path never inserts rows);
// tasks are still added through tl.py / the skill script (SSOT).
func Create(path string) (string, error) {
	resolved := Resolve(path)
	if resolved == "" {
		return "", fmt.Errorf("tasklist db path is empty")
	}
	parent := filepath.Dir(resolved)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("create tasklist directory: %w", err)
	}
	if _, err := os.Stat(resolved); err == nil {
		return resolved, nil // already exists — idempotent
	}
	db, err := openFresh(resolved)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.Exec(createSchema); err != nil {
		return "", fmt.Errorf("init tasklist schema: %w", err)
	}
	return resolved, nil
}

// openFresh opens a not-yet-existing database file for writing (schema boot
// only). Distinct from Open which is strictly mode=ro for the read path.
func openFresh(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open fresh tasklist db: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("init tasklist db file: %w", err)
	}
	return db, nil
}
