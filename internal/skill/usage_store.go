package skill

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"reasonix/internal/config"
	"reasonix/internal/fileutil"
)

const usageSchema = 1
const coverageInterval = 24 * time.Hour

type usageJournal struct {
	dir, workspace, version, host string
	now                           func() time.Time
	mu                            sync.Mutex
	previous                      [32]byte
	checked                       time.Time
}

func newUsageJournal(dir, root, host string) *usageJournal {
	key := sha256.Sum256([]byte(config.CanonicalSkillPath(root)))
	return &usageJournal{dir: filepath.Join(dir, "skill-usage"), workspace: fmt.Sprintf("%x", key), version: UsageVersion, host: host, now: time.Now}
}

func (s *Store) ConfigureUsage(dir, host string) {
	if s == nil || dir == "" || host == "" {
		return
	}
	s.usage = newUsageJournal(dir, s.projectRoot, host)
	s.usage.write("enable", func(db *sql.DB) error { return nil })
}

const usageDDL = `
 CREATE TABLE meta (schema_version INTEGER NOT NULL, started INTEGER NOT NULL,
   gap INTEGER NOT NULL DEFAULT 0, unattributed INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE calls (id TEXT PRIMARY KEY, parent TEXT NOT NULL, at INTEGER NOT NULL,
   identity TEXT NOT NULL, entry TEXT NOT NULL, trigger TEXT NOT NULL, form TEXT NOT NULL,
   result TEXT NOT NULL, version TEXT NOT NULL, host TEXT NOT NULL);
 CREATE TABLE coverage (workspace TEXT PRIMARY KEY, since INTEGER NOT NULL, last INTEGER NOT NULL, version TEXT NOT NULL,
   generation INTEGER NOT NULL, digest BLOB NOT NULL);
 CREATE TABLE availability (workspace TEXT NOT NULL, identity TEXT NOT NULL, first_seen INTEGER NOT NULL,
   since INTEGER NOT NULL, generation INTEGER NOT NULL, PRIMARY KEY(workspace,identity));
`

func (j *usageJournal) open(enable, readOnly bool) (*sql.DB, error) {
	path := filepath.Join(j.dir, "history.db")
	// The witness survives loss of the whole history directory. Older valid
	// databases acquire it on enable, never on a report read.
	markReady := false
	mode := "rw"
	if readOnly {
		mode = "ro"
	} else if enable {
		if _, err := os.Lstat(j.dir + ".ready"); os.IsNotExist(err) {
			if err := j.initialize(path); err != nil {
				return nil, err
			}
			markReady = true
		} else if err != nil {
			return nil, err
		}
	}
	db, err := openUsageDB(path, mode)
	if err != nil {
		return nil, err
	}
	var v int
	err = db.QueryRow("SELECT schema_version FROM meta").Scan(&v)
	if err == nil && v != usageSchema {
		err = fmt.Errorf("unsupported skill usage schema %d", v)
	}
	if err == nil && markReady {
		f, createErr := os.OpenFile(j.dir+".ready", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if createErr == nil {
			err = f.Close()
		} else if !os.IsExist(createErr) {
			err = createErr
		}
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (j *usageJournal) initialize(path string) error {
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(j.dir, ".history-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Close(); err != nil {
		return err
	}
	db, err := openUsageDB(tmp, "rw")
	if err != nil {
		return err
	}
	err = j.create(db)
	// Windows must release every SQLite handle before the no-replace move.
	if closeErr := db.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if err := fileutil.RenameNoReplace(tmp, path); err != nil {
		// A competing process can already hold the published file open on
		// Windows. Validate that winner via the normal schema check.
		if _, statErr := os.Lstat(path); statErr != nil {
			return err
		}
	}
	return nil
}

func openUsageDB(filename, mode string) (*sql.DB, error) {
	path, err := filepath.Abs(filename)
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if runtime.GOOS == "windows" && len(path) > 1 && path[1] == ':' {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	options := "?mode=" + mode + "&_pragma=busy_timeout%2875%29"
	if mode != "ro" {
		options += "&_txlock=immediate"
	}
	db, err := sql.Open("sqlite", u.String()+options)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (j *usageJournal) create(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(usageDDL); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO meta(schema_version,started) VALUES(?,?)", usageSchema, j.now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

type observedSkill struct {
	key      string
	shadowed bool
}

// Keep the same precedence as VisibleSlashSkills but retain losing originals.
func shadowedBy(seen map[string]bool, sk Skill) bool {
	name := sk.SlashName()
	shadowed := seen[name]
	seen[name] = true
	return shadowed
}

func (j *usageJournal) observe(enabled []Skill) {
	if j == nil {
		return
	}
	now := j.now()
	keys := make([]observedSkill, 0, len(enabled))
	seen := make(map[string]bool, len(enabled))
	digest := sha256.New()
	for _, sk := range enabled {
		key := identityOf(sk).key()
		shadowed := shadowedBy(seen, sk)
		keys = append(keys, observedSkill{key, shadowed})
		digest.Write([]byte(key))
		if shadowed {
			digest.Write([]byte{0})
		}
	}
	hash := [32]byte(digest.Sum(nil))
	j.mu.Lock()
	defer j.mu.Unlock()
	if elapsed := now.Sub(j.checked); elapsed >= 0 && elapsed < time.Hour && hash == j.previous {
		return
	}
	if j.write("inventory", func(db *sql.DB) error { return j.inventory(db, keys, hash, now.UnixMilli()) }) {
		j.previous, j.checked = hash, now
	}
}

func (j *usageJournal) inventory(db *sql.DB, keys []observedSkill, hash [32]byte, now int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var since, last, generation int64
	var digest []byte
	var version string
	err = tx.QueryRow("SELECT since,last,version,generation,digest FROM coverage WHERE workspace=?", j.workspace).
		Scan(&since, &last, &version, &generation, &digest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	firstSeen := now
	if version != j.version || last == 0 || now < last || now-last > coverageInterval.Milliseconds() {
		since = now
		// An inventory at baseline (or after a gap) is not proof of a new install.
		firstSeen = 0
	} else if len(digest) == len(hash) && [32]byte(digest) == hash {
		if now-last < time.Hour.Milliseconds() {
			return nil
		}
		if _, err = tx.Exec("UPDATE coverage SET last=? WHERE workspace=?", now, j.workspace); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = tx.Exec(`INSERT OR REPLACE INTO coverage(workspace,since,last,version,generation,digest) VALUES(?,?,?,?,?,?)`,
		j.workspace, since, now, j.version, generation+1, hash[:]); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO availability(workspace,identity,first_seen,since,generation) VALUES(?,?,?,?,?)
 ON CONFLICT(workspace,identity) DO UPDATE SET
 since=CASE WHEN generation=? AND since>0 AND excluded.since>0 THEN since ELSE excluded.since END,generation=excluded.generation`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, observed := range keys {
		availableSince := now
		if observed.shadowed {
			availableSince = 0
		}
		if _, err = stmt.Exec(j.workspace, observed.key, firstSeen, availableSince, generation+1, generation); err != nil {
			return err
		}
	}
	return tx.Commit()
}
