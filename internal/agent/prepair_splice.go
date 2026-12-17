package agent

// tl1787 续作（tl1674 阶段二定案，用户 20261124 拍板）：pre-repair 分叉的
// **元信息拼接**——档案袋（sidecar）记录层。
//
// 概念：pre-repair 备份本质是分叉——备份快照=被换掉的旧链，改写后的主线=
// 新链续段，拼接即长链。合并是**纯元信息操作**：
//   - 拼接点登记 / 段边界：记在 <stem>.splices.json（store.SessionSpliceLedger）
//   - 校验值重算：档案袋自身的三条校验值（段哈希/拼接点前后边界指纹/备份
//     内容摘要）在登记时本地重算（零额度）——主线自己的 ContentDigest/
//     Turns/Revision 与 lineage 字段**原值保留**（投影内容一个字节不动，
//     那些键未失效）
//   - 投影零改动：本层绝不写转录、绝不写事件日志、绝不调模型
//
// 拼接判据（内容连续性，纯本地读数）——对裁掉前导 system 消息后的两侧：
//   1. 备份已含于主线（covered）：无事可登记；
//   2. **分叉长链**（主线形态）：两侧共享一条精确公共前缀（≥1 条消息）且
//      两侧各自有独有续段——丢失段=备份[k:]，拼接点=主线第 k 条（长链=
//      主线[:k] + 备份[k:] + 主线[k:]）。这是修复截断/折叠后「备份=旧链、
//      主线=新链续段」的真实形态；
//   3. **折叠续接**（改写锚点形态）：无前缀关系但桌面层提供了修复记录锚点
//      （repairlog 的 BackupDir 命中 + 时间线备份先于改写）——整条旧链接在
//      新链之前（拼接点=0）。锚点校验在调用方（desktop sweep），
//      本层只接受锚点参数并记入档案袋。
//
// 失败回退：档案袋写原子（tmp+rename），失败即无登记，主线零触碰（投影
// 无损的平凡推论）。重复登记拒绝（幂等：同一 backupDir 只记一次）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// PreRepairSpliceKind 是拼接形态令牌（档案袋记录与面板展示共用）。
type PreRepairSpliceKind string

const (
	// PreRepairSpliceDiverged 分叉长链：两侧共享精确公共前缀且各有独有续段
	// （修复截断/折叠后备份=旧链、主线=新链续段的真实形态）。
	PreRepairSpliceDiverged PreRepairSpliceKind = "diverged-long-chain"
	// PreRepairSpliceFoldContinuation 折叠续接：无前缀关系，凭修复记录锚点
	// +时间线登记整链拼接（拼接点=0）。
	PreRepairSpliceFoldContinuation PreRepairSpliceKind = "fold-continuation"
)

// 拼接登记的来源标记（tl1674 阶段二手动入口）：自动自愈（events_idle_sweep
// tick）与手动合并入口（版本管理面板）共用同一判据与档案袋，来源是唯一区
// 分两者的可观测键。登记必须携带来源（空值拒绝）——不留「来历不明」的登记。
const (
	// PreRepairSpliceSourceAuto 自动自愈来源（后台 idle 拼接 pass）。
	PreRepairSpliceSourceAuto = "auto"
	// PreRepairSpliceSourceManual 手动来源（面板「拼接登记」入口，用户逐条
	// 确认链预览后触发）。
	PreRepairSpliceSourceManual = "manual"
)

// PreRepairSplicePlan 是拼接判据的输出：可拼接时给出形态与段边界；不可拼
// 接时 Kind 为空、Reason 给人话原因（面板/自愈日志共用）。
type PreRepairSplicePlan struct {
	Kind PreRepairSpliceKind `json:"kind,omitempty"`
	// SharedPrefix 是两侧（裁掉前导 system 后）的精确公共前缀消息数 k。
	SharedPrefix int `json:"sharedPrefix,omitempty"`
	// SegmentStart/SegmentEnd 是备份侧丢失段的边界 [start,end)（trim 口径；
	// diverged 形态 start=SharedPrefix，fold-continuation 形态 start=0）。
	SegmentStart int `json:"segmentStart,omitempty"`
	SegmentEnd   int `json:"segmentEnd"`
	// SplicePoint 是主线侧的拼接位置（trim 口径；长链=owner[:point]+段
	// +owner[point:]）。diverged=SharedPrefix，fold-continuation=0。
	SplicePoint int `json:"splicePoint,omitempty"`
	// SegmentMessages 是丢失段的条数（=SegmentEnd-SegmentStart）。
	SegmentMessages int `json:"segmentMessages"`
	// OwnerMessages/BackupMessages 是两侧（trim 后）的总条数（tl1674b 链预览
	// 的对屏读数：面板按它展示「主线 N 条 / 备份 M 条」的分段结构）。
	OwnerMessages  int `json:"ownerMessages,omitempty"`
	BackupMessages int `json:"backupMessages,omitempty"`
	// Degraded 报告本判据的降级读侧（tl1674c 折叠态降级）：空=两侧严格快照
	// （历史形态不变）；非空=有侧跑在 load 时修复后的视图上（"owner"/"backup"
	// /"owner backup"）。放行不是无声的：判定依据随判据结果一路带进档案袋与
	// 面板读数（audit 有据）。
	Degraded string `json:"degraded,omitempty"`
	// Reason 是不可拼接时的人话原因（可拼接时为空）。
	Reason string `json:"reason,omitempty"`
}

