// Package collabchannel is task 349: chat channels as durable entities.
//
// 群聊本质 (2026-09-28 user definition):
//  1. one channel many conversations can talk in;
//  2. every conversation can send to it;
//  3. every member receives every message.
//
// tl1406 (2026-11-05 user rulings) supersedes clause 3 on HUMAN-owned
// channels: un-mentioned speech routes to the deputy manager alone (the task
// dispatcher / default recipient, ruling Q1=A); with no deputy appointed it
// delivers to nobody and the desktop prompts the human (Q3); an explicit
// @-mention delivers only to the @'d members. Ordinary members are never
// delivered or woken — they read history on demand (channel_read), push-free
// (Q2). Ownerless / session-owned channels keep the original fan-out-all
// semantics (the deputy concept does not exist there; migration contract).
//
// Shape (0928 拍板4 + 方案 §3b): the channel is a VIRTUAL address plus
// tool-layer expansion to single sends — there is no second delivery channel.
// Publish writes the message to the channel's SQLite entity (the pub/sub
// log), then fans out per member through the SAME sessioncollab MailStore the
// task-309 mailbox uses (铁律 8), pacing members 2-5s apart with delivery=
// followup so an idle member is never steer-woken, under a per-channel hourly
// message cap (429 storm governance). Per-recipient delivered/read live in
// their own fanout rows — one member's state never overwrites another's.
//
// Task 803 (人机混合真群聊): members carry a type (session | human) and the
// channel carries a single owner (conversation or the human, fixed identity
// human:local — 一期继任规则: the owner cannot leave, no successor rule yet).
// The human joins/speaks through the same Publish/fan-out path; the fan-out
// settles human rows delivered WITHOUT any mailbox delivery (the UI is the
// human's inbox — MarkHumanVisible drives read state), so the storm
// governance (hourly cap, one publish path) covers human speech unchanged.
package collabchannel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/internal/sessioncollab"

	_ "modernc.org/sqlite" // registers the "sqlite" driver (house pattern: projectiondb/topicstate)
)

// schemaVersion v6 (tl2099): channels.human_muted — the human do-not-disturb
// switch (人类免扰: a muted channel's messages produce no human-facing
// notification surface; the human can still open the channel and read
// everything — mute gates notifications, never visibility). Additive
// migration, same pattern as the v2→…→v5 columns; 0 = unmuted, so every
// pre-v6 row keeps today's semantics unchanged.
const schemaVersion = 6

// ErrHourlyCap is the per-channel 429 guard: publish refused until the
// rolling hour window frees up.
var ErrHourlyCap = errors.New("collabchannel: hourly message cap reached")

// ErrNotFound reports an unknown channel reference (name or id).
var ErrNotFound = errors.New("collabchannel: channel not found")

// ErrNotSender rejects a cancel by anyone but the original sender (取消消息
// 是发送方权利，不是管理员权利 — one session cannot retract another's line).
var ErrNotSender = errors.New("collabchannel: only the sender can cancel a message")

// ErrOwnerCannotLeave rejects the owner stepping down or being removed
// (任务 803：群主可为对话或人类；继任规则一期 = 拒绝最后一个群主退出 —
// the channels table holds exactly one owner, so the owner IS the last one).
var ErrOwnerCannotLeave = errors.New("collabchannel: the channel owner cannot leave (no successor rule yet)")

// ErrNotOwner rejects owner-only management (Invite / RemoveMember) by anyone
// but the channel's owner. A pre-803 channel has no owner at all — its
// membership stays as-is until an owner surface migrates it.
var ErrNotOwner = errors.New("collabchannel: only the channel owner may do that")

// Member types (任务 803 ①: members.type 枚举). Pre-803 rows read as
// MemberTypeSession — additive migration, old channels keep their semantics.
const (
	MemberTypeSession = "session"
	MemberTypeHuman   = "human"
)

// HumanLocal is the fixed human identity (任务 803 ②): the desktop is a
// single-user app, so the local human has exactly one well-known contact id.
// It participates in channels like any session contact — Publish as sender,
// fan-out as recipient (with mailbox delivery SKIPPED: the human reads the
// channel in the UI, never through the task-309 mailbox), per-recipient
// delivered/read rows included.
const HumanLocal = "human:local"

// DefaultHourlyCap is the storm ceiling for a channel that sets no explicit
// limit (429: 单群每小时消息上限).
const DefaultHourlyCap = 30

// Store is the channel entity over SQLite beside the mail directory.
type Store struct {
	db   *sql.DB
	mail *sessioncollab.MailStore

	// now is the ms clock (injectable for tests).
	now func() int64
	// pace returns the delay before member i of a fan-out (i >= 1); nil keeps
	// the production 2-5s jitter (429 错峰).
	pace func(i int) time.Duration
	// sleep honors pace (injectable so tests run instantly).
	sleep func(time.Duration)

	// drainMu serializes fan-out drains across goroutines (per-connection
	// SQLite writers must not interleave a claim/ack pair).
	drainMu sync.Mutex
}

// Open builds a store over mailDir (channels.db lives beside the mail files —
// the channel layer shares the mailbox root by design) and pairs it with the
// task-309 MailStore it fans out through.
func Open(mailDir string) (*Store, error) {
	if strings.TrimSpace(mailDir) == "" {
		return nil, errors.New("collabchannel: mail directory is required")
	}
	if err := os.MkdirAll(mailDir, 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", diskFileDSN(filepath.Join(mailDir, "channels.db")))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	for _, pragma := range []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA busy_timeout=2000`,
		`PRAGMA foreign_keys=ON`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("collabchannel: %s: %w", pragma, err)
		}
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{
		db:    db,
		mail:  sessioncollab.NewMailStore(mailDir),
		now:   func() int64 { return time.Now().UnixMilli() },
		sleep: time.Sleep,
	}, nil
}

// SetClock overrides the ms clock (tests).
func (s *Store) SetClock(now func() int64) { s.now = now }

// SetPace overrides the inter-member delay (tests run with 0; production
// defaults to the 2-5s jitter below).
func (s *Store) SetPace(pace func(i int) time.Duration) { s.pace = pace }

func defaultPace(int) time.Duration {
	// 2-5s jitter: spreads a fan-out so a burst never lands as a burst
	// (task 349 429 治理 — 展开层错峰).
	const span = int64(4) // 2,3,4,5 seconds
	n := time.Now().UnixNano()
	return time.Duration(2+(n%span+span)%span) * time.Second
}

