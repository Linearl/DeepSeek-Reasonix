package agent

import (
	"errors"
)

// tl2216 R2 B-2: the checkpoint-rejection failure class that retrying can
// never fix. acceptCheckpointCandidate rejects a candidate whose tokens would
// not shrink the view (20261215 16:26 现场: fold 1030 tokens → 4344-token
// digest, 67126 >= 63812). That verdict is a function of the CURRENT session
// state — the same view re-planned on the next tick produces the same
// oversized digest and the same rejection, so every retry burns a full-price
// summary request (~60s each on the incident) for a foregone conclusion. The
// failure only becomes fixable when the session itself changes (a new write
// re-plans the fold), which is exactly the re-arm contract the cold-cache
// loop's park already implements for ErrNoFoldableRegion (task 424).
//
// The sentinel rides INSIDE the existing errCheckpointRejected wrapping, so
// every errors.Is(err, errCheckpointRejected) consumer keeps working; the new
// sentinel only ADDS the "deterministic, do not retry" classification.
var errCheckpointNoReduction = errors.New("candidate would not reduce tokens under the current session state")

// ErrCheckpointNoReduction is the exported face of errCheckpointNoReduction:
// desktop's cold-cache loop classifies terminal failures with it (the same
// park contract task 424 gives ErrNoFoldableRegion).
var ErrCheckpointNoReduction = errCheckpointNoReduction

// CompactionDeterministicallyRejected reports whether a compaction failure is
// the tl2216 R2 deterministic class: the checkpoint candidate cannot reduce
// the view under the CURRENT session state, so retrying over unchanged input
// can never succeed and the caller should park (re-arm on new activity)
// instead of retrying per tick. The physical-ceiling wrapper
// (errCheckpointCeiling, the truncation rescue's lane) is deliberately NOT
// classified here — task 516 installs partial fold progress above the
// ceiling, and the rescue owns its own retry semantics.
func CompactionDeterministicallyRejected(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errCheckpointNoReduction)
}

// tl2369 范围4：合并恢复的无进展终局（诊断 §4.2 现场：合并输入 40,715 →
// 40,715 未缩小）。mergeGroup 的降级梯（截断降级→收缩输入→二分）已验证
// 「每次输入确有缩小」才重试；二分产物未缩小时这条链到头了——同一批
// digests 在同一窗口下重跑注定同一结局，错误链挂哨兵供停车面分类。
var errMergeNoProgress = errors.New("merge recovery exhausted")

// ErrMergeNoProgress is the exported face of errMergeNoProgress: the desktop
// cold-cache loop parks the session on it (same re-arm-on-activity contract
// as ErrCheckpointNoReduction) instead of re-running the identical merge
// next tick.
var ErrMergeNoProgress = errMergeNoProgress

// CompactionMergeRecoveryExhausted reports the tl2369 merge no-progress
// terminal class: the merge input provably did not shrink across the degrade
// ladder, so retrying the identical merge can never succeed until the session
// itself changes.
func CompactionMergeRecoveryExhausted(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errMergeNoProgress)
}
