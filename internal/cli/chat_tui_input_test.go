package cli

import (
	"errors"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/i18n"
	"reasonix/internal/secrets"
)

// TestInsertNewlineKeyBinding verifies newChatTUI actually wires shift+enter
// into the textarea's InsertNewline binding (plain Enter submits, so a newline
// needs a modifier). It exercises the real constructor, not a hand-built binding.
func TestInsertNewlineKeyBinding(t *testing.T) {
	ctrl := control.New(control.Options{})
	m := newChatTUI(ctrl, "", make(chan event.Event, 1), 80)
	keys := m.input.KeyMap.InsertNewline.Keys()
	found := slices.Contains(keys, "shift+enter")
	if !found {
		t.Errorf("newChatTUI InsertNewline should include shift+enter, got %v", keys)
	}
}

func TestCtrlHomeEndScrollKeyBindings(t *testing.T) {
	ctrl := control.New(control.Options{})
	ch := make(chan event.Event, 1)
	notice := agentEventMsg(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "line"})
	adv := func(m chatTUI, msg tea.Msg) chatTUI {
		n, _ := m.Update(msg)
		return n.(chatTUI)
	}

	cur := adv(newChatTUI(ctrl, "", ch, 80), tea.WindowSizeMsg{Width: 80, Height: 8})
	for range 12 {
		cur = adv(cur, notice)
	}
	// Viewport should be at the bottom after output.
	if !cur.viewport.AtBottom() {
		t.Fatal("viewport should start at the bottom after streaming output")
	}

	// Ctrl+Home should scroll to the top.
	cur = adv(cur, tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	if !cur.viewport.AtTop() {
		t.Fatalf("ctrl+home should scroll to top, AtTop=%v, YOffset=%d", cur.viewport.AtTop(), cur.viewport.YOffset())
	}

	// Ctrl+End should scroll back to the bottom.
	cur = adv(cur, tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	if !cur.viewport.AtBottom() {
		t.Fatalf("ctrl+end should scroll to bottom, AtBottom=%v, YOffset=%d", cur.viewport.AtBottom(), cur.viewport.YOffset())
	}
}

func TestMouseWheelAndPageKeysScrollTranscript(t *testing.T) {
	ctrl := control.New(control.Options{})
	ch := make(chan event.Event, 1)
	notice := agentEventMsg(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "line"})
	adv := func(m chatTUI, msg tea.Msg) chatTUI {
		n, cmd := m.Update(msg)
		_, wheel := msg.(tea.MouseWheelMsg)
		_, key := msg.(tea.KeyPressMsg)
		if cmd != nil && (wheel || key) {
			t.Fatalf("viewport update %T should rely on the renderer diff, got command %T", msg, cmd)
		}
		return n.(chatTUI)
	}
	cur := adv(newChatTUI(ctrl, "", ch, 80), tea.WindowSizeMsg{Width: 80, Height: 10})
	for range 40 {
		cur = adv(cur, notice)
	}
	if !cur.viewport.AtBottom() {
		t.Fatal("viewport should start at bottom after overflowing output")
	}
	bottom := cur.viewport.YOffset()
	if bottom <= cur.viewport.Height()+3 {
		t.Fatalf("test transcript did not overflow enough: bottom=%d height=%d", bottom, cur.viewport.Height())
	}
	cur.legacyScrollClear = false
	cur = adv(cur, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if got, want := cur.viewport.YOffset(), bottom-3; got != want {
		t.Fatalf("wheel-up YOffset = %d, want %d", got, want)
	}
	cur = adv(cur, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if got := cur.viewport.YOffset(); got != bottom {
		t.Fatalf("wheel-down should return by one wheel step, YOffset=%d want bottom=%d", got, bottom)
	}
	cur = adv(cur, tea.KeyPressMsg{Code: tea.KeyPgUp})
	pageUp := cur.viewport.YOffset()
	if got, want := pageUp, bottom-cur.viewport.Height(); got != want {
		t.Fatalf("PageUp YOffset = %d, want %d", got, want)
	}
	cur = adv(cur, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if got := cur.viewport.YOffset(); got != bottom {
		t.Fatalf("PageDown should return to bottom from one page up, YOffset=%d want %d", got, bottom)
	}
}

func TestRunningStreamPreservesScrolledReadingPosition(t *testing.T) {
	ctrl := control.New(control.Options{})
	ch := make(chan event.Event, 1)
	notice := agentEventMsg(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "line"})
	adv := func(m chatTUI, msg tea.Msg) chatTUI {
		n, _ := m.Update(msg)
		return n.(chatTUI)
	}

	cur := adv(newChatTUI(ctrl, "", ch, 80), tea.WindowSizeMsg{Width: 80, Height: 10})
	for range 40 {
		cur = adv(cur, notice)
	}
	cur.state = tuiRunning
	cur = adv(cur, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	readOffset := cur.viewport.YOffset()
	if cur.viewport.AtBottom() {
		t.Fatal("wheel-up should leave the bottom before streaming output arrives")
	}

	cur = adv(cur, agentEventMsg(event.Event{Kind: event.Text, Text: "streamed paragraph\n\n"}))
	if cur.viewport.AtBottom() {
		t.Fatal("streaming output must not yank a scrolled-up reader back to bottom")
	}
	if got := cur.viewport.YOffset(); got != readOffset {
		t.Fatalf("streaming output should preserve reading offset, got %d want %d", got, readOffset)
	}

	cur = adv(cur, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if got, want := cur.viewport.YOffset(), readOffset+3; got != want {
		t.Fatalf("wheel-down while running should move one wheel step, got %d want %d", got, want)
	}
	if cur.viewport.AtBottom() {
		t.Fatal("one wheel-down step from the reading position should not jump straight to bottom")
	}
}

func TestTranscriptScrollbarClickAndDrag(t *testing.T) {
	ctrl := control.New(control.Options{})
	ch := make(chan event.Event, 1)
	notice := agentEventMsg(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "line"})
	adv := func(m chatTUI, msg tea.Msg) chatTUI {
		n, _ := m.Update(msg)
		return n.(chatTUI)
	}

	cur := adv(newChatTUI(ctrl, "", ch, 80), tea.WindowSizeMsg{Width: 80, Height: 10})
	for range 40 {
		cur = adv(cur, notice)
	}
	cur.viewport.GotoTop()
	barX := cur.viewport.Width()
	bottomRow := cur.viewport.Height() - 1

	cur = adv(cur, tea.MouseClickMsg{X: barX, Y: 0, Button: tea.MouseLeft})
	if cur.sel.active {
		t.Fatal("clicking the scrollbar must not start transcript selection")
	}
	if !cur.scrollbarDrag {
		t.Fatal("left-click on scrollbar should start scrollbar drag")
	}

	cur = adv(cur, tea.MouseMotionMsg{X: barX, Y: bottomRow, Button: tea.MouseLeft})
	if !cur.viewport.AtBottom() {
		t.Fatalf("dragging scrollbar to bottom should reach bottom, YOffset=%d", cur.viewport.YOffset())
	}
	if cur.sel.active {
		t.Fatal("dragging the scrollbar must not leave a transcript selection")
	}

	cur = adv(cur, tea.MouseReleaseMsg{X: barX, Y: bottomRow, Button: tea.MouseLeft})
	if cur.scrollbarDrag {
		t.Fatal("mouse release should end scrollbar drag")
	}
	if cur.sel.active {
		t.Fatal("scrollbar release must not create a text selection")
	}

	cur.viewport.GotoTop()
	cur = adv(cur, tea.MouseClickMsg{X: barX - 1, Y: 0, Button: tea.MouseLeft})
	if !cur.sel.active {
		t.Fatal("clicking the transcript content column next to the scrollbar should still start selection")
	}
}

func TestShiftInsertPastesClipboardText(t *testing.T) {
	setLocalClipboardSession(t)
	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("before ")

	previous := readNativeClipboardText
	t.Cleanup(func() { readNativeClipboardText = previous })
	readNativeClipboardText = func() (string, error) { return "pasted text", nil }

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModShift})
	m = next.(chatTUI)
	if got := m.input.Value(); got != "before " {
		t.Fatalf("Shift+Insert changed the composer before the async read: %q", got)
	}
	result := clipboardTextPasteResultFromCmd(t, cmd)
	next, _ = m.Update(result)
	m = next.(chatTUI)

	if got := m.input.Value(); got != "before pasted text" {
		t.Fatalf("Shift+Insert paste produced %q, want %q", got, "before pasted text")
	}
}

func TestShiftInsertPasteOverSSHDoesNotReadRemoteClipboard(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "host 22 client 1234")
	t.Setenv("SSH_CLIENT", "")
	t.Setenv("SSH_TTY", "")

	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("before ")

	previous := readNativeClipboardText
	t.Cleanup(func() { readNativeClipboardText = previous })
	readNativeClipboardText = func() (string, error) {
		t.Fatal("SSH Shift+Insert paste must not read the remote host clipboard")
		return "", nil
	}

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModShift})
	m = next.(chatTUI)
	result := clipboardTextPasteResultFromCmd(t, cmd)
	if !result.remote {
		t.Fatalf("SSH Shift+Insert paste result = %+v, want remote hint", result)
	}

	next, _ = m.Update(result)
	m = next.(chatTUI)
	if got := m.input.Value(); got != "before " {
		t.Fatalf("SSH Shift+Insert paste changed composer to %q", got)
	}
}

