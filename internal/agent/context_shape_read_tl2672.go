package agent

// tl2672 读侧增量估算入口：用 per-message wire-shape 表组合出与全量真算
// 同值的读数（对账钉在 TestTL2672ShapeMemoParity）。ok=false 时调用方必须
// 回退全量——任何怀疑（视图级变换 / 表戳失配 / suspect 参数）都 fail-open。

import (
	"unicode/utf8"

	"reasonix/internal/provider"
)

// shapeEstimateView 是一次增量估算的读数：tokens 走 estimatedShapeTokens
// 同一口径（calibration ratio / cold fallback / EWMA 修正全部保留），
// compactChars 供 observedContextTokens 的 charsOfMessages 线免扫描复用。
type shapeEstimateView struct {
	tokens       int
	compactChars int64
}

// shapeStamp O(1) 读取表对齐戳，不拷贝 transcript。
func (s *Session) shapeStamp() (count int, version uint64, rewrite int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.Messages), s.version, s.rewriteVersion
}

// estimatedVisibleRequestTokensMemo 是 estimatedVisibleRequestTokens 的增量
// 变体（读数路径专用：ContextUsedTokens / ContextMaintenanceSnapshot）。
// trigger / admission / composition 的既有调用继续走全量函数，行为不变
//（Non-goal：不优化 compaction 算法本身的统计面）。
func (a *Agent) estimatedVisibleRequestTokensMemo(visible []provider.Message) (shapeEstimateView, bool) {
	if a == nil || a.sess.conversation == nil {
		return shapeEstimateView{}, false
	}
	// 修复态 / role-coalesce 形态直接 fail-open（视图级变换使表统计线失效，
	// 且判定本身带副作用，只在常态走便宜判定）。
	if a.sess.reasoningReplayStrongProjection > 0 || a.strictAlternatingRoles {
		return shapeEstimateView{}, false
	}
	// 常态下投影段判定 == ProjectReplaySafeMessages（纯判定，健康视图零拷贝）。
	if _, changed := provider.ProjectReplaySafeMessages(a.providerForRequest(), visible); changed {
		return shapeEstimateView{}, false
	}
	count, version, rewrite := a.sess.conversation.shapeStamp()
	table := a.sess.conversation.shapeState.table.Load()
	if table != nil {
		table.mu.RLock()
		usable := table.alignedLocked(count, version, rewrite) && table.suspectArgsCount == 0
		table.mu.RUnlock()
		if !usable {
			// 戳失配（重写/原地改后）或 suspect：重建一次再判——重建把表
			// 重新对齐当前 transcript，而不是让增量路径就此失效。
			table = nil
		}
	}
	if table == nil {
		// 无表（冷启动 / 失配 / suspect）：直接用快照重建（快照与 stamp 之间
		// 可能并发 append，播种函数自会校验放弃）。
		msgs, snapVersion, snapRewrite := a.sess.conversation.snapshotWithVersion()
		table = a.sess.conversation.rebuildShapeTable(msgs, snapVersion, snapRewrite)
		count, version, rewrite = len(msgs), snapVersion, snapRewrite
		table.mu.RLock()
		usable := table.alignedLocked(count, version, rewrite) && table.suspectArgsCount == 0
		table.mu.RUnlock()
		if !usable {
			return shapeEstimateView{}, false
		}
	}
	total := msgShapeParts{}
	for _, m := range visible {
		if p, ok := table.lookup(m.ID); ok {
			total.add(p)
			continue
		}
		// 表 miss 段（projection 摘要 body 消息——不在 canonical 索引内）：
		// 现算。体量小（fold 摘要头部几条），统计管道与漏斗同体不漂移。
		total.add(msgShapePartsOf(m))
	}
	if total.suspectArgs {
		return shapeEstimateView{}, false
	}
	chars, cjkRunes, cjkBytes := total.calibrationCounts(a.sharedWindowPolicy())
	// tools 段（requestCalibrationTextShape 尾段）：读侧每次统计，不缓存
	// ——工具注册/移除的 gauge 联动由 TestContextUsedTokensFollowsLiveToolRegistry
	// 钉住。
	tools := a.providerToolSchemas()
	chars += 8 * int64(len(tools))
	for _, schema := range tools {
		for _, s := range [...]string{schema.Name, schema.Description, string(schema.Parameters)} {
			chars += int64(len(s))
			for _, r := range s {
				if isCJKRune(r) {
					cjkRunes++
					cjkBytes += int64(utf8.RuneLen(r))
				}
			}
		}
	}
	shape := requestCalibrationShape{
		requestChars: chars,
		imageTokens:  total.imageTokens,
		compactChars: total.compactChars,
		cjkRunes:     cjkRunes,
		cjkBytes:     cjkBytes,
	}
	return shapeEstimateView{tokens: a.estimatedShapeTokens(shape), compactChars: total.compactChars}, true
}

// sharedWindowPolicy 是 requestCalibrationShape 同源的 policy 读取。
func (a *Agent) sharedWindowPolicy() provider.SharedWindowInputPolicy {
	return sharedWindowInputPolicyOf(a.providerForRequest())
}