// PreRepairSplicePlanSplicable 报告该判据结果是否可登记拼接（包级函数形态
// ——本支实测该方法形态在本机工具链上不稳定，函数形态与包内其余函数同一
// 已验证形态）。
func PreRepairSplicePlanSplicable(p PreRepairSplicePlan) bool { return p.Kind != "" }

// PreRepairSpliceEntry 是档案袋里的一条拼接登记（全部是元信息：索引、边界
// 与校验值，不含任何消息正文）。
type PreRepairSpliceEntry struct {
	SchemaVersion int    `json:"schemaVersion"`
	BackupDir     string `json:"backupDir"`
	// BackupTranscript 是备份内主线转录的完整路径（查询面按它重放长链）。
	BackupTranscript string `json:"backupTranscript"`
	// Stamp 是备份目录名携带的 UTC 紧凑时间戳（改写点时间戳读数之一）。
	Stamp string `json:"stamp"`
	Kind  string `json:"kind"`
	// Source 是登记来源（tl1674 阶段二）：auto=后台自愈 / manual=手动合并
	// 入口。面板与日志按它区分两种触发路径（空值只可能出现在本字段引入前
	// 的历史档案袋里，新登记一律强制携带）。
	Source string `json:"source,omitempty"`
	// RegisteredAt 是登记时刻（RFC3339）。
	RegisteredAt string `json:"registeredAt"`
	// RepairAt 是修复记录锚点（unix 秒；0=无 repairlog 命中）。
	RepairAt int64 `json:"repairAt,omitempty"`
	// SharedPrefix/SplicePoint/SegmentStart/SegmentEnd 与判据同口径（trim 后
	// 的消息索引）。
	SharedPrefix int `json:"sharedPrefix"`
	SplicePoint  int `json:"splicePoint"`
	SegmentStart int `json:"segmentStart"`
	SegmentEnd   int `json:"segmentEnd"`
	// 校验值（登记时本地重算的三条 + 两条摘要）：
	// SegmentHash 是丢失段的消息摘要；BoundaryPrevHash/BoundaryNextHash 是
	// 主线拼接点前后两条消息的指纹（前后接缝可校验）；OwnerMessages/
	// BackupDigest 是登记时两侧的规模读数（漂移检测）。
	SegmentHash      string `json:"segmentHash"`
	BoundaryPrevHash string `json:"boundaryPrevHash,omitempty"`
	BoundaryNextHash string `json:"boundaryNextHash,omitempty"`
	OwnerMessages    int    `json:"ownerMessages"`
	BackupDigest     string `json:"backupDigest"`
	// Degraded 与判据同口径（tl1674c）：判据若有降级读侧，登记如实带同值
	// （历史档案袋无此字段=当时的登记全是严格读，语义自洽）。
	Degraded string `json:"degraded,omitempty"`
}

// preRepairSpliceLedgerDoc 是档案袋文件的文档形态。
type preRepairSpliceLedgerDoc struct {
	SchemaVersion int                    `json:"schemaVersion"`
	Session       string                 `json:"session"`
	Splices       []PreRepairSpliceEntry `json:"splices"`
}

// ReadPreRepairSpliceLedger 读主线的拼接档案袋。缺失=空表非错误（健康会话
// 从未长过这份文件）。
func ReadPreRepairSpliceLedger(sessionPath string) ([]PreRepairSpliceEntry, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	path := store.SessionSpliceLedger(sessionPath)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var doc preRepairSpliceLedgerDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode splice ledger %s: %w", path, err)
	}
	return doc.Splices, nil
}