func TestMouseRightClickWithoutSelectionPastesClipboardText(t *testing.T) {
	setLocalClipboardSession(t)
	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("before ")

	previous := readNativeClipboardText
	t.Cleanup(func() { readNativeClipboardText = previous })
	readNativeClipboardText = func() (string, error) { return "pasted text", nil }

	next, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseRight})
	m = next.(chatTUI)
	result := clipboardTextPasteResultFromCmd(t, cmd)
	next, _ = m.Update(result)
	m = next.(chatTUI)

	if got := m.input.Value(); got != "before pasted text" {
		t.Fatalf("right-click paste produced %q, want %q", got, "before pasted text")
	}
}

func TestMouseRightClickPasteOverSSHDoesNotReadRemoteClipboard(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "host 22 client 1234")
	t.Setenv("SSH_CLIENT", "")
	t.Setenv("SSH_TTY", "")

	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("before ")

	previous := readNativeClipboardText
	t.Cleanup(func() { readNativeClipboardText = previous })
	readNativeClipboardText = func() (string, error) {
		t.Fatal("SSH right-click paste must not read the remote host clipboard")
		return "", nil
	}

	next, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseRight})
	m = next.(chatTUI)
	result := clipboardTextPasteResultFromCmd(t, cmd)
	if !result.remote {
		t.Fatalf("SSH right-click paste result = %+v, want remote hint", result)
	}

	next, _ = m.Update(result)
	m = next.(chatTUI)
	if got := m.input.Value(); got != "before " {
		t.Fatalf("SSH right-click paste changed composer to %q", got)
	}
	if got := strings.Join(m.transcript, "\n"); !strings.Contains(got, i18n.M.ClipboardTextPasteRemoteHint) {
		t.Fatalf("SSH right-click paste notice = %q, want %q", got, i18n.M.ClipboardTextPasteRemoteHint)
	}
}

