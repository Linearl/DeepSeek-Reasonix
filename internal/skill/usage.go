package skill

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
)

// UsageVersion is set once by the executable before building any controllers.
var UsageVersion = "dev"

type usageIdentity struct {
	Name   string `json:"name"`
	Scope  Scope  `json:"scope"`
	Plugin string `json:"plugin"`
	Path   string `json:"path"`
}

func identityOf(sk Skill) usageIdentity {
	return usageIdentity{sk.Name, sk.Scope, sk.Plugin, sk.Path}
}

func (v usageIdentity) valid() bool {
	return v.Name != "" && v.Path != "" && v.Scope != ""
}

func (v usageIdentity) key() string {
	b, _ := json.Marshal(v)
	return string(b)
}

type UsageOrigin struct {
	journal  *usageJournal
	identity usageIdentity
	id       string
}

func (s *Store) UsageOrigin(sk Skill) UsageOrigin {
	if s == nil || s.usage == nil {
		return UsageOrigin{}
	}
	return UsageOrigin{journal: s.usage, identity: identityOf(sk)}
}

// WithInvocationID binds a durable inbox invocation to its original receipt.
func (o UsageOrigin) WithInvocationID(id string) UsageOrigin {
	o.id = id
	return o
}

type usageCallKey struct{}

// A background receipt isn't an outcome. Only the job that inherited the
// profile invocation can settle it, never an ordinary task's parent.
func (o UsageOrigin) Resume(ctx, job context.Context) (context.Context, *UsageCall) {
	if o.journal == nil {
		return job, nil
	}
	call, _ := ctx.Value(usageCallKey{}).(*UsageCall)
	if call == nil || call.journal != o.journal || call.identity != o.identity {
		return job, nil
	}
	return context.WithValue(job, usageCallKey{}, call), call
}

type UsageCall struct {
	journal  *usageJournal
	id       string
	form     string
	identity usageIdentity
}

type usageEvent struct {
	id, parent, entry, trigger, form, result string
	at                                       int64
	identity                                 usageIdentity
}

// The ID belongs to the actual invocation, never to a replayable UI event,
// provider call ID, session, or the process-local slash sequence.
func (o UsageOrigin) Begin(ctx context.Context, entry string, explicit, execute bool) (context.Context, *UsageCall) {
	if o.journal == nil {
		return ctx, nil
	}
	if o.id == "" {
		o.id = rand.Text()
	}
	e := usageEvent{id: o.id, at: o.journal.now().UTC().UnixMilli(), identity: o.identity,
		entry: entry, trigger: "auto", form: "inline", result: "unfinished"}
	if explicit {
		e.trigger = "explicit"
	}
	if execute {
		e.form = "subagent"
	}
	if parent, _ := ctx.Value(usageCallKey{}).(*UsageCall); parent != nil {
		e.parent = parent.id
	}
	if !o.journal.write("begin", func(db *sql.DB) error { return o.journal.put(db, e) }) || !e.identity.valid() {
		// A failed child must never resolve its parent's outstanding record.
		return context.WithValue(ctx, usageCallKey{}, (*UsageCall)(nil)), nil
	}
	call := &UsageCall{journal: o.journal, id: e.id, form: e.form, identity: e.identity}
	return context.WithValue(ctx, usageCallKey{}, call), call
}

func (j *usageJournal) put(db *sql.DB, e usageEvent) error {
	if !e.identity.valid() {
		_, err := db.Exec("UPDATE meta SET unattributed=unattributed+1, gap=max(gap,?)", e.at)
		return err
	}
	res, err := db.Exec(`INSERT INTO calls(id,parent,at,identity,entry,trigger,form,result,version,host)
 VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		e.id, e.parent, e.at, e.identity.key(), e.entry, e.trigger, e.form, e.result, j.version, j.host)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 0 {
		return err
	}
	// A legacy replay can lack a pinned origin. A collision must break coverage.
	var same bool
	if err := db.QueryRow("SELECT identity=? AND form=? FROM calls WHERE id=?", e.identity.key(), e.form, e.id).Scan(&same); err != nil {
		return err
	}
	if !same {
		return errors.New("skill invocation identity mismatch")
	}
	return nil
}

func (c *UsageCall) End(err *error) {
	if p := recover(); p != nil {
		c.Finish(errors.New("interrupted"))
		panic(p)
	}
	c.Finish(*err)
}

func (c *UsageCall) Finish(err error) {
	if c == nil {
		return
	}
	result := "success"
	switch {
	case errors.Is(err, context.Canceled):
		result = "cancelled"
	case err != nil:
		result = "failure"
	case c.form == "inline":
		result = "loaded"
	}
	c.journal.write("finish", func(db *sql.DB) error {
		_, err := db.Exec("UPDATE calls SET result=? WHERE id=? AND result='unfinished' AND identity=? AND form=?", result, c.id, c.identity.key(), c.form)
		return err
	})
}

func (s *Store) RecordLoad(ctx context.Context, sk Skill, entry string, explicit bool) {
	s.UsageOrigin(sk).RecordLoad(ctx, entry, explicit)
}

func (o UsageOrigin) RecordLoad(ctx context.Context, entry string, explicit bool) {
	_, call := o.Begin(ctx, entry, explicit, false)
	call.Finish(nil)
}