func migrate(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS channels (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			topic TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			hourly_limit INTEGER NOT NULL DEFAULT ` + fmt.Sprint(DefaultHourlyCap) + `
		)`,
		`CREATE TABLE IF NOT EXISTS members (
			channel_id TEXT NOT NULL,
			contact TEXT NOT NULL,
			joined_at INTEGER NOT NULL,
			PRIMARY KEY (channel_id, contact)
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id TEXT PRIMARY KEY,
			channel_id TEXT NOT NULL,
			at INTEGER NOT NULL,
			sender TEXT NOT NULL,
			body TEXT NOT NULL,
			cancelled_at INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_channel_at ON messages (channel_id, at)`,
		`CREATE TABLE IF NOT EXISTS fanout (
			message_id TEXT NOT NULL,
			member TEXT NOT NULL,
			fanout_id TEXT NOT NULL,
			state TEXT NOT NULL DEFAULT 'queued',
			error TEXT NOT NULL DEFAULT '',
			delivered_at INTEGER,
			read_at INTEGER,
			PRIMARY KEY (message_id, member)
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("collabchannel: migrate: %w", err)
		}
	}
	// v1→v2: 取消墓碑列。旧库（schema v1）靠 ALTER 补列；新库 CREATE 已带，
	// 重复列报错按已存在忽略（SQLite: "duplicate column name"）。
	if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN cancelled_at INTEGER`); err != nil &&
		!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("collabchannel: migrate cancelled_at: %w", err)
	}
	// v2→v3 (任务 803 ①): 成员类型 + 群主列，全部 additive——老成员补默认
	// 'session'，老 channel 的 owner 列为空串（= 无群主，语义不变）；无数据
	// 迁移，不改任何既有行的值。
		// v3→v4 (任务 856 ⑤): 单副管理员列，additive——老群 deputy 为空串
		// （= 无副管理员，语义不变）；无数据迁移，不改任何既有行的值。
		// v4→v5 (tl1721): 消息清空墓碑列，additive——老群 cleared_at 为 NULL
		// （= 从未清空，语义不变）；无数据迁移，不改任何既有行的值。
		// v5→v6 (tl2099): 人类免扰列，additive——老群 human_muted 为 0
		// （= 未免扰，语义不变）；无数据迁移，不改任何既有行的值。
		for _, col := range []string{
			`ALTER TABLE members ADD COLUMN type TEXT NOT NULL DEFAULT '` + MemberTypeSession + `'`,
			`ALTER TABLE channels ADD COLUMN owner_type TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE channels ADD COLUMN owner_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE channels ADD COLUMN deputy_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE channels ADD COLUMN cleared_at INTEGER`,
			`ALTER TABLE channels ADD COLUMN human_muted INTEGER NOT NULL DEFAULT 0`,
		} {
		if _, err := db.Exec(col); err != nil &&
			!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("collabchannel: migrate %q: %w", col, err)
		}
	}
	_, err := db.Exec(`INSERT INTO meta (key, value) VALUES ('schema_version', ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprint(schemaVersion))
	return err
}

// diskFileDSN mirrors the topicstate/projectiondb file URI (Windows drive →
// /C:/... path form) plus the two pragmas every store here wants.
func diskFileDSN(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slash := filepath.ToSlash(abs)
	if runtime.GOOS == "windows" && len(slash) >= 2 && slash[1] == ':' {
		slash = "/" + slash
	}
	u := &url.URL{Scheme: "file", Path: slash}
	return u.String() + "?_pragma=busy_timeout%282000%29&_pragma=foreign_keys%281%29"
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// Member is one membership row with its type (任务 803 ①: session | human).
// Pre-803 rows surface as MemberTypeSession via the additive migration.
type Member struct {
	Contact  string `json:"contact"`
	Type     string `json:"type"`
	JoinedAt int64  `json:"joinedAt"`
}

// Channel is one entity row plus its membership (查看频道 payload).
type Channel struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Topic       string   `json:"topic,omitempty"`
	CreatedAt   int64    `json:"createdAt"`
	HourlyLimit int      `json:"hourlyLimit"`
	Members     []string `json:"members"`
	Messages    int      `json:"messages"`
	// 任务 803 ①: owner identity (human or session) + per-member types.
	// Empty OwnerType/OwnerID = a pre-803 channel with no owner — old
	// semantics unchanged. MemberDetails mirrors Members with types; both
	// stay so the 409 panel's existing []string render keeps compiling.
	OwnerType string `json:"ownerType,omitempty"`
	OwnerID   string `json:"ownerId,omitempty"`
	// 任务 856 ⑤: the single deputy manager (empty = none). A deputy carries
	// the ChannelInvite permission (same as the owner); removal stays
	// owner-only. Only a human-owned channel gets one (the SetDeputy API is
	// human-called by construction).
	DeputyID string `json:"deputyId,omitempty"`
	// tl2099: the human do-not-disturb switch (人类免扰). A muted channel's
	// messages surface NO human notification (the desktop red dot consumes
	// this flag); the human can still open the channel and read everything —
	// mute gates notifications, never visibility. Agent-created groups start
	// muted (方案③); human-created groups start unmuted.
	HumanMuted bool `json:"humanMuted,omitempty"`
	// tl1721: the message-clear tombstone (ms epoch; 0/omitted = nothing
	// cleared). History reads hide messages at/below this point for EVERY
	// member (the channel log is shared state); restore zeroes it.
	ClearedAt     int64    `json:"clearedAt,omitempty"`
	MemberDetails []Member `json:"memberDetails,omitempty"`
}

// Message is one channel-side record (获取消息 payload).
type Message struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	At      int64  `json:"at"`
	Sender  string `json:"sender"`
	Body    string `json:"body"`
	// CancelledAt is the cancel tombstone (取消消息): 0 = live. A cancelled
	// message keeps its history line but stops pending fan-out and is marked
	// in every later read/export.
	CancelledAt int64 `json:"cancelledAt,omitempty"`
	// tl1406 publish-time routing annotations. Set ONLY on the Publish /
	// PublishWithMentionNames return — history reads build the record from the
	// messages table alone, so these never serialize there. RoutedTo lists the
	// members a fan-out row was actually queued for (the deputy under
	// un-mentioned speech, the @'d members under explicit mentions; the sender
	// is never routed to themselves) — channel_send reports it as queuedFor.
	// Deputyless marks the human-owned + un-mentioned + no-deputy branch
	// (ruling Q3): zero delivery, and the desktop prompts the human to
	// appoint one.
	RoutedTo   []string `json:"routedTo,omitempty"`
	Deputyless bool     `json:"deputyless,omitempty"`
}

// CancelResult reports what one cancel touched: the tombstone time, how many
// queued fan-out rows were stopped before delivery, and how many had already
// been delivered. Delivered copies stay (the task-309 inbox belongs to the
// recipient — there is no cross-owner inbox rewrite); the tombstone is what
// every later channel read / md export shows.
type CancelResult struct {
	MessageID        string `json:"messageId"`
	Channel          string `json:"channel"`
	CancelledAt      int64  `json:"cancelledAt"`
	CancelledQueued  int    `json:"cancelledQueued"`
	AlreadyDelivered int    `json:"alreadyDelivered"`
	AlreadyCancelled bool   `json:"alreadyCancelled"`
}

// FanoutRow is the per-recipient delivery state of one channel message
// (per-recipient delivered/read — one row per member, never merged).
type FanoutRow struct {
	MessageID   string `json:"messageId"`
	Member      string `json:"member"`
	FanoutID    string `json:"fanoutId"`
	State       string `json:"state"` // queued | delivered | failed
	Error       string `json:"error,omitempty"`
	DeliveredAt int64  `json:"deliveredAt,omitempty"`
	ReadAt      int64  `json:"readAt,omitempty"`
}

// FanoutStats summarizes one drain pass.
type FanoutStats struct {
	Queued    int `json:"queued"`
	Delivered int `json:"delivered"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`   // already in the member's inbox (crash retry)
	Cancelled int `json:"cancelled"` // row stopped by a cancel between claim and deliver
	// GuardUnknown counts members skipped because the cancel guard itself
	// could not be read (tl1323: busy timeout / connection failure / fan-out
	// row deleted mid-drain). Fail-closed: never deliver on an unreadable
	// guard, and leave the trace for after-the-fact attribution.
	GuardUnknown int `json:"guard_unknown"`
	// HumanSkipped counts human-member rows settled WITHOUT mailbox delivery
	// (任务 803 ④: fan-out 对 human 成员跳过邮箱投递只落库 — the human reads
	// the channel in the UI; a mailbox copy would bury them under agent wake
	// mails). The row still lands as delivered, so per-recipient read state
	// keeps working.
	HumanSkipped int `json:"humanSkipped,omitempty"`
}

// resolve maps a channel name-or-id to its id.
func (s *Store) resolve(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("%w: empty reference", ErrNotFound)
	}
	var id string
	err := s.db.QueryRow(`SELECT id FROM channels WHERE id = ? OR name = ?`, ref, ref).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %q", ErrNotFound, ref)
	}
	return id, err
}