func TestMouseRightClickPasteUsesCanonicalFoldedPastePath(t *testing.T) {
	setLocalClipboardSession(t)
	m := newComposerMouseTestTUI(t, 60, 16)
	pasted := "one\ntwo\nthree\nfour\nfive"

	previous := readNativeClipboardText
	t.Cleanup(func() { readNativeClipboardText = previous })
	readNativeClipboardText = func() (string, error) { return pasted, nil }

	next, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseRight})
	m = next.(chatTUI)
	result := clipboardTextPasteResultFromCmd(t, cmd)
	next, _ = m.Update(result)
	m = next.(chatTUI)

	if got := m.input.Value(); got != "[Pasted text #1 · 5 lines] " {
		t.Fatalf("right-click folded paste display = %q", got)
	}
	if len(m.pastedBlocks) != 1 || m.pastedBlocks[0].text != pasted {
		t.Fatalf("right-click folded paste block = %+v", m.pastedBlocks)
	}
}

func TestMiddleClickUsesTmuxPasteBufferInsideTmux(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1,0")
	previousTmux := readTmuxPasteBuffer
	previousPrimary := readPrimaryPasteSelection
	t.Cleanup(func() {
		readTmuxPasteBuffer = previousTmux
		readPrimaryPasteSelection = previousPrimary
	})
	readTmuxPasteBuffer = func() (string, error) { return "tmux buffer", nil }
	readPrimaryPasteSelection = func() (string, error) {
		t.Fatal("middle-click inside tmux must not read the desktop PRIMARY selection")
		return "", nil
	}

	msg := pasteMiddleClick()()
	paste, ok := msg.(tea.PasteMsg)
	if !ok || paste.Content != "tmux buffer" {
		t.Fatalf("middle-click result = %#v, want tmux-buffer PasteMsg", msg)
	}
}