// HasPreRepairSplice 报告某备份目录是否已登记过（幂等闸；缺档案=false）。
func HasPreRepairSplice(sessionPath, backupDir string) bool {
	entries, err := ReadPreRepairSpliceLedger(sessionPath)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.BackupDir == backupDir {
			return true
		}
	}
	return false
}

// ---- tl1674c 折叠态降级读侧 ----
//
// 排查结论（20261125 用户现场 调研员3 实测钉）：diet 折叠改写正本时旧链进
// pre-repair 备份，改写瞬间的在飞轮次会以「assistant 带 tool_calls 而结果
// 未落」的形态留在备份尾部——LoadSession 读备份时补占位结果（确定性 load
// 时修复），normalizedDirty=true，LoadSessionContentSnapshot 按 tl1315 纪律
// fail-closed，拼接判据整体拒（「content snapshot unavailable」）。正本本身
// 往往可读——拒的是被换掉的旧链。
//
// 降级判据（tl1802 闸哲学同源：判定用既有键收拢，不要求完美快照）：备份是
// 「只被当数据读」的死数据，它的 normalizedDirty 不是「脏到不可信」——修复
// 形态是确定性的（补占位结果/补 tool 名/闭合参数），修复后视图正是下一次
// Save 会持久化、查询面重放会用的同一形态。判据与校验值跑在修复后视图上，
// Plan/Entry 带 Degraded 标记（放行不是无声的）。
//
// fail-closed 保留为最后防线（tl1795 教训）：读不了（load error）、事件日
// 志损坏（消息链不可信）、摘要算不出——仍然拒绝，且人话点名哪一侧缺什么。
// 严格快照语义（LoadSessionContentSnapshot）一字不动：GC/catalog 的清理授权
// 判定继续 fail-closed，本面只在自己的读侧收窄「可判」的边界。

type prepairSpliceRead int

const (
	// spliceReadStrict 严格快照读（历史未修复，与 LoadSessionContentSnapshot
	// 同一形态）。
	spliceReadStrict prepairSpliceRead = iota
	// spliceReadDegraded 降级读：load 时修复后的确定性视图。
	spliceReadDegraded
	// spliceReadRefused 不可判：fail-closed（附人话缺什么）。
	spliceReadRefused
)

// prepairSpliceDegradedMemo 记住降级读的成品（键=转录+事件日志的 size:mtime，
// 任何写入都会移动键值重新读）。自动 pass 每 tick 重跑未登记备份：没有这层
// memo，一个不可登记的脏备份会在每个 tick 重复全量解析（严格读有 refusal
// 缓存兜成本，降级读必须自带同款）。快照值不可变（消息字段不导出），拼接
// 层私有、与严格缓存不同键空间，互不污染。
var prepairSpliceDegradedMemo = struct {
	sync.Mutex
	order   []string
	entries map[string]SessionContentSnapshot
}{entries: map[string]SessionContentSnapshot{}}

const prepairSpliceDegradedMemoLimit = 8

func prepairSpliceFileStamp(path string) string {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return "-"
	}
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

func prepairSpliceMemoKey(path string) string {
	return path + "|" + prepairSpliceFileStamp(path) + "|" + prepairSpliceFileStamp(SessionEventLogPath(path))
}

func prepairSpliceMemoGet(key string) (SessionContentSnapshot, bool) {
	prepairSpliceDegradedMemo.Lock()
	defer prepairSpliceDegradedMemo.Unlock()
	snap, ok := prepairSpliceDegradedMemo.entries[key]
	return snap, ok
}

func prepairSpliceMemoPut(key string, snap SessionContentSnapshot) {
	prepairSpliceDegradedMemo.Lock()
	defer prepairSpliceDegradedMemo.Unlock()
	if _, ok := prepairSpliceDegradedMemo.entries[key]; !ok {
		prepairSpliceDegradedMemo.order = append(prepairSpliceDegradedMemo.order, key)
		for len(prepairSpliceDegradedMemo.order) > prepairSpliceDegradedMemoLimit {
			oldest := prepairSpliceDegradedMemo.order[0]
			prepairSpliceDegradedMemo.order = prepairSpliceDegradedMemo.order[1:]
			delete(prepairSpliceDegradedMemo.entries, oldest)
		}
	}
	prepairSpliceDegradedMemo.entries[key] = snap
}

// spliceSnapshotFrom builds a splice-side snapshot from an already-loaded
// session view (the repaired view for a dirty load).
func spliceSnapshotFrom(msgs []provider.Message) (SessionContentSnapshot, error) {
	digest, err := digestSessionMessages(msgs)
	if err != nil {
		return SessionContentSnapshot{}, err
	}
	return SessionContentSnapshot{messages: msgs, digest: digestString(digest)}, nil
}