// CreateChannel registers a channel entity with its founding members
// (Go API: the three agent tools are list/read/send by 0928 ruling; creation
// belongs to a future panel/host surface). No owner — pre-803 semantics.
func (s *Store) CreateChannel(name, topic string, hourlyLimit int, members ...string) (Channel, error) {
	return s.CreateChannelWithOwner(name, topic, hourlyLimit, "", "", members...)
}

// CreateChannelWithOwner is 803 ①: the founding owner may be a conversation
// (MemberTypeSession) or the human (MemberTypeHuman). The owner is always
// inserted as a member with their own type; the remaining members... join as
// sessions (the human joins a group through the owner insert or JoinHuman).
// Empty ownerType/ownerID behaves exactly like CreateChannel.
func (s *Store) CreateChannelWithOwner(name, topic string, hourlyLimit int, ownerType, ownerID string, members ...string) (Channel, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Channel{}, errors.New("collabchannel: channel name is required")
	}
	ownerType, ownerID = strings.TrimSpace(ownerType), strings.TrimSpace(ownerID)
	if (ownerType == "") != (ownerID == "") {
		return Channel{}, errors.New("collabchannel: owner type and id must be set together")
	}
	if ownerType != "" && ownerType != MemberTypeSession && ownerType != MemberTypeHuman {
		return Channel{}, fmt.Errorf("collabchannel: unknown member type %q", ownerType)
	}
	if hourlyLimit <= 0 {
		hourlyLimit = DefaultHourlyCap
	}
	id := newID("chan_")
	now := s.now()
	tx, err := s.db.Begin()
	if err != nil {
		return Channel{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO channels (id, name, topic, created_at, hourly_limit, owner_type, owner_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, name, strings.TrimSpace(topic), now, hourlyLimit, ownerType, ownerID); err != nil {
		return Channel{}, fmt.Errorf("collabchannel: create %q: %w", name, err)
	}
	if ownerID != "" {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO members (channel_id, contact, joined_at, type) VALUES (?, ?, ?, ?)`,
			id, ownerID, now, ownerType); err != nil {
			return Channel{}, err
		}
	}
	seen := map[string]bool{ownerID: true}
	for _, m := range members {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		if _, err := tx.Exec(`INSERT OR IGNORE INTO members (channel_id, contact, joined_at, type) VALUES (?, ?, ?, ?)`,
			id, m, now, MemberTypeSession); err != nil {
			return Channel{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Channel{}, err
	}
	return s.Channel(id)
}

// CreateChannelAsDeputy is tl2099 方案①②③: the deputy-manager's founding
// surface. The channel is ALWAYS human-owned (owner = human:local — the human
// is every agent-founded group's owner, so the human can always open and read
// the full history; 零新权限模型), starts human-muted (方案③ 建群默认免扰开)
// and carries a deputy appointed by the creating deputy-manager: empty
// deputyID = the creator self-appoints (自任), otherwise it names the deputy
// (派他) who must be a session member of the new group.
//
// The ENTRY-LEVEL eligibility check (the caller must currently be the deputy
// of some human-owned channel — 方案① 建群资格) lives with the caller face
// (the agent tool / ContactIsDeputyOfHumanChannel); this constructor only
// enforces the structural guards. creatorID is inserted as a session member
// (the task dispatcher belongs in the group it founds). One transaction:
// a crash can never leave a founderless or unmuted half-created group.
func (s *Store) CreateChannelAsDeputy(name, topic string, hourlyLimit int, creatorID, deputyID string, members ...string) (Channel, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Channel{}, errors.New("collabchannel: channel name is required")
	}
	creatorID = strings.TrimSpace(creatorID)
	if creatorID == "" {
		return Channel{}, errors.New("collabchannel: creator identity is required")
	}
	if creatorID == HumanLocal {
		return Channel{}, errors.New("collabchannel: the human does not found groups through the deputy entry")
	}
	deputyID = strings.TrimSpace(deputyID)
	if deputyID == HumanLocal {
		return Channel{}, errors.New("collabchannel: the human cannot be the deputy (deputies are conversations)")
	}
	if deputyID == "" {
		deputyID = creatorID // 方案② 缺省=建群者自任
	}
	if hourlyLimit <= 0 {
		hourlyLimit = DefaultHourlyCap
	}
	id := newID("chan_")
	now := s.now()
	tx, err := s.db.Begin()
	if err != nil {
		return Channel{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO channels (id, name, topic, created_at, hourly_limit, owner_type, owner_id, deputy_id, human_muted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)`,
		id, name, strings.TrimSpace(topic), now, hourlyLimit, MemberTypeHuman, HumanLocal, deputyID); err != nil {
		return Channel{}, fmt.Errorf("collabchannel: create %q: %w", name, err)
	}
	// The human owner is a founding member (type human — same as
	// CreateChannelWithOwner's owner insert).
	if _, err := tx.Exec(`INSERT OR IGNORE INTO members (channel_id, contact, joined_at, type) VALUES (?, ?, ?, ?)`,
		id, HumanLocal, now, MemberTypeHuman); err != nil {
		return Channel{}, err
	}
	// Creator + the named members join as sessions; the deputy must end up a
	// session member of the group it manages (SetDeputy 同款约束).
	seen := map[string]bool{HumanLocal: true}
	joined := map[string]bool{}
	for _, m := range append([]string{creatorID}, members...) {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		joined[m] = true
		if _, err := tx.Exec(`INSERT OR IGNORE INTO members (channel_id, contact, joined_at, type) VALUES (?, ?, ?, ?)`,
			id, m, now, MemberTypeSession); err != nil {
			return Channel{}, err
		}
	}
	if !joined[deputyID] {
		return Channel{}, fmt.Errorf("collabchannel: deputy %q must be a member of the new group (add it to members, or leave deputy empty to self-appoint)", deputyID)
	}
	if err := tx.Commit(); err != nil {
		return Channel{}, err
	}
	return s.Channel(id)
}

// ContactIsDeputyOfHumanChannel is tl2099 方案①'s eligibility predicate: the
// contact currently holds the deputy seat of at least one human-owned channel.
// This is the agent-side channel_create entry check (建群资格 = 调用者当前是
// 某 human 群的副管理员) — evaluated at call time, never cached.
func (s *Store) ContactIsDeputyOfHumanChannel(contactID string) (bool, error) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return false, nil
	}
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM channels WHERE deputy_id = ? AND owner_type = ? AND owner_id = ? LIMIT 1`,
		contactID, MemberTypeHuman, HumanLocal).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// SetHumanMuted flips the human do-not-disturb switch (tl2099 方案③ 的
// 关闭半边: the human un-mutes from the channel detail drawer to bring the
// group's notifications back). A human preference over the human's own noise
// surface — it touches no membership and no permission, so there is no actor
// gate (the agent tool face never exposes it; the desktop UI is the only
// caller by construction, same shape as UnsetDeputy). Idempotent.
func (s *Store) SetHumanMuted(ref string, muted bool) (Channel, error) {
	id, err := s.resolve(ref)
	if err != nil {
		return Channel{}, err
	}
	flag := 0
	if muted {
		flag = 1
	}
	if _, err := s.db.Exec(`UPDATE channels SET human_muted = ? WHERE id = ?`, flag, id); err != nil {
		return Channel{}, err
	}
	return s.Channel(id)
}

// Join adds a member (idempotent).
func (s *Store) Join(ref, contact string) error {
	return s.memberOp(ref, contact, true, MemberTypeSession)
}

// JoinHuman brings the local human into a channel (任务 803 ②③: the human
// joins with the fixed identity human:local, typed MemberTypeHuman; idempotent).
func (s *Store) JoinHuman(ref string) error {
	return s.memberOp(ref, HumanLocal, true, MemberTypeHuman)
}

// Leave removes a member (idempotent) — but the channel owner cannot leave
// (任务 803 ①: 一期继任规则 = 拒绝最后一个群主退出; the single-owner row IS
// the last owner). Removing the owner requires handing the channel over, a
// successor rule that does not exist yet.
func (s *Store) Leave(ref, contact string) error {
	contact = strings.TrimSpace(contact)
	id, err := s.resolve(ref)
	if err != nil {
		return err
	}
	ownerType, ownerID, err := s.ownerOf(id)
	if err != nil {
		return err
	}
	if ownerID != "" && contact == ownerID {
		return fmt.Errorf("%w: %s owns this channel (%s)", ErrOwnerCannotLeave, ownerID, ownerType)
	}
	return s.memberOp(id, contact, false, "")
}

// Invite adds session members — owner OR deputy (任务 803 ③ 群主权限; 任务
// 856 ⑤: the deputy carries the same invite permission). Idempotent per
// contact. A channel with no owner (pre-803) rejects: its membership is
// frozen until an owner surface takes it over.
func (s *Store) Invite(ref, actor string, contacts ...string) error {
	actor = strings.TrimSpace(actor)
	id, err := s.requireManager(ref, actor)
	if err != nil {
		return err
	}
	for _, c := range contacts {
		if err := s.memberOp(id, c, true, MemberTypeSession); err != nil {
			return err
		}
	}
	return nil
}

// RemoveMember kicks one member — owner-only, and never the owner themselves
// (same last-owner rule as Leave).
func (s *Store) RemoveMember(ref, actor, target string) error {
	actor = strings.TrimSpace(actor)
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("collabchannel: target member is required")
	}
	id, err := s.requireOwner(ref, actor)
	if err != nil {
		return err
	}
	if target == actor {
		// Removing yourself as owner = leaving as owner → refused.
		return fmt.Errorf("%w: the owner cannot remove themselves", ErrOwnerCannotLeave)
	}
	return s.memberOp(id, target, false, "")
}

// Dissolve destroys the channel outright (tl1217): members, messages and
// fanout rows go with it in one transaction. Owner-only — the mirror of
// CreateChannelWithOwner, and the exit the owner never had: Leave refuses the
// owner (803 last-owner rule), so a human-founded group was undestroyable
// (the 20261028 deadlock: no invite worked, no leave allowed, no dissolve
// existed). The deputy does NOT inherit this — removal stays owner-only, same
// as RemoveMember. Unknown refs fail with ErrNotFound via resolve.
func (s *Store) Dissolve(ref, actor string) error {
	if strings.TrimSpace(actor) == "" {
		return errors.New("collabchannel: actor identity is required")
	}
	id, err := s.requireOwner(ref, actor)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// fanout keys on message_id only (no channel_id column) — clear it first,
	// while the messages subquery can still see its rows.
	if _, err := tx.Exec(`DELETE FROM fanout WHERE message_id IN (SELECT id FROM messages WHERE channel_id = ?)`, id); err != nil {
		return fmt.Errorf("collabchannel: dissolve fanout %s: %w", id, err)
	}
	for _, stmt := range []string{
		`DELETE FROM messages WHERE channel_id = ?`,
		`DELETE FROM members WHERE channel_id = ?`,
		`DELETE FROM channels WHERE id = ?`,
	} {
		if _, err := tx.Exec(stmt, id); err != nil {
			return fmt.Errorf("collabchannel: dissolve %s: %w", id, err)
		}
	}
	return tx.Commit()
}

// ClearResult reports what one history clear touched (tl1721): the tombstone
// time, how many messages this clear point newly hides, how many still-queued
// fan-out rows were stopped before delivery, and how many copies had already
// been delivered into member mailboxes. Delivered copies stay — the task-309
// inbox belongs to the recipient, the same boundary single-message Cancel
// draws (no cross-owner inbox rewrite).
type ClearResult struct {
	Channel          string `json:"channel"`
	ClearedAt        int64  `json:"clearedAt"`
	ClearedMessages  int    `json:"clearedMessages"`
	CancelledQueued  int    `json:"cancelledQueued"`
	AlreadyDelivered int    `json:"alreadyDelivered"`
	WasCleared       bool   `json:"wasCleared"` // true = a tombstone already existed and this call moved it forward
}

// ClearHistory tombstones the channel's shared history (tl1721 消息清空,
// entry: the chat-detail panel): every read path (channel_read / the human
// message view / ExportMarkdown / roster counts) hides messages published at
// or below the tombstone FOR EVERY MEMBER — the channel log is shared state,
// so this is a visible change for the whole group, not a local read-state
// reset. Soft delete by design: the rows stay in SQLite, RestoreHistory zeroes
// the tombstone and the history is fully back (宪法「怎么退」). Still-queued
// fan-out rows of the cleared range flip to cancelled (a message that is about
// to be hidden is not delivered afterwards; the drain's pre-delivery re-check
// makes this win against an in-flight pass, same guard as Cancel). Copies
// already delivered are NOT retracted. Owner-only (requireOwner — the removal
// side of channel management; the deputy carries invite only, 856 ⑤).
// Re-clearing moves the tombstone forward (WasCleared=true); publishing after
// a clear works normally — new lines land above it and are visible.
func (s *Store) ClearHistory(ref, actor string) (ClearResult, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return ClearResult{}, errors.New("collabchannel: actor identity is required")
	}
	id, err := s.requireOwner(ref, actor)
	if err != nil {
		return ClearResult{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ClearResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var old sql.NullInt64
	if err := tx.QueryRow(`SELECT cleared_at FROM channels WHERE id = ?`, id).Scan(&old); err != nil {
		return ClearResult{}, err
	}
	res := ClearResult{Channel: id, ClearedAt: s.now(), WasCleared: old.Valid && old.Int64 > 0}

	// Newly hidden = visible messages at/below the new tombstone (messages
	// below an older tombstone were already hidden — they stay hidden).
	hideFrom := int64(0)
	if old.Valid && old.Int64 > 0 {
		hideFrom = old.Int64
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ? AND at <= ? AND at > ?`,
		id, res.ClearedAt, hideFrom).Scan(&res.ClearedMessages); err != nil {
		return ClearResult{}, err
	}
	// Stop pending delivery for the cleared range (fanout keys on message_id
	// only — no channel_id column, hence the message-id subselect).
	qr, err := tx.Exec(`UPDATE fanout SET state = 'cancelled'
		WHERE state = 'queued' AND message_id IN
			(SELECT id FROM messages WHERE channel_id = ? AND at <= ?)`, id, res.ClearedAt)
	if err != nil {
		return ClearResult{}, fmt.Errorf("collabchannel: clear fanout %s: %w", id, err)
	}
	if n, err := qr.RowsAffected(); err == nil {
		res.CancelledQueued = int(n)
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM fanout WHERE state = 'delivered' AND message_id IN
		(SELECT id FROM messages WHERE channel_id = ? AND at <= ? AND at > ?)`,
		id, res.ClearedAt, hideFrom).Scan(&res.AlreadyDelivered); err != nil {
		return ClearResult{}, err
	}
	if _, err := tx.Exec(`UPDATE channels SET cleared_at = ? WHERE id = ?`, res.ClearedAt, id); err != nil {
		return ClearResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ClearResult{}, err
	}
	return res, nil
}

// RestoreHistory lifts the clear tombstone (tl1721 的「怎么退」): every hidden
// message becomes visible again on the next read, for every member, and the
// roster count returns. Owner-only. Idempotent — restoring a never-cleared
// (or already-restored) channel is a no-op that still returns the channel.
func (s *Store) RestoreHistory(ref, actor string) (Channel, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return Channel{}, errors.New("collabchannel: actor identity is required")
	}
	id, err := s.requireOwner(ref, actor)
	if err != nil {
		return Channel{}, err
	}
	if _, err := s.db.Exec(`UPDATE channels SET cleared_at = 0 WHERE id = ?`, id); err != nil {
		return Channel{}, err
	}
	return s.Channel(id)
}

// requireOwner resolves the channel and checks the actor owns it.
func (s *Store) requireOwner(ref, actor string) (string, error) {
	if actor == "" {
		return "", errors.New("collabchannel: actor identity is required")
	}
	id, err := s.resolve(ref)
	if err != nil {
		return "", err
	}
	_, ownerID, err := s.ownerOf(id)
	if err != nil {
		return "", err
	}
	if ownerID == "" || ownerID != actor {
		return "", fmt.Errorf("%w: %q is not the owner of %s", ErrNotOwner, actor, ref)
	}
	return id, nil
}

// requireManager resolves the channel and checks the actor may manage
// membership (owner or deputy — 任务 856 ⑤; removal stays owner-only, so
// RemoveMember keeps requireOwner).
func (s *Store) requireManager(ref, actor string) (string, error) {
	if actor == "" {
		return "", errors.New("collabchannel: actor identity is required")
	}
	id, err := s.resolve(ref)
	if err != nil {
		return "", err
	}
	deputy, err := s.deputyOf(id)
	if err != nil {
		return "", err
	}
	if deputy != "" && deputy == actor {
		return id, nil
	}
	_, ownerID, err := s.ownerOf(id)
	if err != nil {
		return "", err
	}
	if ownerID == "" || ownerID != actor {
		if deputy != "" {
			return "", fmt.Errorf("%w: %q is neither the owner nor the deputy of %s", ErrNotOwner, actor, ref)
		}
		return "", fmt.Errorf("%w: %q is not the owner of %s", ErrNotOwner, actor, ref)
	}
	return id, nil
}

// deputyOf reads the channel's deputy column (empty = none).
func (s *Store) deputyOf(channelID string) (string, error) {
	var deputy string
	err := s.db.QueryRow(`SELECT COALESCE(deputy_id, '') FROM channels WHERE id = ?`, channelID).Scan(&deputy)
	return deputy, err
}

// SetDeputy appoints the single deputy manager (任务 856 ⑤). Only the HUMAN
// owner of a human-owned channel may appoint (the session side has no
// deputy-setting surface — 与群主对称、一期单副管理员); the target must be a
// session MEMBER of the channel (never the owner, never the human). A
// re-appointment replaces the previous deputy.
func (s *Store) SetDeputy(ref, contactID string) (Channel, error) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return Channel{}, errors.New("collabchannel: deputy contact is required")
	}
	id, err := s.resolve(ref)
	if err != nil {
		return Channel{}, err
	}
	ownerType, ownerID, err := s.ownerOf(id)
	if err != nil {
		return Channel{}, err
	}
	if ownerID == "" {
		return Channel{}, fmt.Errorf("%w: %s has no owner (pre-803 channel)", ErrNotOwner, ref)
	}
	if ownerType != MemberTypeHuman || ownerID != HumanLocal {
		return Channel{}, fmt.Errorf("%w: only a human-owned channel can appoint a deputy (%s is owned by %s:%s)", ErrNotOwner, ref, ownerType, ownerID)
	}
	if contactID == ownerID {
		return Channel{}, fmt.Errorf("%w: the owner cannot be their own deputy", ErrNotOwner)
	}
	if contactID == HumanLocal {
		return Channel{}, errors.New("collabchannel: the human cannot be the deputy (deputies are conversations)")
	}
	members, err := s.Members(id)
	if err != nil {
		return Channel{}, err
	}
	isMember := false
	for _, m := range members {
		if m.Contact == contactID {
			isMember = m.Type == MemberTypeSession
			break
		}
	}
	if !isMember {
		return Channel{}, fmt.Errorf("collabchannel: %q is not a session member of %s", contactID, ref)
	}
	if _, err := s.db.Exec(`UPDATE channels SET deputy_id = ? WHERE id = ?`, contactID, id); err != nil {
		return Channel{}, err
	}
	return s.Channel(id)
}

// UnsetDeputy clears the deputy appointment (idempotent — clearing an empty
// deputy is a no-op that still returns the channel).
func (s *Store) UnsetDeputy(ref string) (Channel, error) {
	id, err := s.resolve(ref)
	if err != nil {
		return Channel{}, err
	}
	if _, err := s.db.Exec(`UPDATE channels SET deputy_id = '' WHERE id = ?`, id); err != nil {
		return Channel{}, err
	}
	return s.Channel(id)
}

// ownerOf reads the channel's owner columns (empty strings = no owner).
func (s *Store) ownerOf(channelID string) (ownerType, ownerID string, err error) {
	err = s.db.QueryRow(`SELECT COALESCE(owner_type, ''), COALESCE(owner_id, '') FROM channels WHERE id = ?`,
		channelID).Scan(&ownerType, &ownerID)
	return ownerType, ownerID, err
}

func (s *Store) memberOp(ref, contact string, add bool, mtype string) error {
	contact = strings.TrimSpace(contact)
	if contact == "" {
		return errors.New("collabchannel: contact is required")
	}
	id, err := s.resolve(ref)
	if err != nil {
		return err
	}
	if add {
		if mtype != MemberTypeSession && mtype != MemberTypeHuman {
			return fmt.Errorf("collabchannel: unknown member type %q", mtype)
		}
		_, err = s.db.Exec(`INSERT OR IGNORE INTO members (channel_id, contact, joined_at, type) VALUES (?, ?, ?, ?)`,
			id, contact, s.now(), mtype)
	} else {
		_, err = s.db.Exec(`DELETE FROM members WHERE channel_id = ? AND contact = ?`, id, contact)
	}
	return err
}

// Channel loads one channel by ref.
func (s *Store) Channel(ref string) (Channel, error) {
	id, err := s.resolve(ref)
	if err != nil {
		return Channel{}, err
	}
	var c Channel
	err = s.db.QueryRow(`SELECT id, name, topic, created_at, hourly_limit, COALESCE(owner_type, ''), COALESCE(owner_id, ''), COALESCE(deputy_id, ''), COALESCE(human_muted, 0), COALESCE(cleared_at, 0) FROM channels WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Topic, &c.CreatedAt, &c.HourlyLimit, &c.OwnerType, &c.OwnerID, &c.DeputyID, &c.HumanMuted, &c.ClearedAt)
	if err != nil {
		return Channel{}, err
	}
	c.MemberDetails, err = s.Members(id)
	if err != nil {
		return Channel{}, err
	}
	c.Members = make([]string, 0, len(c.MemberDetails))
	for _, m := range c.MemberDetails {
		c.Members = append(c.Members, m.Contact)
	}
	// tl1721: the roster count is the VISIBLE count — messages hidden by a
	// clear tombstone stop counting (restore brings them and the count back).
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ? AND (? = 0 OR at > ?)`, id, c.ClearedAt, c.ClearedAt).Scan(&c.Messages)
	return c, nil
}

// clearedAtOf reads the channel's clear tombstone (0 = nothing cleared).
func (s *Store) clearedAtOf(channelID string) (int64, error) {
	var cleared sql.NullInt64
	err := s.db.QueryRow(`SELECT cleared_at FROM channels WHERE id = ?`, channelID).Scan(&cleared)
	if err != nil {
		return 0, err
	}
	if !cleared.Valid {
		return 0, nil
	}
	return cleared.Int64, nil
}

// Members lists one channel's membership with types (任务 803: 成员类型对
// UI/导出可见). Pre-803 rows read as MemberTypeSession.
func (s *Store) Members(ref string) ([]Member, error) {
	id, err := s.resolve(ref)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT contact, COALESCE(type, '`+MemberTypeSession+`'), joined_at
		FROM members WHERE channel_id = ? ORDER BY joined_at, contact`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.Contact, &m.Type, &m.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) membersOf(channelID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT contact FROM members WHERE channel_id = ? ORDER BY joined_at, contact`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListChannels answers 查看频道: every channel with membership and message
// counts, newest first.
func (s *Store) ListChannels() ([]Channel, error) {
	rows, err := s.db.Query(`SELECT id FROM channels ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(ids))
	for _, id := range ids {
		c, err := s.Channel(id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Publish is the pub/sub write half: the message lands in the channel's
// SQLite log AND gets one queued fan-out row per ROUTED recipient (tl1406
// routing: explicit @-mentions → those members only; un-mentioned → the
// deputy manager alone; no deputy on a human-owned channel → nobody, with
// Deputyless set so the desktop can prompt; ownerless / session-owned
// channels keep the original every-member fan-out). The sender is excluded —
// they see their own line through channel history, and a self-copy would
// echo back into their own mailbox as an inbound stranger. The hourly cap
// gates here (429). Fan-out delivery itself is DrainFanout — Publish never
// blocks on pacing.
func (s *Store) Publish(ref, sender, body string) (Message, error) {
	return s.PublishWithMentionNames(ref, sender, body, nil)
}

// PublishWithMentionNames is Publish with a caller-supplied display-name map
// (contact id → alias names) for resolving @-mentions in the body (tl1406).
// The desktop face passes the collab roster's title/purpose aliases — the
// composer inserts "@<显示名> " and the bubble renderer matches the same
// literal needle (directoryTitle = title || purpose || contact id) — plus
// bilingual self-tokens for human:local ("@我"/"@You", mirroring
// collabGroup.chat.you; self-routing is moot anyway since the sender is never
// fanned). The tool face deliberately stays on bare contact ids (nil names):
// channel_send's description contracts "@<contact_id>", and title aliases
// would need desktop-only roster state threaded into SessionCollabConfig.
// nil/empty keeps contact-id-only resolution; names never widen the recipient
// set beyond current roster members.
func (s *Store) PublishWithMentionNames(ref, sender, body string, names map[string][]string) (Message, error) {
	sender = strings.TrimSpace(sender)
	body = strings.TrimSpace(body)
	if sender == "" || body == "" {
		return Message{}, errors.New("collabchannel: sender and message are required")
	}
	id, err := s.resolve(ref)
	if err != nil {
		return Message{}, err
	}
	// Membership is read BEFORE the write transaction (a WAL reader beside an
	// open write tx is one more BUSY surface than this needs); a member who
	// joins mid-publish simply starts with the next message.
	members, err := s.membersOf(id)
	if err != nil {
		return Message{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Message{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var capPerHour int
	if err := tx.QueryRow(`SELECT hourly_limit FROM channels WHERE id = ?`, id).Scan(&capPerHour); err != nil {
		return Message{}, err
	}
	// Deputy + owner read in the SAME tx as the write (tl1406 routing inputs;
	// deputyOf/ownerOf would spawn a second reader beside the open tx).
	var deputy, ownerType string
	if err := tx.QueryRow(`SELECT COALESCE(deputy_id, ''), COALESCE(owner_type, '') FROM channels WHERE id = ?`, id).Scan(&deputy, &ownerType); err != nil {
		return Message{}, err
	}
	var recent int
	windowStart := s.now() - int64(time.Hour/time.Millisecond)
	if err := tx.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ? AND at > ?`, id, windowStart).Scan(&recent); err != nil {
		return Message{}, err
	}
	if recent >= capPerHour {
		return Message{}, fmt.Errorf("%w: %s has %d messages in the last hour (limit %d)",
			ErrHourlyCap, ref, recent, capPerHour)
	}

	msg := Message{ID: newID("chm_"), Channel: id, At: s.now(), Sender: sender, Body: body}
	if _, err := tx.Exec(`INSERT INTO messages (id, channel_id, at, sender, body) VALUES (?, ?, ?, ?, ?)`,
		msg.ID, id, msg.At, sender, body); err != nil {
		return Message{}, err
	}
	route, deputyless := routeRecipients(body, members, names, deputy, ownerType)
	msg.Deputyless = deputyless
	for _, m := range route {
		if m == sender {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO fanout (message_id, member, fanout_id, state) VALUES (?, ?, ?, 'queued')`,
			msg.ID, m, newID("chf_")); err != nil {
			return Message{}, err
		}
		msg.RoutedTo = append(msg.RoutedTo, m)
	}
	if err := tx.Commit(); err != nil {
		return Message{}, err
	}
	return msg, nil
}

// routeRecipients answers the tl1406 delivery routing (用户 20261105 四条
// 裁决, in precedence order):
//
//  1. explicit @-mentions win — only the @'d members receive (multi-@ → one
//     row each; the ruling's "多人 @ 语义" fixed here);
//  2. no mention + a live deputy → the deputy alone (Q1=A: the deputy is the
//     task dispatcher / default recipient; invite permission unchanged);
//  3. no mention + no deputy on a HUMAN-owned channel → nobody, deputyless
//     =true (Q3: zero delivery, the desktop prompts the human to appoint
//     one);
//  4. ownerless / session-owned channels keep the original fan-out-all
//     semantics (no deputy concept there; the pre-tl1406 contract and the
//     v2-migration behavior stay unchanged).
//
// A deputy routes only while still on the roster — one who left or was
// removed degrades to branch 3 rather than mailing a non-member.
func routeRecipients(body string, members []string, names map[string][]string, deputy, ownerType string) (route []string, deputyless bool) {
	if mentioned := mentionedMembers(body, members, names); len(mentioned) > 0 {
		return mentioned, false
	}
	if deputy != "" && memberIn(deputy, members) {
		return []string{deputy}, false
	}
	if ownerType == MemberTypeHuman {
		return nil, true
	}
	return members, false
}

func memberIn(contact string, members []string) bool {
	for _, m := range members {
		if m == contact {
			return true
		}
	}
	return false
}

// isNameByte reports whether b can be part of an ASCII identifier (emails,
// hex ids) — a '@' directly behind one is an address, not a mention.
func isNameByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// mentionedMembers resolves the @-mentions in body against the member roster
// (tl1406 — the parsing surface did not exist before). A member is mentioned
// when body contains "@"+contactID or "@"+one of their alias names: the same
// literal needle the composer inserts and renderBody matches, so UI, agents
// and store agree on one syntax. At any match position the LONGEST needle
// wins, so a mention of 新12 does not also route a hypothetical member named
// 新1. Unresolvable @text is plain words — it never routes; a body whose @
// tokens resolve to nobody falls through to the deputy / no-deputy branches.
func mentionedMembers(body string, members []string, names map[string][]string) []string {
	if !strings.Contains(body, "@") {
		return nil
	}
	// longest needle at each match start (needles share the leading @).
	type hit struct {
		member string
		end    int
	}
	best := map[int]hit{}
	for _, m := range members {
		needles := []string{"@" + m}
		for _, alias := range names[m] {
			if alias = strings.TrimSpace(alias); alias != "" {
				needles = append(needles, "@"+alias)
			}
		}
		for _, needle := range needles {
			for at := 0; ; {
				idx := strings.Index(body[at:], needle)
				if idx < 0 {
					break
				}
				at += idx
				// Mention boundary: the @ must not sit right after an ASCII
				// name character — a@sc_x.example is an email, not a mention.
				if at == 0 || !isNameByte(body[at-1]) {
					if prev, ok := best[at]; !ok || len(needle) > prev.end-at {
						best[at] = hit{m, at + len(needle)}
					}
				}
				at++
			}
		}
	}
	if len(best) == 0 {
		return nil
	}
	starts := make([]int, 0, len(best))
	for at := range best {
		starts = append(starts, at)
	}
	sort.Ints(starts)
	seen := map[string]bool{}
	var out []string
	maxEnd := -1
	for _, at := range starts {
		if at < maxEnd {
			continue // swallowed by a longer match at an earlier position
		}
		h := best[at]
		maxEnd = h.end
		if !seen[h.member] {
			seen[h.member] = true
			out = append(out, h.member)
		}
	}
	return out
}

// Cancel (取消消息) tombstones one channel message and stops its PENDING
// fan-out: queued rows flip to state='cancelled' so DrainFanout skips them,
// and an in-flight drain re-checks every row right before delivery, so a
// cancel wins even against a drain that is mid-pass. Copies already delivered
// into member mailboxes are NOT retracted — the task-309 inbox belongs to the
// recipient and no code path rewrites another session's inbox file; the
// tombstone is what every later channel history / md export shows. Only the
// original sender may cancel; cancelling twice is idempotent (the second call
// reports the first tombstone and stops nothing new).
func (s *Store) Cancel(ref, messageID, requester string) (CancelResult, error) {
	requester = strings.TrimSpace(requester)
	if requester == "" {
		return CancelResult{}, errors.New("collabchannel: requester identity is required")
	}
	id, err := s.resolve(ref)
	if err != nil {
		return CancelResult{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return CancelResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var sender string
	var tombstone sql.NullInt64
	err = tx.QueryRow(`SELECT sender, cancelled_at FROM messages WHERE id = ? AND channel_id = ?`,
		messageID, id).Scan(&sender, &tombstone)
	if errors.Is(err, sql.ErrNoRows) {
		return CancelResult{}, fmt.Errorf("%w: message %q", ErrNotFound, messageID)
	}
	if err != nil {
		return CancelResult{}, err
	}
	if sender != requester {
		return CancelResult{}, fmt.Errorf("%w: %q was sent by %s, not %s", ErrNotSender, messageID, sender, requester)
	}

	res := CancelResult{MessageID: messageID, Channel: id}
	if tombstone.Valid && tombstone.Int64 > 0 {
		res.CancelledAt = tombstone.Int64
		res.AlreadyCancelled = true
	} else {
		res.CancelledAt = s.now()
		if _, err := tx.Exec(`UPDATE messages SET cancelled_at = ? WHERE id = ?`, res.CancelledAt, messageID); err != nil {
			return CancelResult{}, err
		}
	}
	qr, err := tx.Exec(`UPDATE fanout SET state = 'cancelled' WHERE message_id = ? AND state = 'queued'`, messageID)
	if err != nil {
		return CancelResult{}, err
	}
	if n, err := qr.RowsAffected(); err == nil {
		res.CancelledQueued = int(n)
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM fanout WHERE message_id = ? AND state = 'delivered'`,
		messageID).Scan(&res.AlreadyDelivered); err != nil {
		return CancelResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return CancelResult{}, err
	}
	return res, nil
}

// Messages answers 获取消息: channel history since an optional ms bound,
// oldest first, hard-capped. Messages at/below a clear tombstone (tl1721) are
// hidden for every reader — soft-deleted rows stay in the table and reappear
// if the tombstone is restored.
func (s *Store) Messages(ref string, sinceMs int64, limit int) ([]Message, error) {
	id, err := s.resolve(ref)
	if err != nil {
		return nil, err
	}
	cleared, err := s.clearedAtOf(id)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.db.Query(`SELECT id, channel_id, at, sender, body, COALESCE(cancelled_at, 0) FROM messages
		WHERE channel_id = ? AND (? = 0 OR at >= ?) AND (? = 0 OR at > ?) ORDER BY at DESC LIMIT ?`,
		id, sinceMs, sinceMs, cleared, cleared, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Channel, &m.At, &m.Sender, &m.Body, &m.CancelledAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	// Newest first from SQL; flip so callers read chronologically.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// DrainFanout is the expand-to-single-sends pass (拍板4 展开单发): every
// queued fan-out row is delivered through the task-309 MailStore with
// delivery=followup, pacing between members (default 2-5s jitter, injectable).
// Presence in the member's inbox is checked BEFORE delivering so a crash
// between deliver and mark never duplicates on retry. A drain is serialized;
// concurrent kicks queue behind drainMu.
func (s *Store) DrainFanout(ctx context.Context) (FanoutStats, error) {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := s.db.Query(`SELECT f.message_id, f.member, f.fanout_id, m.sender, m.at, m.body, c.name,
			COALESCE(mem.type, '` + MemberTypeSession + `')
		FROM fanout f JOIN messages m ON m.id = f.message_id
		JOIN channels c ON c.id = m.channel_id
		LEFT JOIN members mem ON mem.channel_id = m.channel_id AND mem.contact = f.member
		WHERE f.state = 'queued' ORDER BY m.at, f.member`)
	if err != nil {
		return FanoutStats{}, err
	}
	type job struct {
		messageID, member, fanoutID, sender, body string
		// channel is the group-source stamp (349 挂账 note①): the channel's
		// name at delivery time, so the recipient's inbox can show where the
		// mail came from even if the channel is renamed or gone later.
		channel string
		at      int64
		// mtype is the member's type (803 ④): a human row is settled delivered
		// without any mailbox delivery — the UI is the human's inbox.
		mtype string
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.messageID, &j.member, &j.fanoutID, &j.sender, &j.at, &j.body, &j.channel, &j.mtype); err != nil {
			rows.Close()
			return FanoutStats{}, err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return FanoutStats{}, err
	}
	rows.Close()

	stats := FanoutStats{Queued: len(jobs)}
	pace := s.pace
	if pace == nil {
		pace = defaultPace
	}
	for i, j := range jobs {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if i > 0 {
			s.sleep(pace(i)) // 错峰: never land a burst as a burst
		}
		// Cancel guard (取消消息): the rows were claimed before the pacing
		// sleeps, so re-check right before delivering — a cancel that lands
		// mid-drain still wins.
		// tl1323: a guard read that ERRORS (SQLite busy timeout, connection
		// failure, fan-out row deleted mid-drain) used to fall through to
		// delivery — exactly the one state where revocation cannot be proven,
		// so the member could still receive cancelled content and
		// stats.Cancelled stayed silent about it. Fail closed instead: skip the
		// member, count GuardUnknown for after-the-fact attribution, and leave
		// the row queued so a later drain re-runs this guard (a transient DB
		// error only delays the mail; a deleted row has nothing left to retry).
		var state string
		var tombstone sql.NullInt64
		guardErr := s.db.QueryRow(`SELECT f.state, m.cancelled_at
			FROM fanout f JOIN messages m ON m.id = f.message_id
			WHERE f.message_id = ? AND f.member = ?`, j.messageID, j.member).Scan(&state, &tombstone)
		if guardErr != nil {
			stats.GuardUnknown++
			continue
		}
		if state != "queued" || (tombstone.Valid && tombstone.Int64 > 0) {
			stats.Cancelled++
			continue
		}
		// 803 ④: a human member is NEVER mailed (the mailbox would bury the
		// human under agent wake-up mails) — the row settles delivered and the
		// UI-visible read flow (MarkHumanVisible) takes it from there. The
		// member==HumanLocal guard also covers a stale row left behind by a
		// human who left the channel before this drain.
		if j.mtype == MemberTypeHuman || j.member == HumanLocal {
			_ = s.settle(j.messageID, j.member, "delivered", "", s.now())
			stats.HumanSkipped++
			continue
		}
		// Crash-retry dedupe: if the fan-out mail is already in this member's
		// inbox, just settle the row.
		if _, found := s.mail.ParentThread(j.member, j.fanoutID); found {
			_ = s.settle(j.messageID, j.member, "delivered", "", s.now())
			stats.Skipped++
			continue
		}
		_, err := s.mail.Deliver(ctx, sessioncollab.MailMessage{
			ID: j.fanoutID,
			// From is the original sender so the member can reply on-channel
			// through the same address they always reply to.
			From:     j.sender,
			To:       j.member,
			Body:     j.body,
			Delivery: string(sessioncollab.DeliveryFollowup), // 429: idle members are never steer-woken
			At:       j.at,
			// 349 挂账 note①: the group-source stamp — the task-320 inbox
			// surfaces it as the entry's channel identifier (a delivered
			// channel copy must not look identical to a direct send).
			Channel: j.channel,
		})
		if err != nil {
			_ = s.settle(j.messageID, j.member, "failed", err.Error(), 0)
			stats.Failed++
			continue
		}
		_ = s.settle(j.messageID, j.member, "delivered", "", s.now())
		stats.Delivered++
	}
	return stats, nil
}

func (s *Store) settle(messageID, member, state, errMsg string, at int64) error {
	_, err := s.db.Exec(`UPDATE fanout SET state = ?, error = ?, delivered_at = ?
		WHERE message_id = ? AND member = ?`, state, errMsg, at, messageID, member)
	return err
}

// FanoutStates returns the per-recipient rows of one channel (observability
// + tests: delivered/read are per member and never merged).
func (s *Store) FanoutStates(ref string) ([]FanoutRow, error) {
	id, err := s.resolve(ref)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT f.message_id, f.member, f.fanout_id, f.state, f.error, f.delivered_at, f.read_at
		FROM fanout f JOIN messages m ON m.id = f.message_id
		WHERE m.channel_id = ? ORDER BY m.at, f.member`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FanoutRow
	for rows.Next() {
		var r FanoutRow
		var deliveredAt, readAt sql.NullInt64
		if err := rows.Scan(&r.MessageID, &r.Member, &r.FanoutID, &r.State, &r.Error, &deliveredAt, &readAt); err != nil {
			return nil, err
		}
		r.DeliveredAt, r.ReadAt = deliveredAt.Int64, readAt.Int64
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkRead records the per-recipient read state (task 349: 已读具体到每个
// 支件方 — rows are keyed by (message, member), so one member's read can
// never overwrite another's). Returns how many rows moved.
func (s *Store) MarkRead(ref, member string, messageIDs []string) (int, error) {
	member = strings.TrimSpace(member)
	if member == "" || len(messageIDs) == 0 {
		return 0, nil
	}
	id, err := s.resolve(ref)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, mid := range messageIDs {
		res, err := s.db.Exec(`UPDATE fanout SET read_at = ?
			WHERE member = ? AND read_at IS NULL AND state = 'delivered'
			AND message_id = ? AND message_id IN (SELECT id FROM messages WHERE channel_id = ?)`,
			s.now(), member, mid, id)
		if err != nil {
			return total, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	return total, nil
}

// MarkReadByDelivery advances read_at keyed by delivery id (fanout_id, the
// chf_ mailbox id) instead of (channel, message id). tl1563: a session member
// consumes channel fan-out through the inbox pipeline — the mail's chf_ id is
// the only handle that survives the MailStore→sessioninbox round-trip (the
// CollabMsgID bookkeeping, task 309) — so the consume side can never name the
// channel or the chm_ message id. Rows are still keyed (message, member): one
// member's read never touches another's, and the state='delivered' guard keeps
// cancelled rows (撤回消息) honest — a message that was revoked before the
// member saw it never turns "read". Unknown ids match nothing and return 0.
// Returns how many rows moved.
func (s *Store) MarkReadByDelivery(member string, deliveryIDs []string) (int, error) {
	member = strings.TrimSpace(member)
	if member == "" || len(deliveryIDs) == 0 {
		return 0, nil
	}
	total := 0
	for _, fid := range deliveryIDs {
		fid = strings.TrimSpace(fid)
		if fid == "" {
			continue
		}
		res, err := s.db.Exec(`UPDATE fanout SET read_at = ?
			WHERE member = ? AND read_at IS NULL AND state = 'delivered' AND fanout_id = ?`,
			s.now(), member, fid)
		if err != nil {
			return total, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	return total, nil
}

// MarkHumanVisible is the human half of 803 ⑥: a message the human can SEE in
// the UI is, by definition, delivered to (and read by) the human — no mailbox
// round-trip exists to drive the row. It settles any queued human rows to
// delivered (the UI-visibility event replaces the skipped mail delivery) and
// then marks them read, both keyed to the fixed identity human:local and both
// no-ops for messages without human fan-out rows. Returns total rows touched.
func (s *Store) MarkHumanVisible(ref string, messageIDs []string) (int, error) {
	member := HumanLocal
	if len(messageIDs) == 0 {
		return 0, nil
	}
	id, err := s.resolve(ref)
	if err != nil {
		return 0, err
	}
	now := s.now()
	total := 0
	for _, mid := range messageIDs {
		res, err := s.db.Exec(`UPDATE fanout SET state = 'delivered', delivered_at = COALESCE(delivered_at, ?)
			WHERE member = ? AND state = 'queued'
			AND message_id = ? AND message_id IN (SELECT id FROM messages WHERE channel_id = ?)`,
			now, member, mid, id)
		if err != nil {
			return total, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	marked, err := s.MarkRead(id, member, messageIDs)
	if err != nil {
		return total, err
	}
	return total + marked, nil
}

// ExportMarkdown renders the channel history for humans (task 349: md 导出
// 供人类查看/事后汇总) — time, sender, body per line. Returns the path.
func (s *Store) ExportMarkdown(ref, path string) (string, error) {
	c, err := s.Channel(ref)
	if err != nil {
		return "", err
	}
	msgs, err := s.Messages(c.ID, 0, 500)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", c.Name)
	if c.Topic != "" {
		fmt.Fprintf(&b, "Topic: %s\n\n", c.Topic)
	}
	// 803 ②: members render with their type and the owner mark (类型与群主
	// 标识对导出可见); pre-803 channels (no owner) keep the plain list.
	if c.OwnerID != "" {
		fmt.Fprintf(&b, "- owner: %s (%s)\n", c.OwnerID, c.OwnerType)
	}
	memberParts := make([]string, 0, len(c.MemberDetails))
	for _, m := range c.MemberDetails {
		if c.OwnerID == m.Contact {
			// Owner already announced above; keep the type though.
			memberParts = append(memberParts, fmt.Sprintf("%s (%s, owner)", m.Contact, m.Type))
			continue
		}
		memberParts = append(memberParts, fmt.Sprintf("%s (%s)", m.Contact, m.Type))
	}
	fmt.Fprintf(&b, "- members: %s\n", strings.Join(memberParts, ", "))
	fmt.Fprintf(&b, "- messages: %d (exported %s)\n\n", len(msgs),
		time.UnixMilli(s.now()).Format("2006-01-02 15:04:05"))
	for _, m := range msgs {
		if m.CancelledAt > 0 {
			// 取消墓碑：保留时间与发送方便于对账，正文不再渲染。
			fmt.Fprintf(&b, "- %s — %s（已取消）\n",
				time.UnixMilli(m.At).Format("2006-01-02 15:04:05"),
				m.Sender)
			continue
		}
		fmt.Fprintf(&b, "- %s — %s:\n  %s\n",
			time.UnixMilli(m.At).Format("2006-01-02 15:04:05"),
			m.Sender,
			strings.ReplaceAll(strings.TrimSpace(m.Body), "\n", "\n  "))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
