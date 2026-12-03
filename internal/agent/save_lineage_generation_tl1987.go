package agent

import (
	"errors"
	"fmt"
	"log/slog"
)

// tl1987 跨进程 lineage 盖写收口：进程代际闸。
//
// 现场（tl1968 归因③，20261203）：旧进程 36828（12-02 起存活，内存 lineage
// ~540）在 07:48–08:32 之间把新进程 38624 的 diet 884 盖回 ~540。盖写向量不
// 是快照保存主路径（revision CAS 挡得住），而是 rename 型采纳族：fork 晚于
// 新代际落盘时，转正的 mtime 安静判定把「fork 前的新代际写」当「安静」，副
// 本的旧 lineage 整体 rename 上主名，无任何防护。
//
// 防护 = 进程代际标量（WriterStartedAt，进程出生时刻）：采纳者在锁窗口内读
// 主 meta，主 lineage 的落盘代际比本进程新 ⇒ 拒绝 + 双代际标量留痕。语义上
// 这是永久拒绝（进程不会变年轻）——调用方按语义拒绝处置（出队/结构化阻止），
// 不进重试阶梯。non-goals：不动 tl1203 stale-serving、不动 Diet 折叠事务本
// 体、不动 tl1785 角色门、不做跨进程文件锁（沿用既有单实例假设）。

// ErrLineageGenerationGuarded reports that a rename-based lineage adoption was
// declined because the on-disk lineage was last written by a newer process
// generation (tl1987). Callers must treat it as permanent (the guard input —
// process birth order — never reverses): drop the armed adoption instead of
// retrying; the copy stays isolated and both sides remain intact.
var ErrLineageGenerationGuarded = errors.New("lineage generation guard: the on-disk lineage was written by a newer process generation")

// guardLineageGenerationOverwrite decides whether this process may adopt
// (rename over) the lineage currently on mainPath. Non-empty reason = decline;
// the returned meta carries the disk lineage's generation scalars for the
// caller's trace. Absent or unreadable meta never declines (a missing claim
// cannot revoke an adoption; unreadable sidecars have their own repair paths),
// and a zero WriterStartedAt (legacy sidecar) reads as the oldest generation —
// the guard only bites once both sides carry the scalar.
func guardLineageGenerationOverwrite(mainPath string) (BranchMeta, string) {
	meta, ok, err := loadBranchMetaRetry(mainPath)
	if err != nil || !ok {
		return BranchMeta{}, ""
	}
	disk := meta.WriterStartedAt
	mine := SessionWriterStartedAt()
	if disk <= mine {
		return meta, ""
	}
	return meta, fmt.Sprintf("disk lineage writer generation %d (writer %s) is newer than this process generation %d (writer %s)",
		disk, meta.WriterID, mine, SessionWriterID())
}

// declineLineageGenerationGuard logs the dual-generation trace and returns the
// typed error. Shared by both guarded adoption points (tl1352 promotion
// transaction and consolidation's default path) so the slog shape is one
// greppable form.
func declineLineageGenerationGuard(op, mainPath, actorPath string, meta BranchMeta) error {
	slog.Warn("lineage generation guard declined the adoption; a newer process generation owns the main lineage (tl1987)",
		"op", op,
		"main", mainPath,
		"actor", actorPath,
		"disk_writer_started_at", meta.WriterStartedAt,
		"disk_writer_id", meta.WriterID,
		"writer_started_at", SessionWriterStartedAt(),
		"writer_id", SessionWriterID())
	return fmt.Errorf("%w: %s", ErrLineageGenerationGuarded, "disk lineage written by a newer process generation")
}