// isDeterministicLoadNormalization verifies via SHA-256 transcript digest that
// a dirty session's in-memory view equals the exact deterministic result of
// NormalizeSession + migrateLegacyProviderContent over the raw on-disk bytes.
// Keeps benign load-time migrations (LPC / interrupted-turn repair) distinct
// from any non-deterministic or unattributed mutation.
func isDeterministicLoadNormalization(sess *Session) bool {
	if sess == nil || !sess.normalizedDirty || len(sess.rawMessages) == 0 {
		return false
	}
	recomputed := migrateLegacyProviderContent(NormalizeSession(sess.rawMessages))
	gotDigest, err1 := digestSessionMessages(sess.Messages)
	wantDigest, err2 := digestSessionMessages(recomputed)
	if err1 != nil || err2 != nil {
		return false
	}
	return gotDigest == wantDigest
}

// readPrepairSpliceSide 读拼接判据的一侧：先走严格快照（ok=strict，历史形态
// 不变）；严格拒了再区分「确定性 load 时修复」（降级可判）与真不可读（拒，
// 人话附缺什么）。
func readPrepairSpliceSide(path string) (SessionContentSnapshot, prepairSpliceRead, string) {
	snap, read, refusal, _ := readPrepairSpliceSideCoded(path)
	return snap, read, refusal
}

// readPrepairSpliceSideCoded 是 readPrepairSpliceSide 的带稳定归因码版本
// （"unreadable" | "damaged" | "digest-failed" | "dirty"），供干跑预判与
// 真实合并共享同一条读道与分类源，防止前端/干跑另起炉灶。
func readPrepairSpliceSideCoded(path string) (SessionContentSnapshot, prepairSpliceRead, string, string) {
	if snap, ok := LoadSessionContentSnapshot(path); ok {
		return snap, spliceReadStrict, "", ""
	}
	key := prepairSpliceMemoKey(path)
	if snap, ok := prepairSpliceMemoGet(key); ok {
		return snap, spliceReadDegraded, "", ""
	}
	sess, err := LoadSession(path)
	if err != nil || sess == nil {
		return SessionContentSnapshot{}, spliceReadRefused, fmt.Sprintf("transcript unreadable (%v)", err), "unreadable"
	}
	if sess.eventLogDamaged {
		return SessionContentSnapshot{}, spliceReadRefused, "event log damaged; the message chain cannot be trusted", "damaged"
	}
	snap, derr := spliceSnapshotFrom(sess.Messages)
	if derr != nil {
		return SessionContentSnapshot{}, spliceReadRefused, fmt.Sprintf("content digest failed (%v)", derr), "digest-failed"
	}
	if !sess.normalizedDirty {
		// 干净历史但严格面拒了（digest 竞态等瞬态）：按严格形态放行。
		return snap, spliceReadStrict, "", ""
	}
	if !isDeterministicLoadNormalization(sess) {
		return SessionContentSnapshot{}, spliceReadRefused, "non-deterministic transcript normalization mismatch", "dirty"
	}
	prepairSpliceMemoPut(key, snap)
	return snap, spliceReadDegraded, "", ""
}

// spliceRefusalReason 把两侧的拒绝读数收拢成一条人话（点名哪一侧缺什么）。
func spliceRefusalReason(ownerRefusal, backupRefusal string) string {
	parts := make([]string, 0, 2)
	if ownerRefusal != "" {
		parts = append(parts, "main line: "+ownerRefusal)
	}
	if backupRefusal != "" {
		parts = append(parts, "backup: "+backupRefusal)
	}
	return "content snapshot unavailable (fail-closed; " + strings.Join(parts, "; ") + ")"
}

// spliceDegradedSides 把降级读侧收拢成 Plan/Entry 的 Degraded 标记值。
func spliceDegradedSides(ownerRead, backupRead prepairSpliceRead) string {
	sides := make([]string, 0, 2)
	if ownerRead == spliceReadDegraded {
		sides = append(sides, "owner")
	}
	if backupRead == spliceReadDegraded {
		sides = append(sides, "backup")
	}
	return strings.Join(sides, " ")
}

