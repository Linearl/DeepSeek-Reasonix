package agent

// tl2156（用户报障四问之 1+3）：分段进度卡完成态实测值——done 段悬浮卡的
// 输出数字必须是 provider 实测 completion tokens（summary request readout
// 同源），不再是 dual-density 估计。前端对 done 行去掉「约」前缀，估计值
// 冒充实测就是假读数。回填点 = extractFragmentResilient 把
// foldSummary.Usage.CompletionTokens 交给 segmentDone（usage 缺失时按旧
// 口径回退估计，segmentDoneOutTokens）。wire 协议零变化：CompactionSegment.
// OutputTokens 字段原样，只换数值口径。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
)

// 验收：done 段的 OutputTokens = stub 的精确 CompletionTokens（16），不是
// 摘要文本的估计（"- goal: fragment digest one" ≈ 7）。破坏即红对偶：把
// segmentDone 的取值退回 estimateLiveTokensFromText，此红（7≠16）。
func TestDoneSegmentCarriesExactOutTokens(t *testing.T) {
	const window = 1_000_000
	// saturationStubProvider 正常路径 CompletionTokens 恒 16（tl2105 stub）。
	prov := &saturationStubProvider{window: window, script: []saturationReply{
		{promptTokens: 50_000, text: "- goal: fragment digest one"},
	}}
	a := segmentAgent(t, prov, bigWindowSegmentSession(600), window)
	a.compactionLive.begin("manual", 0)
	defer a.compactionLive.stop()

	var mu sync.Mutex
	var last *event.Compaction
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionProgress {
			mu.Lock()
			c := e.Compaction
			if len(c.Segments) > 0 {
				snap := c
				last = &snap
			}
			mu.Unlock()
		}
	})

	fold := bigWindowSegmentSession(600).Messages
	if _, err := a.chunkedFoldSummary(context.Background(), fold, "", func(done, total int) {
		a.compactionLiveFoldProgress(done, total)
	}); err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if last == nil {
		t.Fatal("no CompactionProgress carried segments — the popover wire leg is dead")
	}
	doneCount := 0
	for _, seg := range last.Segments {
		if seg.Status != "done" {
			continue
		}
		doneCount++
		estimate := estimateLiveTokensFromText("- goal: fragment digest one")
		if seg.OutputTokens == estimate {
			t.Fatalf("done segment #%d carries the dual-density estimate (%d) — the exact completion tokens must ride instead", seg.Index, estimate)
		}
		if seg.OutputTokens != 16 {
			t.Fatalf("done segment #%d OutputTokens = %d, want the provider-billed 16", seg.Index, seg.OutputTokens)
		}
	}
	if doneCount == 0 {
		t.Fatal("no segment reached done — the run's segment lifecycle is broken")
	}
}

// segmentDoneOutTokens 取值表：usage 缺失（exactOut=0）回退 dual-density
// 估计；usage 在（>0）用精确值——集成层 stub 恒报 usage，回退腿在这里钉住。
func TestSegmentDoneOutTokensFallback(t *testing.T) {
	const text = "word word word word word word word word"
	if got := segmentDoneOutTokens(text, 0); got != estimateLiveTokensFromText(text) {
		t.Fatalf("fallback = %d, want the text estimate %d", got, estimateLiveTokensFromText(text))
	}
	if got := segmentDoneOutTokens(text, 3534); got != 3534 {
		t.Fatalf("exact = %d, want the provider-billed 3534", got)
	}
	// 负值同走回退腿（防御：CompletionTokens 恒非负，此条保不受未来改动误伤）。
	if got := segmentDoneOutTokens(text, -1); got != estimateLiveTokensFromText(text) {
		t.Fatalf("negative exact = %d, want the text estimate", got)
	}
}

// 编译面钉：done 行前端无「约」的语义依赖本回填（估计冒充实测=假读数）。
// 若有人把 segmentDone 取值退回 estimateLiveTokensFromText，上面的集成测
// 已红；此条防「删 helper 保旧口径」的静默回归。
func TestSegmentDoneHelperWiredIntoExtract(t *testing.T) {
	root := filepath.Join("..", "..")
	src, err := os.ReadFile(filepath.Join(root, "internal", "agent", "session_extract.go"))
	if err != nil {
		t.Fatalf("read session_extract.go: %v", err)
	}
	if !strings.Contains(string(src), "segmentDoneOutTokens(res, exactOut)") {
		t.Fatal("session_extract.go no longer routes the fragment done figure through segmentDoneOutTokens — done segments will render estimates as actuals")
	}
}