func TestMouseMiddleClickPastesPrimarySelectionThroughCanonicalPath(t *testing.T) {
	setLocalClipboardSession(t)
	t.Setenv("TMUX", "")
	previous := readPrimaryPasteSelection
	t.Cleanup(func() { readPrimaryPasteSelection = previous })
	readPrimaryPasteSelection = func() (string, error) { return "primary selection", nil }

	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("before ")
	next, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseMiddle})
	m = next.(chatTUI)
	paste := middleClickPasteResultFromCmd(t, cmd)
	next, _ = m.Update(paste)
	m = next.(chatTUI)

	if got := m.input.Value(); got != "before primary selection" {
		t.Fatalf("middle-click paste produced %q, want %q", got, "before primary selection")
	}
}

func TestMouseMiddleClickDoesNotMutateHiddenComposer(t *testing.T) {
	setLocalClipboardSession(t)
	t.Setenv("TMUX", "")
	previous := readPrimaryPasteSelection
	t.Cleanup(func() { readPrimaryPasteSelection = previous })
	readPrimaryPasteSelection = func() (string, error) {
		t.Fatal("middle-click with a hidden composer must not read PRIMARY")
		return "", nil
	}

	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("before")
	m.pendingApproval = &event.Approval{ID: "approval", Tool: "bash", Subject: "echo hi"}
	if !m.hideComposer() {
		t.Fatal("test setup did not hide composer")
	}

	next, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseMiddle})
	m = next.(chatTUI)
	if cmd != nil {
		t.Fatalf("hidden-composer middle-click returned command with message %#v", cmd())
	}
	if got := m.input.Value(); got != "before" {
		t.Fatalf("hidden composer changed to %q", got)
	}
}

func TestMouseMiddleClickPasteOverSSHDoesNotReadRemotePrimary(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "host 22 client 1234")
	t.Setenv("SSH_CLIENT", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("TMUX", "")
	previous := readPrimaryPasteSelection
	t.Cleanup(func() { readPrimaryPasteSelection = previous })
	readPrimaryPasteSelection = func() (string, error) {
		t.Fatal("SSH middle-click must not read PRIMARY on the remote host")
		return "", nil
	}

	m := newComposerMouseTestTUI(t, 60, 16)
	next, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseMiddle})
	m = next.(chatTUI)
	result := clipboardTextPasteResultFromCmd(t, cmd)
	if !result.remote {
		t.Fatalf("SSH middle-click paste result = %+v, want remote hint", result)
	}

	next, _ = m.Update(result)
	m = next.(chatTUI)
	if got := strings.Join(m.transcript, "\n"); !strings.Contains(got, i18n.M.ClipboardTextPasteRemoteHint) {
		t.Fatalf("SSH middle-click paste notice = %q, want %q", got, i18n.M.ClipboardTextPasteRemoteHint)
	}
}

func TestMiddleClickUsesPrimarySelectionOutsideTmux(t *testing.T) {
	t.Setenv("TMUX", "")
	previousTmux := readTmuxPasteBuffer
	previousPrimary := readPrimaryPasteSelection
	t.Cleanup(func() {
		readTmuxPasteBuffer = previousTmux
		readPrimaryPasteSelection = previousPrimary
	})
	readTmuxPasteBuffer = func() (string, error) {
		t.Fatal("middle-click outside tmux must not read a tmux buffer")
		return "", nil
	}
	readPrimaryPasteSelection = func() (string, error) { return "primary selection", nil }

	msg := pasteMiddleClick()()
	paste, ok := msg.(tea.PasteMsg)
	if !ok || paste.Content != "primary selection" {
		t.Fatalf("middle-click result = %#v, want PRIMARY-selection PasteMsg", msg)
	}
}

func TestMiddleClickTmuxReadFailureIsSilent(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1,0")
	previous := readTmuxPasteBuffer
	t.Cleanup(func() { readTmuxPasteBuffer = previous })
	readTmuxPasteBuffer = func() (string, error) { return "", errors.New("no buffers") }

	if msg := pasteMiddleClick()(); msg != nil {
		t.Fatalf("failed tmux-buffer read returned %#v, want silent no-op", msg)
	}
}