// CheckPreRepairSplice 是拼接判据的纯读数层（两侧快照+内容连续性；零写入
// 零模型）。repairAt 是调用方从 repairlog 命中的改写锚点（unix 秒；0=无）。
//
// covered 的口径是集合级（备份每条消息都已在主线=主线已是长链），不能用
// 「备份独有前缀为空」判——共享头+分叉尾的形态（备份首轮与主线共享、丢失
// 段在后）独有前缀恰为空，但丢失段真实存在（tl1787 实测）。分叉段的边界
// 取消息级公共前缀并回退到最近的轮起点（接缝永不劈轮——孤儿工具结果会被
// provider 拒绝，promote 前缀对齐同一纪律）。
//
// tl1674c 降级：任一侧因 load 时修复不可严格读时，判据跑在修复后视图上并
// 带 Degraded 标记；真不可读（load error / 事件日志损坏 / 摘要失败）仍然
// fail-closed，Reason 点名哪一侧缺什么。
func CheckPreRepairSplice(ownerPath, backupTranscript string, repairAt int64) (PreRepairSplicePlan, error) {
	ownerSnap, ownerRead, ownerRefusal := readPrepairSpliceSide(ownerPath)
	backupSnap, backupRead, backupRefusal := readPrepairSpliceSide(backupTranscript)
	if ownerRead == spliceReadRefused || backupRead == spliceReadRefused {
		reason := spliceRefusalReason(ownerRefusal, backupRefusal)
		return PreRepairSplicePlan{Reason: reason}, fmt.Errorf("content snapshot unavailable; the splice verdict needs both sides readable: %s", reason)
	}
	ownerMsgs := trimLeadingSystemMessages(ownerSnap.messages)
	backupMsgs := trimLeadingSystemMessages(backupSnap.messages)
	// 链预览的对屏读数（tl1674b）：两侧 trim 后总条数，随每个判据出口带出；
	// tl1674c：降级读侧标记随每个出口带出（Plan 与登记档案袋同口径）。
	degraded := spliceDegradedSides(ownerRead, backupRead)
	sides := func(plan PreRepairSplicePlan) PreRepairSplicePlan {
		plan.OwnerMessages = len(ownerMsgs)
		plan.BackupMessages = len(backupMsgs)
		plan.Degraded = degraded
		return plan
	}

	// covered 口径（集合级）：备份每条消息都已在主线。
	known := make(map[string]struct{}, len(ownerMsgs))
	for _, m := range ownerMsgs {
		known[messageFingerprint(m)] = struct{}{}
	}
	unique := 0
	for _, m := range backupMsgs {
		if _, present := known[messageFingerprint(m)]; !present {
			unique++
		}
	}
	if unique == 0 {
		return sides(PreRepairSplicePlan{Reason: "backup fully contained in the main line (covered; nothing was lost)"}), nil
	}

	// 形态②分叉长链：精确公共前缀或 Diet strip_images SHA-8 等价公共前缀
	// （回退到轮边界）+ 备份独有段非空。
	k := commonPrefixLengthDietAware(ownerMsgs, backupMsgs)
	k = lastTurnStartAtOrBefore(backupMsgs, k)
	if k > 0 && k < len(backupMsgs) {
		return sides(PreRepairSplicePlan{
			Kind:            PreRepairSpliceDiverged,
			SharedPrefix:    k,
			SegmentStart:    k,
			SegmentEnd:      len(backupMsgs),
			SegmentMessages: len(backupMsgs) - k,
			SplicePoint:     k,
		}), nil
	}

	// 形态③a（tl1918 Diet 折叠续接内容连续性证明）：主线头部经 Diet fold 变为
	// 确定性本地折叠占位（[本地折叠] 已省略 N 条早期消息…），导致共享头前缀
	// k=0，但备份尾部仍在折叠占位之后与主线精确或 strip_images(SHA-8) 等价
	// 重接。即使缺少 repairlog 锚点（repairAt==0），重接指纹已证明同一会话
	// 连续性；只登记丢失的折叠前段 [0, forkIdx)，绝不放行无关/篡改链。
	if forkIdx, ok := dietFoldRejoinPoint(ownerMsgs, backupMsgs); ok {
		return sides(PreRepairSplicePlan{
			Kind:            PreRepairSpliceFoldContinuation,
			SharedPrefix:    0,
			SegmentStart:    0,
			SegmentEnd:      forkIdx,
			SegmentMessages: forkIdx,
			SplicePoint:     0,
		}), nil
	}

	// 形态③b 折叠续接（强锚点）：无公共前缀且连重接尾段也已被后续折叠替换，
	// 凭改写记录锚点（调用方已验时间线）登记整条旧链接在新链之前。
	if repairAt > 0 {
		return sides(PreRepairSplicePlan{
			Kind:            PreRepairSpliceFoldContinuation,
			SharedPrefix:    0,
			SegmentStart:    0,
			SegmentEnd:      len(backupMsgs),
			SegmentMessages: len(backupMsgs),
			SplicePoint:     0,
		}), nil
	}

	return sides(PreRepairSplicePlan{Reason: "no content continuity and no repair-record anchor — needs a manual HEAD pick"}), nil
}

