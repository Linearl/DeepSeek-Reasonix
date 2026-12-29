package agent

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/internal/provider"
)

// tl2555 测量准备：恢复快照缓存与历史重放缓存的只读占用读数，不改任何缓存行为。
// 口径、读数样例与后续用法见 docs/reasonix/report/任务实施报告/ 下的 tl2555 实施报告。
// 估算字节是下界（approxTranscriptBytes），不当作精确堆占用。

// 快照缓存的复用计数（只读观测，不参与命中判定）：Hits 是缓存直接给出的次数，Loads 是真正读盘解析的次数。
var (
	contentSnapshotCacheHits  atomic.Uint64
	contentSnapshotCacheLoads atomic.Uint64
)

// contentOverlapCacheLimit 是 contentOverlapCache 的条数上限（成对比较结果很小，只防病态目录）。
const contentOverlapCacheLimit = 32

// contentSnapshotCacheGet 取快照缓存的条目并记一次命中；调用方已持 contentSnapshotCache 的锁。
func contentSnapshotCacheGet(key string) (SessionContentSnapshot, bool) {
	snap, ok := contentSnapshotCache.entries[key]
	if ok {
		contentSnapshotCacheHits.Add(1)
	}
	return snap, ok
}

// contentSnapshotLoadObserved 记一次真正的读盘解析，并保留 tl1315 的测试钩子。
func contentSnapshotLoadObserved(path string) {
	contentSnapshotCacheLoads.Add(1)
	if contentSnapshotLoadHook != nil {
		contentSnapshotLoadHook(path)
	}
}

// CacheOccupancy 是某一时刻两处缓存的占用快照。
type CacheOccupancy struct {
	Snapshot SnapshotCacheOccupancy `json:"snapshot"`
	Replay   ReplayCacheOccupancy   `json:"replay"`
	// Shared 列出两处缓存都持有正文的会话。两边是各自独立的拷贝，联合核算时该路径只应计一次。
	Shared SharedTranscriptOccupancy `json:"shared"`
	// UniqueEstimatedBytes = 快照 + 重放 − 重复部分。
	UniqueEstimatedBytes int64 `json:"unique_estimated_bytes"`
}

// SnapshotPathOccupancy 是快照缓存里同一会话路径的汇总。
type SnapshotPathOccupancy struct {
	// Versions 是该会话在缓存里的版本数；大于 1 表示改写前的旧版本仍驻留。
	Versions           int   `json:"versions"`
	EstimatedBytes     int64 `json:"estimated_bytes"`
	LargestVersionByte int64 `json:"largest_version_bytes"`
	// Fallback 为 true 表示至少有一条走的是「大小:修改时间」回退键（来源没有内容身份）。
	Fallback bool `json:"fallback"`
}

type SnapshotCacheOccupancy struct {
	Entries int `json:"entries"`
	Limit   int `json:"limit"`
	// Paths 是不同会话路径数；StaleVersions = Entries − Paths。
	Paths               int    `json:"paths"`
	StaleVersions       int    `json:"stale_versions"`
	MaxVersions         int    `json:"max_versions"`
	MaxVersionsPath     string `json:"max_versions_path,omitempty"`
	FallbackKeys        int    `json:"fallback_keys"`
	UnknownKeys         int    `json:"unknown_keys"`
	EstimatedBytes      int64  `json:"estimated_bytes"`
	LargestBytes        int64  `json:"largest_bytes"`
	LargestPath         string `json:"largest_path,omitempty"`
	Refusals            int    `json:"refusals"`
	Hits                uint64 `json:"hits"`
	Loads               uint64 `json:"loads"`
	ContentOverlapPairs int    `json:"content_overlap_pairs"`
	ContentOverlapLimit int    `json:"content_overlap_limit"`
	// PerPath、MaxVersionsPath、LargestPath 里的路径都是归一后的会话保存路径（canonicalSessionSavePath）。
	PerPath map[string]SnapshotPathOccupancy `json:"per_path"`
}

type ReplayEntryOccupancy struct {
	// Path 是重放缓存的键：归一后的事件日志路径（<会话>.events.jsonl）。
	Path string `json:"path"`
	// SessionPath 是对应的归一后会话路径；快照缓存里没有同一会话时为空。
	SessionPath      string `json:"session_path,omitempty"`
	Messages         int    `json:"messages"`
	Records          int    `json:"records"`
	AccountedBytes   int64  `json:"accounted_bytes"`
	EstimatedBytes   int64  `json:"estimated_bytes"`
	TimesBytes       int64  `json:"times_bytes"`
	HasherStateBytes int64  `json:"hasher_state_bytes"`
}

type ReplayCacheOccupancy struct {
	Entries           int                    `json:"entries"`
	Capacity          int                    `json:"capacity"`
	AccountedBytes    int64                  `json:"accounted_bytes"`
	MaxAccountedBytes int64                  `json:"max_accounted_bytes"`
	EstimatedBytes    int64                  `json:"estimated_bytes"`
	TimesBytes        int64                  `json:"times_bytes"`
	HasherStateBytes  int64                  `json:"hasher_state_bytes"`
	PerEntry          []ReplayEntryOccupancy `json:"per_entry"`
}