func TestMiddleClickPasteCommandsFilterRegisteredCredentials(t *testing.T) {
	t.Setenv(middleClickPasteHelperFlag, "1")
	t.Setenv(middleClickPasteHelperMode, "credential")
	t.Setenv(middleClickPasteTestValue, "credential-leaked")
	secrets.RegisterCredentialEnvKeys([]string{middleClickPasteTestValue})

	previous := newPasteCommand
	t.Cleanup(func() { newPasteCommand = previous })
	newPasteCommand = func(_ string, _ ...string) *exec.Cmd {
		return exec.Command(os.Args[0], "-test.run=^TestMiddleClickPasteCommandHelper$")
	}

	for name, read := range map[string]func() (string, error){
		"tmux":    readTmuxBuffer,
		"primary": readPrimarySelection,
	} {
		t.Run(name, func(t *testing.T) {
			text, err := read()
			if err != nil {
				t.Fatal(err)
			}
			if text != "filtered" {
				t.Fatalf("paste helper inherited registered credential: %q", text)
			}
		})
	}
}

func TestReadPrimarySelectionRequestsTextAndPreservesNewlines(t *testing.T) {
	t.Setenv(middleClickPasteHelperFlag, "1")
	t.Setenv(middleClickPasteHelperMode, "newlines")

	previous := newPasteCommand
	t.Cleanup(func() { newPasteCommand = previous })
	called := false
	newPasteCommand = func(name string, args ...string) *exec.Cmd {
		called = true
		if name != "wl-paste" {
			t.Fatalf("first PRIMARY helper = %q, want wl-paste", name)
		}
		want := []string{"--primary", "--type", "text", "--no-newline"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("wl-paste args = %q, want %q", args, want)
		}
		return exec.Command(os.Args[0], "-test.run=^TestMiddleClickPasteCommandHelper$")
	}

	text, err := readPrimarySelection()
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("PRIMARY helper was not invoked")
	}
	if text != "line\n\n" {
		t.Fatalf("PRIMARY selection = %q, want trailing newlines preserved", text)
	}
}

// TestMouseDragReleaseAutoCopies verifies that releasing the mouse after a
// left-drag over the transcript copies the selection to the clipboard
// automatically (native terminal convention), keeps the selection highlighted
// so a follow-up right-click can still re-copy it, and arms the transient
// "copied to clipboard" status-line notice.
func TestMouseDragReleaseAutoCopies(t *testing.T) {
	setLocalClipboardSession(t)
	m := newTestChatTUI()
	m.transcript = []string{"hello world"}
	m.wrappedLines = []string{"hello world"}
	m.sel = selection{active: true, anchor: selPos{line: 0, col: 0}, head: selPos{line: 0, col: 5}}

	out, cmd := m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft})
	m2, ok := out.(chatTUI)
	if !ok {
		t.Fatalf("Update returned %T, want chatTUI", out)
	}

	if cmd == nil {
		t.Fatal("release after a real drag should return a cmd (clipboard copy + notice)")
	}
	if !m2.sel.active {
		t.Error("selection should stay highlighted after auto-copy so right-click can re-copy it")
	}
	if m2.copyNoticeText != "" {
		t.Error("copy must not claim success before the native clipboard write completes")
	}

	previous := writeNativeClipboardText
	t.Cleanup(func() { writeNativeClipboardText = previous })
	writeNativeClipboardText = func(text string) error {
		if text != "hello" {
			t.Fatalf("native clipboard text = %q, want hello", text)
		}
		return nil
	}
	result := clipboardCopyResultFromCmd(t, cmd)
	out, _ = m2.Update(result)
	m3 := out.(chatTUI)
	if m3.copyNoticeText != i18n.M.MouseCopiedHint {
		t.Errorf("completed native copy notice = %q, want %q", m3.copyNoticeText, i18n.M.MouseCopiedHint)
	}
}