// lastTurnStartAtOrBefore 把消息级分歧点对齐到轮边界（备份侧）：idx 本身
// 是轮起点时原样返回；否则回退到 idx 之前最近的轮起点；没有则 0（整段为
// 段）。接缝永不劈轮——孤儿工具结果会被 provider 拒绝。
func lastTurnStartAtOrBefore(msgs []provider.Message, idx int) int {
	if idx > len(msgs) {
		idx = len(msgs)
	}
	if idx < len(msgs) && isUserTurnStart(msgs[idx]) {
		return idx
	}
	for i := idx - 1; i >= 0; i-- {
		if isUserTurnStart(msgs[i]) {
			return i
		}
	}
	return 0
}

// exactCommonPrefixLength 数两侧（trim 后）的精确公共前缀长度（指纹逐条
// 相等；第一条分歧处停）。
func exactCommonPrefixLength(a, b []provider.Message) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && messageFingerprint(a[i]) == messageFingerprint(b[i]) {
		i++
	}
	return i
}

// isDietFoldPlaceholderMessage reports whether m is the deterministic user-role
// local-fold placeholder emitted by foldProjectionTail (no tool calls/images).
func isDietFoldPlaceholderMessage(m provider.Message) bool {
	return m.Role == provider.RoleUser &&
		len(m.ToolCalls) == 0 &&
		len(m.Images) == 0 &&
		IsFoldPlaceholderContent(m.Content)
}

// messageHasDataOrStrippedImage reports whether m carries either an embedded
// data-URL image or a deterministic strip_images placeholder.
func messageHasDataOrStrippedImage(m provider.Message) bool {
	for _, img := range m.Images {
		if strings.HasPrefix(img, "data:") || IsStrippedImagePlaceholder(img) {
			return true
		}
	}
	return false
}

// messagesDietStripEquivalent (tl1918) provides a cryptographic equivalence proof
// for Diet's deterministic strip_images transform. Two messages that differ
// verbatim are proven equivalent ONLY when:
//  1. Both have the same non-zero image count, and at least one image slot is a
//     proven (data-URL <-> [image: embedded payload stripped, sha8=<SHA256[:8]>, ...])
//     pair (every non-identical image slot must be such a pair — arbitrary edits
//     or forged sha8 tags fail closed);
//  2. After applying deterministic stripMessageImages to both messages, their
//     full canonical wire fingerprints (messageFingerprint) match bit-for-bit.
//
// Any real edit to text, role, tool calls, reasoning, or even 1 byte of the
// original image payload changes either the SHA-256 sha8 tag or the normalized
// wire fingerprint and returns false (fail-closed, tl1203 parity).
func messagesDietStripEquivalent(a, b provider.Message) bool {
	if messageFingerprint(a) == messageFingerprint(b) {
		return true
	}
	if len(a.Images) == 0 || len(a.Images) != len(b.Images) {
		return false
	}
	pairedStrip := false
	for i := range a.Images {
		ai, bi := a.Images[i], b.Images[i]
		if ai == bi {
			continue
		}
		switch {
		case strings.HasPrefix(ai, "data:") && bi == strippedImagePlaceholderFor(ai):
			pairedStrip = true
		case strings.HasPrefix(bi, "data:") && ai == strippedImagePlaceholderFor(bi):
			pairedStrip = true
		default:
			return false
		}
	}
	if !pairedStrip {
		return false
	}
	aNorm := stripMessageImages([]provider.Message{a})[0]
	bNorm := stripMessageImages([]provider.Message{b})[0]
	return messageFingerprint(aNorm) == messageFingerprint(bNorm)
}

// commonPrefixLengthDietAware extends exactCommonPrefixLength with the
// cryptographic strip_images equivalence proof.
func commonPrefixLengthDietAware(a, b []provider.Message) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && messagesDietStripEquivalent(a[i], b[i]) {
		i++
	}
	return i
}

