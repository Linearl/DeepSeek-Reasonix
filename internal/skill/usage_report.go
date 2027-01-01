package skill

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"reasonix/internal/config"
)

type UsageRecord struct {
	ID      string `json:"id"`
	Parent  string `json:"parent"`
	At      int64  `json:"at"`
	Entry   string `json:"entry"`
	Trigger string `json:"trigger"`
	Form    string `json:"form"`
	Result  string `json:"result"`
	Version string `json:"version"`
	Host    string `json:"host"`
}

type UsageItem struct {
	Name      string        `json:"name"`
	Scope     string        `json:"scope"`
	Plugin    string        `json:"plugin"`
	Path      string        `json:"path"`
	Visible   bool          `json:"visible"`
	Enabled   bool          `json:"enabled"`
	Shadowed  bool          `json:"shadowed"`
	Available bool          `json:"available"`
	FirstSeen int64         `json:"firstSeen"`
	Since     int64         `json:"since"`
	Calls     []UsageRecord `json:"calls"`
}

type UsageReport struct {
	Started      int64       `json:"started"`
	Since        int64       `json:"since"`
	Last         int64       `json:"last"`
	Now          int64       `json:"now"`
	Version      string      `json:"version"`
	Gap          int64       `json:"gap"`
	Unattributed int         `json:"unattributed"`
	Items        []UsageItem `json:"items"`
}

func ReadUsage(root string) (UsageReport, error) {
	cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root)
	if err != nil {
		slog.Warn("skill usage: cannot read inventory")
		return UsageReport{}, errors.New("skill inventory unavailable")
	}
	all := New(Options{ProjectRoot: root, CustomPaths: cfg.SkillCustomPaths(), ExcludedPaths: cfg.SkillExcludedPaths(),
		PluginPaths: cfg.PluginPackageSkillOwners(), PluginAgentPaths: cfg.PluginPackageAgentOwners(), MaxDepth: cfg.SkillMaxDepth(), Stderr: io.Discard})
	disabled := disabledNameSet(cfg.DisabledSkillNames())
	report, err := all.UsageHistory(config.StatsDir(), func(sk Skill) bool {
		return !disabled[config.SkillNameKey(sk.Name)] && (sk.Scope != ScopeBuiltin || sk.Name != GeneralPurposeProfileName || cfg.GeneralPurposeSubagentEnabled())
	})
	if err != nil {
		// A conversion error can contain the raw value of a corrupt cell.
		slog.Warn("skill usage: cannot read history", "error_type", fmt.Sprintf("%T", err))
		return UsageReport{}, errors.New("skill usage history unavailable")
	}
	return report, nil
}

// Read from the same discovery roots as settings, before bare-name precedence
// hides alternate sources. No Store.Read(name) fallback for retired originals.
func (s *Store) UsageHistory(dir string, enabled func(Skill) bool) (UsageReport, error) {
	if dir == "" {
		return UsageReport{}, errors.New("skill usage directory unavailable")
	}
	j := newUsageJournal(dir, s.projectRoot, "")
	return j.report(s.discoveredSkills(), enabled)
}

func (j *usageJournal) report(skills []Skill, enabled func(Skill) bool) (UsageReport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := flushUsage(ctx, j.dir); err != nil {
		return UsageReport{}, err
	}
	db, err := j.open(false, true)
	if err != nil {
		return UsageReport{}, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return UsageReport{}, err
	}
	defer tx.Rollback()
	out := UsageReport{Now: j.now().UnixMilli(), Items: []UsageItem{}}
	if err = j.coverage(tx, &out); err != nil {
		return UsageReport{}, err
	}
	items := map[usageIdentity]*UsageItem{}
	seen := make(map[string]bool, len(skills))
	for _, sk := range skills {
		k := identityOf(sk)
		if items[k] != nil {
			continue
		}
		row := k.item()
		row.Visible = true
		row.Enabled = enabled == nil || enabled(sk)
		row.Shadowed = row.Enabled && shadowedBy(seen, sk)
		items[k] = row
	}
	if err = j.availability(tx, &out, items); err != nil {
		return UsageReport{}, err
	}
	if err = readUsageRecords(tx, items); err != nil {
		return UsageReport{}, err
	}
	if err = tx.Commit(); err != nil {
		return UsageReport{}, err
	}
	for _, item := range items {
		if item.Visible && filepath.IsAbs(item.Path) && item.Scope != string(ScopeBuiltin) {
			info, err := os.Stat(item.Path)
			item.Available = err == nil && info.Mode().IsRegular()
		}
		out.Items = append(out.Items, *item)
	}
	return out, nil
}

func (k usageIdentity) item() *UsageItem {
	return &UsageItem{Name: k.Name, Scope: string(k.Scope), Path: k.Path, Plugin: k.Plugin, Calls: []UsageRecord{}}
}

func (j *usageJournal) coverage(tx *sql.Tx, out *UsageReport) error {
	err := tx.QueryRow("SELECT started,gap,unattributed FROM meta").Scan(&out.Started, &out.Gap, &out.Unattributed)
	if err != nil {
		return err
	}
	gap, err := usageGap(j.dir)
	if err != nil {
		return err
	}
	out.Gap = max(out.Gap, gap)
	err = tx.QueryRow("SELECT since,last,version FROM coverage WHERE workspace=?", j.workspace).Scan(&out.Since, &out.Last, &out.Version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if out.Version != j.version || out.Last < out.Gap || out.Last > out.Now || out.Now-out.Last > coverageInterval.Milliseconds() {
		out.Since = 0
	} else if out.Since != 0 {
		out.Since = max(out.Since, out.Started, out.Gap)
	}
	return nil
}

func (j *usageJournal) availability(tx *sql.Tx, out *UsageReport, items map[usageIdentity]*UsageItem) error {
	rows, err := tx.Query(`SELECT a.identity,a.first_seen,a.since,a.generation=c.generation
 FROM availability a JOIN coverage c ON a.workspace=c.workspace WHERE a.workspace=?`, j.workspace)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var first, since int64
		var current bool
		if err = rows.Scan(&key, &first, &since, &current); err != nil {
			return err
		}
		var k usageIdentity
		if err = json.Unmarshal([]byte(key), &k); err != nil {
			return err
		}
		if item := items[k]; item != nil {
			item.FirstSeen = first
			if item.Enabled && !item.Shadowed && since > 0 && out.Since > 0 && current {
				item.Since = max(out.Since, since)
			}
		}
	}
	return rows.Err()
}

func readUsageRecords(tx *sql.Tx, items map[usageIdentity]*UsageItem) error {
	rows, err := tx.Query("SELECT id,parent,at,identity,entry,trigger,form,result,version,host FROM calls ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r UsageRecord
		var k usageIdentity
		var key string
		if err = rows.Scan(&r.ID, &r.Parent, &r.At, &key, &r.Entry, &r.Trigger, &r.Form, &r.Result, &r.Version, &r.Host); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(key), &k); err != nil {
			return err
		}
		if !k.valid() || r.ID == "" || r.At <= 0 || r.Entry == "" ||
			(r.Trigger != "explicit" && r.Trigger != "auto") || (r.Form != "inline" && r.Form != "subagent") {
			return errors.New("invalid skill usage record")
		}
		switch r.Result {
		case "success", "failure", "loaded", "unfinished", "cancelled":
		default:
			return errors.New("invalid skill usage result")
		}
		if items[k] == nil {
			items[k] = k.item()
		}
		items[k].Calls = append(items[k].Calls, r)
	}
	return rows.Err()
}