type SharedTranscriptOccupancy struct {
	Paths int `json:"paths"`
	// EstimatedBytes 是各会话两边估算值中较小者的和，即可省上限。
	EstimatedBytes int64            `json:"estimated_bytes"`
	PerPath        map[string]int64 `json:"per_path"`
}

// ReadCacheOccupancy 取一份占用快照。两处缓存各自在锁内只做拷贝，字节估算在锁外。
func ReadCacheOccupancy() CacheOccupancy {
	var occ CacheOccupancy
	occ.Snapshot = readSnapshotCacheOccupancy()
	occ.Replay = readReplayCacheOccupancy()
	occ.Shared = sharedTranscriptOccupancy(occ.Snapshot.PerPath, &occ.Replay)
	occ.UniqueEstimatedBytes = occ.Snapshot.EstimatedBytes + occ.Replay.EstimatedBytes - occ.Shared.EstimatedBytes
	return occ
}

func readSnapshotCacheOccupancy() SnapshotCacheOccupancy {
	type held struct {
		path     string
		fallback bool
		unknown  bool
		snap     SessionContentSnapshot
	}
	contentSnapshotCache.Lock()
	items := make([]held, 0, len(contentSnapshotCache.entries))
	for key, snap := range contentSnapshotCache.entries {
		path, kind := splitSnapshotCacheKey(key)
		// 与重放缓存键、外部调用方走同一路径归一，两边才能对得上。
		items = append(items, held{path: sessionGraphCacheKey(path), fallback: kind == snapshotKeyFallback, unknown: kind == snapshotKeyUnknown, snap: snap})
	}
	contentSnapshotCache.Unlock()

	contentOverlapCache.Lock()
	overlapPairs := len(contentOverlapCache.entries)
	contentOverlapCache.Unlock()
	contentSnapshotRefusals.Lock()
	refusals := len(contentSnapshotRefusals.entries)
	contentSnapshotRefusals.Unlock()

	out := SnapshotCacheOccupancy{
		Entries: len(items), Limit: contentSnapshotCacheLimit,
		PerPath:             map[string]SnapshotPathOccupancy{},
		Refusals:            refusals,
		Hits:                contentSnapshotCacheHits.Load(),
		Loads:               contentSnapshotCacheLoads.Load(),
		ContentOverlapPairs: overlapPairs,
		ContentOverlapLimit: contentOverlapCacheLimit,
	}
	for _, it := range items {
		if it.fallback {
			out.FallbackKeys++
		}
		if it.unknown {
			out.UnknownKeys++
		}
		bytes := approxTranscriptBytes(it.snap.messages)
		out.EstimatedBytes += bytes
		if bytes > out.LargestBytes {
			out.LargestBytes, out.LargestPath = bytes, it.path
		}
		p := out.PerPath[it.path]
		p.Versions++
		p.EstimatedBytes += bytes
		if bytes > p.LargestVersionByte {
			p.LargestVersionByte = bytes
		}
		p.Fallback = p.Fallback || it.fallback
		out.PerPath[it.path] = p
		if p.Versions > out.MaxVersions {
			out.MaxVersions, out.MaxVersionsPath = p.Versions, it.path
		}
	}
	out.Paths = len(out.PerPath)
	out.StaleVersions = out.Entries - out.Paths
	return out
}

func readReplayCacheOccupancy() ReplayCacheOccupancy {
	sessionReplayCacheMu.Lock()
	keys := make([]string, 0, len(sessionReplayCache))
	entries := make([]*sessionReplayCacheEntry, 0, len(sessionReplayCache))
	for key, entry := range sessionReplayCache {
		if entry == nil {
			continue
		}
		keys = append(keys, key)
		entries = append(entries, entry)
	}
	accounted := sessionReplayCacheBytes
	sessionReplayCacheMu.Unlock()

	out := ReplayCacheOccupancy{
		Entries: len(entries), Capacity: sessionReplayCacheCapacityDefault, AccountedBytes: accounted,
		PerEntry: make([]ReplayEntryOccupancy, 0, len(entries)),
	}
	timeBytes := int64(reflect.TypeOf(time.Time{}).Size())
	for i, entry := range entries {
		item := ReplayEntryOccupancy{
			Path:             keys[i],
			Messages:         len(entry.msgs),
			Records:          entry.records,
			AccountedBytes:   entry.lastGoodEnd,
			EstimatedBytes:   approxTranscriptBytes(entry.msgs),
			TimesBytes:       int64(cap(entry.times)) * timeBytes,
			HasherStateBytes: int64(cap(entry.hasherState)),
		}
		out.EstimatedBytes += item.EstimatedBytes
		out.TimesBytes += item.TimesBytes
		out.HasherStateBytes += item.HasherStateBytes
		if item.AccountedBytes > out.MaxAccountedBytes {
			out.MaxAccountedBytes = item.AccountedBytes
		}
		out.PerEntry = append(out.PerEntry, item)
	}
	sort.Slice(out.PerEntry, func(i, j int) bool { return out.PerEntry[i].Path < out.PerEntry[j].Path })
	return out
}