// dietFoldRejoinPoint (tl1918) proves content continuity when Diet's
// foldProjectionTail folded the head of ownerMsgs into a deterministic local
// fold placeholder (breaking head-prefix equality k==0) while backupMsgs still
// shares the kept tail after the fold boundary.
//
// Fail-closed gates (guarding tl1203 against unrelated or tampered chains):
//  1. Structural fold signature: ownerMsgs must start with a deterministic
//     local-fold placeholder (isDietFoldPlaceholderMessage(ownerMsgs[0])).
//  2. Post-fold cryptographic overlap: matching runs strictly against
//     ownerMsgs[1:] (the post-fold kept+new tail, never matching the placeholder
//     itself), using either exact messageFingerprint or proven
//     messagesDietStripEquivalent (SHA-256 sha8).
//  3. Turn-aligned non-empty lost prefix: the first overlapping turn starts at
//     forkIdx > 0, so [0, forkIdx) is the genuinely lost pre-fold segment.
//  4. Anti-collision floor: at least 2 distinct messages in backupMsgs[forkIdx:]
//     must match ownerMsgs[1:] (or, when the kept tail has only 1 message, that
//     single message must be a non-trivial exact/strip-equiv match with at
//     least 16 bytes of content or tool calls).
func dietFoldRejoinPoint(ownerMsgs, backupMsgs []provider.Message) (int, bool) {
	if len(ownerMsgs) < 2 || len(backupMsgs) < 2 {
		return 0, false
	}
	if !isDietFoldPlaceholderMessage(ownerMsgs[0]) {
		return 0, false
	}
	postFold := ownerMsgs[1:]
	exactKnown := make(map[string]struct{}, len(postFold))
	stripKnown := make(map[string][]provider.Message)
	for _, m := range postFold {
		if fp := messageFingerprint(m); fp != "" {
			exactKnown[fp] = struct{}{}
		}
		if messageHasDataOrStrippedImage(m) {
			norm := stripMessageImages([]provider.Message{m})[0]
			if sfp := messageFingerprint(norm); sfp != "" {
				stripKnown[sfp] = append(stripKnown[sfp], m)
			}
		}
	}
	matchesOwner := func(b provider.Message) bool {
		if fp := messageFingerprint(b); fp != "" {
			if _, ok := exactKnown[fp]; ok {
				return true
			}
		}
		if len(stripKnown) > 0 && messageHasDataOrStrippedImage(b) {
			norm := stripMessageImages([]provider.Message{b})[0]
			if sfp := messageFingerprint(norm); sfp != "" {
				for _, cand := range stripKnown[sfp] {
					if messagesDietStripEquivalent(cand, b) {
						return true
					}
				}
			}
		}
		return false
	}

	turns := turnsOf(backupMsgs)
	msgOffset := 0
	forkIdx := -1
	for _, turn := range turns {
		for _, m := range turn {
			if matchesOwner(m) {
				forkIdx = msgOffset
				break
			}
		}
		if forkIdx >= 0 {
			break
		}
		msgOffset += len(turn)
	}
	if forkIdx <= 0 || forkIdx >= len(backupMsgs) {
		return 0, false
	}

	tail := backupMsgs[forkIdx:]
	matched := 0
	var singleMatch provider.Message
	for _, m := range tail {
		if matchesOwner(m) {
			matched++
			singleMatch = m
		}
	}
	if matched >= 2 {
		return forkIdx, true
	}
	if matched == 1 && len(tail) == 1 {
		if len(strings.TrimSpace(singleMatch.Content)) >= 16 || len(singleMatch.ToolCalls) > 0 || len(singleMatch.Images) > 0 {
			return forkIdx, true
		}
	}
	return 0, false
}

// PreRepairSpliceRequest 是登记入参：判据结果 + 备份身份 + 来源标记（校验值
// 由本层在登记时本地重算，调用方不带哈希——单一来源）。Source 必填（auto/
// manual 二选一；空值拒绝——自动与手动两条触发路径共用本函数，来源是唯一
// 可观测区分键）。
type PreRepairSpliceRequest struct {
	BackupDir        string
	BackupTranscript string
	Stamp            string
	Plan             PreRepairSplicePlan
	RepairAt         int64
	Source           string
}