// TestCtrlInsertCopiesTranscriptSelection verifies the terminal-convention
// Ctrl+Insert copy key copies an active transcript selection to the clipboard
// and arms the copied notice, without Ctrl+C's destructive side effects.
func TestCtrlInsertCopiesTranscriptSelection(t *testing.T) {
	setLocalClipboardSession(t)
	m := newTestChatTUI()
	m.transcript = []string{"hello world"}
	m.wrappedLines = []string{"hello world"}
	m.sel = selection{active: true, anchor: selPos{line: 0, col: 0}, head: selPos{line: 0, col: 5}}

	previous := writeNativeClipboardText
	t.Cleanup(func() { writeNativeClipboardText = previous })
	writeNativeClipboardText = func(text string) error {
		if text != "hello" {
			t.Fatalf("native clipboard text = %q, want hello", text)
		}
		return nil
	}

	out, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModCtrl})
	m2 := out.(chatTUI)
	if m2.input.Value() != "" {
		t.Fatalf("Ctrl+Insert must not touch the composer, got %q", m2.input.Value())
	}
	result := clipboardCopyResultFromCmd(t, cmd)
	out, _ = m2.Update(result)
	m3 := out.(chatTUI)
	if m3.copyNoticeText != i18n.M.MouseCopiedHint {
		t.Errorf("completed native copy notice = %q, want %q", m3.copyNoticeText, i18n.M.MouseCopiedHint)
	}
}

// TestCtrlInsertCopiesComposerSelection verifies Ctrl+Insert also copies an
// active selection inside the composer, mirroring the Ctrl+C handling.
func TestCtrlInsertCopiesComposerSelection(t *testing.T) {
	setLocalClipboardSession(t)
	m := newComposerMouseTestTUI(t, 60, 16)
	m.input.SetValue("hello world")
	m.composerSel = composerSelection{active: true, anchor: 0, head: 5, value: m.input.Value()}

	previous := writeNativeClipboardText
	t.Cleanup(func() { writeNativeClipboardText = previous })
	writeNativeClipboardText = func(text string) error {
		if text != "hello" {
			t.Fatalf("native clipboard text = %q, want hello", text)
		}
		return nil
	}

	out, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModCtrl})
	m2 := out.(chatTUI)
	result := clipboardCopyResultFromCmd(t, cmd)
	out, _ = m2.Update(result)
	m3 := out.(chatTUI)
	if m3.copyNoticeText != i18n.M.MouseCopiedHint {
		t.Errorf("completed native copy notice = %q, want %q", m3.copyNoticeText, i18n.M.MouseCopiedHint)
	}
}

// TestCtrlInsertWithoutSelectionIsNoOp verifies Ctrl+Insert with no active
// selection leaves the composer and the session state untouched — unlike
// Ctrl+C, it must never clear input or quit.
func TestCtrlInsertWithoutSelectionIsNoOp(t *testing.T) {
	m := newTestChatTUI()
	m.input.SetValue("draft text")

	out, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModCtrl})
	m2 := out.(chatTUI)
	if cmd != nil {
		t.Fatalf("Ctrl+Insert without a selection should be a no-op, got cmd %T", cmd)
	}
	if got := m2.input.Value(); got != "draft text" {
		t.Fatalf("Ctrl+Insert without a selection changed the composer to %q", got)
	}
	if m2.state != tuiIdle {
		t.Fatalf("Ctrl+Insert without a selection changed state to %v, want idle", m2.state)
	}
}

// TestMousePlainClickReleaseDoesNotCopy verifies that a plain click (no drag,
// empty selection) does not copy an empty string to the clipboard or show the
// copied notice — only clears the zero-width selection, as before.
func TestMousePlainClickReleaseDoesNotCopy(t *testing.T) {
	m := newTestChatTUI()
	m.transcript = []string{"hello world"}
	m.wrappedLines = []string{"hello world"}
	at := selPos{line: 0, col: 3}
	m.sel = selection{active: true, anchor: at, head: at} // empty: anchor == head

	out, _ := m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft})
	m2, ok := out.(chatTUI)
	if !ok {
		t.Fatalf("Update returned %T, want chatTUI", out)
	}

	if m2.sel.active {
		t.Error("a plain click (empty selection) should be cleared on release")
	}
	if m2.copyNoticeText != "" {
		t.Error("a plain click (empty selection) must not arm the copied-to-clipboard notice")
	}
}

// TestCopyNoticeExpires verifies the copied-to-clipboard notice clears itself
// once its own expiry tick fires, and that a stale tick from an earlier copy
// (superseded by a newer one) does not clear the newer notice.
func TestCopyNoticeExpires(t *testing.T) {
	m := newTestChatTUI()
	m.copyNoticeText = i18n.M.MouseCopiedHint
	m.copyNoticeSeq = 2

	// A stale tick from a prior (superseded) copy must not clear the current notice.
	out, _ := m.Update(copyNoticeExpireMsg{seq: 1})
	m2 := out.(chatTUI)
	if m2.copyNoticeText == "" {
		t.Fatal("a stale expiry tick must not clear a newer notice")
	}

	// The current tick clears it.
	out, _ = m2.Update(copyNoticeExpireMsg{seq: 2})
	m3 := out.(chatTUI)
	if m3.copyNoticeText != "" {
		t.Fatal("the matching expiry tick should clear the notice")
	}
}