// sharedTranscriptOccupancy 找出两处缓存都持有正文的会话，并把会话路径回填到重放条目。
// 快照缓存按会话路径记键，重放缓存按事件日志路径记键；这里把快照会话映射到事件日志路径再匹配。
// PerPath 的键是归一后的会话路径。
func sharedTranscriptOccupancy(snapshots map[string]SnapshotPathOccupancy, replay *ReplayCacheOccupancy) SharedTranscriptOccupancy {
	out := SharedTranscriptOccupancy{PerPath: map[string]int64{}}
	byLogKey := make(map[string]string, len(snapshots))
	for sessionPath := range snapshots {
		if logKey := sessionGraphCacheKey(SessionEventLogPath(sessionPath)); logKey != "" {
			byLogKey[logKey] = sessionPath
		}
	}
	for i := range replay.PerEntry {
		item := &replay.PerEntry[i]
		sessionPath, ok := byLogKey[item.Path]
		if !ok {
			continue
		}
		item.SessionPath = sessionPath
		snap := snapshots[sessionPath]
		if snap.EstimatedBytes <= 0 || item.EstimatedBytes <= 0 {
			continue
		}
		smaller := item.EstimatedBytes
		if snap.EstimatedBytes < smaller {
			smaller = snap.EstimatedBytes
		}
		out.PerPath[sessionPath] += smaller
	}
	out.Paths = len(out.PerPath)
	for _, bytes := range out.PerPath {
		out.EstimatedBytes += bytes
	}
	return out
}

type snapshotKeyKind int

const (
	snapshotKeyIdentity snapshotKeyKind = iota
	snapshotKeyFallback
	snapshotKeyUnknown
)

// splitSnapshotCacheKey 还原 contentSnapshotCacheKey 的三种形态：「路径|内容摘要」
// 「路径|大小|修改时间」「路径|?」。会话路径里不会有「|」，所以路径到第一个「|」为止。
func splitSnapshotCacheKey(key string) (path string, kind snapshotKeyKind) {
	at := strings.Index(key, "|")
	if at < 0 {
		return key, snapshotKeyUnknown
	}
	path, suffix := key[:at], key[at+1:]
	switch {
	case suffix == "?":
		return path, snapshotKeyUnknown
	case strings.Contains(suffix, "|"):
		return path, snapshotKeyFallback
	default:
		return path, snapshotKeyIdentity
	}
}

var (
	messageStructBytes  = int64(reflect.TypeOf(provider.Message{}).Size())
	toolCallStructBytes = int64(reflect.TypeOf(provider.ToolCall{}).Size())
	thinkingBlockBytes  = int64(reflect.TypeOf(provider.ThinkingBlock{}).Size())
	stringHeaderBytes   = int64(reflect.TypeOf("").Size())
)

// approxTranscriptBytes 估算一份正文切片在堆里的大致占用，是下界：计入消息结构体、
// 顶层字符串、媒体引用、思考块、工具调用与原始 JSON 片段，不计指针类型的恢复记录。
// 用来比较相对大小、判断对照档能否容纳，不当作精确堆占用。
func approxTranscriptBytes(msgs []provider.Message) int64 {
	total := int64(cap(msgs)) * messageStructBytes
	for i := range msgs {
		total += approxMessageBytes(&msgs[i])
	}
	return total
}

func approxMessageBytes(m *provider.Message) int64 {
	total := int64(0)
	for _, s := range []string{
		m.ID, string(m.Origin), m.Content, m.RawContent, m.ProviderContent,
		m.ReasoningContent, m.ReasoningID, m.ReasoningStatus, m.ReasoningSignature,
		m.ToolCallID, m.Name, m.Original,
	} {
		total += int64(len(s))
	}
	for _, list := range [][]string{m.Images, m.Audio, m.Video} {
		total += int64(cap(list)) * stringHeaderBytes
		for _, s := range list {
			total += int64(len(s))
		}
	}
	total += int64(cap(m.ThinkingBlocks)) * thinkingBlockBytes
	for _, block := range m.ThinkingBlocks {
		total += int64(len(block.Type) + len(block.Thinking) + len(block.Signature) + len(block.Data))
	}
	total += int64(cap(m.ToolCalls)) * toolCallStructBytes
	for _, call := range m.ToolCalls {
		total += int64(len(call.ID) + len(call.Name) + len(call.Arguments) + len(call.ThoughtSignature) + len(call.Diff) + len(call.ResolvedName) + len(call.CapabilityID))
		for _, intent := range call.WriteIntents {
			total += int64(cap(intent))
		}
	}
	for i := range m.ResponsesItems {
		total += int64(cap(m.ResponsesItems[i]))
	}
	for _, raw := range []json.RawMessage{m.ProtocolRecovery, m.ReadResult, m.ToolDiagnostic} {
		total += int64(cap(raw))
	}
	return total
}
