package control

// tl2108 acceptance 3: the cross-language stamp contract. The merged body the
// Go writer stamps (mergeInboxEnvelope) and the regex/prefix the TS frontend
// parses (desktop/frontend parseMergedMessage) are two independently written
// literals — the byte-level dual-truth-source risk. The golden file pins the
// REAL writer output for every canonical shape; this test fails the moment
// the Go format drifts from the checked-in bytes, and the TS contract test
// (desktop/frontend/src/__tests__/tl2108-merged-stamp-contract.test.ts) feeds
// the same golden to parseMergedMessage, so a TS-side regex drift fails there.
// Changing either side requires touching the golden — both tests go red until
// the format is reconciled on purpose.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/sessioninbox"
)

const mergedStampGoldenPath = "testdata/merged-message-stamp-golden.json"

type mergedStampGoldenCase struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Body  string `json:"body"`
}

type mergedStampGolden struct {
	Comment string                  `json:"comment"`
	Cases   []mergedStampGoldenCase `json:"cases"`
}

// mergedStampContractCases builds the canonical merged bodies through the REAL
// writer (mergeInboxEnvelope — the only code path that stamps 合并消息 into a
// transcript-bound envelope). The metas/envelopes mirror the field shapes from
// the 20261208 现场: collab sources, a source-less member, CJK bodies, a
// multi-line body, and a task-1106 nested carrier that must flatten.
func mergedStampContractCases(t *testing.T) mergedStampGolden {
	t.Helper()
	mode := CollabInboxMergeAll
	env := func(text, source string) sessioninbox.PromptEnvelope {
		return sessioninbox.PromptEnvelope{SubmitText: text, RawText: text, DisplayText: text, Source: source}
	}
	member := func(id, text, source string) ([]sessioninbox.InboxItemMeta, []sessioninbox.PromptEnvelope) {
		return []sessioninbox.InboxItemMeta{{ID: id, Source: source}}, []sessioninbox.PromptEnvelope{env(text, source)}
	}

	// Case 1: two members, each with a collab source (the 现场 ×2 shape).
	m1a, e1a := member("4fc4930b-1", "哨兵回执：转线通知收到，唤醒对象改为新18。", "collab:sc_aaa111")
	m1b, e1b := member("8822a861-2", "确认无误，三点对齐：①崩溃线归本线。", "collab:sc_bbb222")
	metas1 := append(append([]sessioninbox.InboxItemMeta{}, m1a...), m1b...)
	envelopes1 := append(append([]sessioninbox.PromptEnvelope{}, e1a...), e1b...)
	merged1 := mergeInboxEnvelope(metas1, envelopes1, mode)

	// Case 2: a member with NO source — the header must omit （来源 …）.
	m2a, e2a := member("no-source-3", "本地队列条目，无来源标注。", "")
	metas2 := append([]sessioninbox.InboxItemMeta{}, m2a...)
	envelopes2 := append([]sessioninbox.PromptEnvelope{}, e2a...)
	merged2 := mergeInboxEnvelope(metas2, envelopes2, mode)

	// Case 3: three members — no-source + two sourced, one body multi-line
	// (internal newlines must survive inside its segment).
	m3a, e3a := member("mix-a", "第一段：无来源成员。", "")
	m3b, e3b := member("mix-b", "计划线第一行\n计划线第二行\n计划线第三行", "collab:sc_ccc333")
	m3c, e3c := member("mix-c", "群聊投递：检查未发信的相关方。", "collab:human:local")
	metas3 := append(append(append([]sessioninbox.InboxItemMeta{}, m3a...), m3b...), m3c...)
	envelopes3 := append(append(append([]sessioninbox.PromptEnvelope{}, e3a...), e3b...), e3c...)
	merged3 := mergeInboxEnvelope(metas3, envelopes3, mode)

	// Case 4: task 1106 — member A already carries a merged body (a carrier
	// that re-entered a merge group); the writer must flatten it so the
	// output is ONE title plus one header per original leaf.
	carrierBody := mergeInboxEnvelope(
		[]sessioninbox.InboxItemMeta{{ID: "leaf-x", Source: "collab:sc_xxx"}, {ID: "leaf-y", Source: ""}},
		[]sessioninbox.PromptEnvelope{env("原文X", "collab:sc_xxx"), env("原文Y", "")},
		mode,
	).DisplayText
	m4a, e4a := member("carrier-1", carrierBody, "collab:sc_carrier")
	m4b, e4b := member("fresh-2", "后到的新成员。", "collab:sc_new")
	metas4 := append(append([]sessioninbox.InboxItemMeta{}, m4a...), m4b...)
	envelopes4 := append(append([]sessioninbox.PromptEnvelope{}, e4a...), e4b...)
	merged4 := mergeInboxEnvelope(metas4, envelopes4, mode)

	return mergedStampGolden{
		Comment: "tl2108 双端契约 golden：Go mergeInboxEnvelope（internal/control/inbox_merge.go）的真实输出字节。Go 侧测试比对产出防 Go 漂移；TS 契约测试（desktop/frontend/src/__tests__/tl2108-merged-stamp-contract.test.ts）读同一文件喂 parseMergedMessage 防 TS 漂移。改任一侧格式必须同步更新本 golden 并让两端测试绿。",
		Cases: []mergedStampGoldenCase{
			{Name: "two-members-with-sources", Count: 2, Body: merged1.DisplayText},
			{Name: "member-without-source", Count: 1, Body: merged2.DisplayText},
			{Name: "mixed-three-multiline", Count: 3, Body: merged3.DisplayText},
			{Name: "nested-carrier-flattened", Count: 3, Body: merged4.DisplayText},
		},
	}
}

// TestMergedStampContractGolden pins the writer bytes against the golden.
// Regenerate with: go test ./internal/control -run TestMergedStampContractGolden -update-golden
func TestMergedStampContractGolden(t *testing.T) {
	golden := mergedStampContractCases(t)
	if os.Getenv("TL2108_UPDATE_GOLDEN") != "" {
		out, err := json.MarshalIndent(golden, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(mergedStampGoldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mergedStampGoldenPath, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log("golden rewritten")
		return
	}
	raw, err := os.ReadFile(mergedStampGoldenPath)
	if err != nil {
		t.Fatalf("golden unreadable (run with TL2108_UPDATE_GOLDEN=1 to write it): %v", err)
	}
	var checked mergedStampGolden
	if err := json.Unmarshal(raw, &checked); err != nil {
		t.Fatalf("golden malformed: %v", err)
	}
	live := mergedStampContractCases(t)
	if len(checked.Cases) != len(live.Cases) {
		t.Fatalf("golden case count %d != live %d", len(checked.Cases), len(live.Cases))
	}
	for i, want := range checked.Cases {
		got := live.Cases[i]
		if got.Name != want.Name {
			t.Fatalf("case %d name drifted: golden=%s live=%s", i, want.Name, got.Name)
		}
		if got.Body != want.Body {
			t.Fatalf("case %s BODY DRIFT — the Go stamp format changed against the checked-in golden (and the TS contract test parses the same bytes):\n--- golden ---\n%s\n--- live ---\n%s", want.Name, want.Body, got.Body)
		}
	}
}