func TestClipboardCopyFallbackDoesNotClaimNativeSuccess(t *testing.T) {
	m := newTestChatTUI()
	m.copyNoticeSeq = 7

	out, cmd := m.Update(clipboardCopyMsg{
		text:       "selected text",
		err:        errors.New("pbcopy unavailable"),
		statusHint: true,
		seq:        7,
	})
	m = out.(chatTUI)
	if got := m.copyNoticeText; got != i18n.M.ClipboardCopyFallbackHint {
		t.Fatalf("fallback copy notice = %q, want %q", got, i18n.M.ClipboardCopyFallbackHint)
	}
	if cmd == nil {
		t.Fatal("fallback copy should emit an OSC 52 clipboard command")
	}
}

func TestImagePastePendingAppearsInFooter(t *testing.T) {
	ctrl := control.New(control.Options{})
	m := newChatTUI(ctrl, "", make(chan event.Event, 1), 80)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	m = next.(chatTUI)
	m.clipboardImagePending = true
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, i18n.M.ClipboardImagePastingHint) {
		t.Fatalf("pending image paste missing from footer:\n%s", view)
	}
}

// TestToggleMouseCaptureFlipsModeAndClearsGestures proves "/mouse" flips
// mouseCaptureOff, shows the matching on/off notice, and drops any in-flight
// selection/scrollbar drag so a stale gesture can't be found mid-drag once the
// terminal starts intercepting the events that would have finished it.
func TestToggleMouseCaptureFlipsModeAndClearsGestures(t *testing.T) {
	m := newTestChatTUI()
	m.transcript = []string{"hello world"}
	m.wrappedLines = []string{"hello world"}
	m.sel = selection{active: true, anchor: selPos{line: 0, col: 0}, head: selPos{line: 0, col: 5}}
	m.scrollbarDrag = true
	m.autoScroll = 1

	m.toggleMouseCapture()
	if !m.mouseCaptureOff {
		t.Fatal("first toggle should turn mouse capture off")
	}
	if m.sel.active || m.scrollbarDrag || m.autoScroll != 0 {
		t.Fatal("toggling mouse capture should clear any in-flight selection/drag")
	}
	if got := (*m.pendingCommit)[len(*m.pendingCommit)-1]; !strings.Contains(got, i18n.M.MouseCaptureOffHint) {
		t.Fatalf("notice = %q, want it to contain %q", got, i18n.M.MouseCaptureOffHint)
	}

	m.toggleMouseCapture()
	if m.mouseCaptureOff {
		t.Fatal("second toggle should turn mouse capture back on")
	}
	if got := (*m.pendingCommit)[len(*m.pendingCommit)-1]; !strings.Contains(got, i18n.M.MouseCaptureOnHint) {
		t.Fatalf("notice = %q, want it to contain %q", got, i18n.M.MouseCaptureOnHint)
	}
}

// TestViewMouseModeFollowsCapture proves View() requests MouseModeNone (so
// the terminal's native right-click menu and click-drag selection work) while
// mouseCaptureOff is set, and MouseModeCellMotion (in-app selection/scrollbar/
// wheel-scroll) otherwise.
func TestViewMouseModeFollowsCapture(t *testing.T) {
	ctrl := control.New(control.Options{})
	m := newChatTUI(ctrl, "", make(chan event.Event, 1), 60)
	m0, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m = m0.(chatTUI)

	if got := m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Fatalf("MouseMode with capture on = %v, want MouseModeCellMotion", got)
	}

	m.mouseCaptureOff = true
	if got := m.View().MouseMode; got != tea.MouseModeNone {
		t.Fatalf("MouseMode with capture off = %v, want MouseModeNone", got)
	}
	// Status line wraps at this width, so check the unwrapped tag rather than
	// the rendered (possibly line-broken) View() content.
	if got := m.mouseTag(); !strings.Contains(ansi.Strip(got), i18n.M.MouseCaptureTag) {
		t.Fatalf("mouseTag() = %q, want it to contain %q", got, i18n.M.MouseCaptureTag)
	}
}