// RegisterPreRepairSplice 把一条拼接登记写进主线档案袋（纯元信息；主线转录
// 与事件日志零触碰）。重复 backupDir 幂等拒绝；写原子（tmp+rename），失败
// 即无登记——主线无损的平凡推论。校验值在登记时本地重算（零额度）：段哈
// 希/拼接点前后边界指纹/备份内容摘要；主线自身的 ContentDigest/Turns/
// Revision 与 lineage 字段原值保留（内容未动，那些键未失效）。
func RegisterPreRepairSplice(ownerPath string, req PreRepairSpliceRequest) (PreRepairSpliceEntry, error) {
	entry := PreRepairSpliceEntry{SchemaVersion: 1, BackupDir: req.BackupDir, BackupTranscript: req.BackupTranscript, Stamp: req.Stamp, RepairAt: req.RepairAt}
	if entry.BackupDir == "" {
		return entry, fmt.Errorf("splice entry needs a backup dir")
	}
	// 来源闸（tl1674 阶段二）：auto/manual 二选一，空值或陌生值拒绝——自动
	// 与手动共用登记面，没有来源的登记无法观测区分（不留「来历不明」件）。
	switch req.Source {
	case PreRepairSpliceSourceAuto, PreRepairSpliceSourceManual:
		entry.Source = req.Source
	default:
		return entry, fmt.Errorf("splice entry needs a source (auto or manual); got %q", req.Source)
	}
	plan := req.Plan
	if !PreRepairSplicePlanSplicable(plan) {
		return entry, fmt.Errorf("refusing to register a non-splicable verdict: %s", req.Plan.Reason)
	}
	if HasPreRepairSplice(ownerPath, entry.BackupDir) {
		return entry, fmt.Errorf("this backup is already registered in the splice ledger (idempotent)")
	}
	// 登记读数与判据同一读侧（tl1674c）：同样的降级语义——校验值重算跑在与
	// 判据一致的视图上（修复后视图正是查询面重放要用的形态）；真不可读仍然
	// 拒（fail-closed，nothing written）。
	ownerSnap, ownerRead, ownerRefusal := readPrepairSpliceSide(ownerPath)
	backupSnap, backupRead, backupRefusal := readPrepairSpliceSide(req.BackupTranscript)
	if ownerRead == spliceReadRefused || backupRead == spliceReadRefused {
		return entry, fmt.Errorf("content snapshot unavailable at registration (fail-closed; nothing written): %s", spliceRefusalReason(ownerRefusal, backupRefusal))
	}
	ownerMsgs := trimLeadingSystemMessages(ownerSnap.messages)
	backupMsgs := trimLeadingSystemMessages(backupSnap.messages)
	if req.Plan.SegmentStart < 0 || req.Plan.SegmentEnd > len(backupMsgs) || req.Plan.SegmentStart >= req.Plan.SegmentEnd {
		return entry, fmt.Errorf("splice segment bounds out of range: [%d,%d) of %d", req.Plan.SegmentStart, req.Plan.SegmentEnd, len(backupMsgs))
	}
	segment := backupMsgs[req.Plan.SegmentStart:req.Plan.SegmentEnd]
	segDigest, err := digestSessionMessages(segment)
	if err != nil {
		return entry, fmt.Errorf("segment digest: %w", err)
	}
	entry.Kind = string(req.Plan.Kind)
	entry.SharedPrefix = req.Plan.SharedPrefix
	entry.SplicePoint = req.Plan.SplicePoint
	entry.SegmentStart = req.Plan.SegmentStart
	entry.SegmentEnd = req.Plan.SegmentEnd
	entry.SegmentHash = digestString(segDigest)
	if req.Plan.SplicePoint > 0 && req.Plan.SplicePoint <= len(ownerMsgs) {
		entry.BoundaryPrevHash = messageFingerprint(ownerMsgs[req.Plan.SplicePoint-1])
	}
	if req.Plan.SplicePoint < len(ownerMsgs) {
		entry.BoundaryNextHash = messageFingerprint(ownerMsgs[req.Plan.SplicePoint])
	}
	entry.OwnerMessages = len(ownerMsgs)
	entry.BackupDigest = backupSnap.digest
	// 降级标记与判据同口径：登记面如实复读实际读侧（判据与登记之间字节未动
	// 时两者一致；历史档案袋无此字段=严格读时代的登记）。
	entry.Degraded = spliceDegradedSides(ownerRead, backupRead)
	entry.RegisteredAt = time.Now().UTC().Format(time.RFC3339)

	entries, err := ReadPreRepairSpliceLedger(ownerPath)
	if err != nil {
		return entry, err
	}
	entries = append(entries, entry)
	doc := preRepairSpliceLedgerDoc{SchemaVersion: 1, Session: filepath.Base(ownerPath), Splices: entries}
	buf, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return entry, err
	}
	buf = append(buf, '\n')
	path := store.SessionSpliceLedger(ownerPath)
	if path == "" {
		return entry, fmt.Errorf("empty splice ledger path")
	}
	if err := fileutil.AtomicWriteFile(path, buf, 0o600); err != nil {
		return entry, err
	}
	return entry, nil
}
