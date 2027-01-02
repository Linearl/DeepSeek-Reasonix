package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// resetProjectOrgVersionNoticeStateForTest 清空包级降级闩（WARN 去重表、
// 一次性 notice 闩、notifier 钩子），让每个用例从干净进程面开始，并在
// 退出时再清一次，不把状态泄给后续用例（tl2670）。
func resetProjectOrgVersionNoticeStateForTest(t *testing.T) {
	t.Helper()
	reset := func() {
		projectOrgVersionMu.Lock()
		projectOrgVersionWarned = map[string]bool{}
		projectOrgVersionNoticed = false
		projectOrgVersionNotifier = nil
		projectOrgVersionMu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

func writeProjectOrganizationFileRaw(t *testing.T, b []byte) string {
	t.Helper()
	dir := desktopConfigDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, desktopProjectOrganizationFile)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestTL2670NewerOrganizationVersionKeepsTopicIndexAndFileBytes 是 tl2670 的
// 破坏即红主用例：官方新版写下的 version 2 组织投影在场时，新建 topic 必须
// 照常进侧边栏索引（fail-open），v2 文件字节必须原样保留，WARN 按路径去重，
// 用户 notice 全进程只发一次。把 fail-open 改回拒写（return fmt.Errorf）
// 本用例即红：saveProjectsFile 失败 → registerTopic 失败 → 索引缺行。
func TestTL2670NewerOrganizationVersionKeepsTopicIndexAndFileBytes(t *testing.T) {
	isolateDesktopUserDirs(t)
	resetProjectOrgVersionNoticeStateForTest(t)

	v2Bytes := []byte("{\"version\":2,\"global\":{\"topicOrder\":[\"official-topic\"],\"groups\":[{\"id\":\"official-group\",\"title\":\"Official\",\"topicIds\":[]}]},\"projects\":[]}\n")
	orgPath := writeProjectOrganizationFileRaw(t, v2Bytes)

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	app := NewApp()
	// 覆写 NewApp 注册的默认钩子（ctx 为空时静默吞掉一次性闩），换成计数面；
	// 必须在 NewApp 之后装，否则装配闭包把计数面顶掉。
	noticeCount := 0
	SetProjectOrganizationVersionDegradedNotifier(func() { noticeCount++ })

	meta, err := app.CreateTopic("global", "", "tl2670 fail-open")
	if err != nil {
		t.Fatalf("CreateTopic with newer organization file: %v", err)
	}
	if !topicIndexedInProjectsFile("", meta.ID) {
		t.Fatalf("projects-file index is missing the new topic %q (fail-open broken)", meta.ID)
	}
	if !projectTreeContainsTopic(app.ListProjectTree(), meta.ID) {
		t.Fatalf("sidebar tree has no node for topic %q", meta.ID)
	}

	after, err := os.ReadFile(orgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, v2Bytes) {
		t.Fatalf("organization file was rewritten:\n got %q\nwant %q", after, v2Bytes)
	}
	if _, ok := loadProjectOrganizationFile(); ok {
		t.Fatal("v2 organization file must stay unreadable to the v1 loader")
	}

	// 第二次保存：WARN 与 notice 都不再追加（去重生效）。
	if _, err := app.CreateTopic("global", "", "tl2670 fail-open second"); err != nil {
		t.Fatalf("second CreateTopic: %v", err)
	}
	if warnCount := strings.Count(logBuf.String(), "project organization file version is newer"); warnCount != 1 {
		t.Fatalf("degrade WARN count = %d, want 1 (per-path dedup broken); log=%s", warnCount, logBuf.String())
	}
	if noticeCount != 1 {
		t.Fatalf("degrade notice count = %d, want 1 (process-wide once broken)", noticeCount)
	}
}

// TestTL2670V1OrganizationSidecarStillRewrites 防回归：v1 投影在场时既有
// 读写路径完全不变——保存照常重写 sidecar，新 topic 进 topicOrder，且不触发
// 降级 WARN / notice。
func TestTL2670V1OrganizationSidecarStillRewrites(t *testing.T) {
	isolateDesktopUserDirs(t)
	resetProjectOrgVersionNoticeStateForTest(t)

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	writeProjectOrganizationFileRaw(t, []byte("{\"version\":1,\"global\":{\"topicOrder\":[\"old-topic\"],\"groups\":[]},\"projects\":[]}"))

	app := NewApp()
	meta, err := app.CreateTopic("global", "", "tl2670 v1 regression")
	if err != nil {
		t.Fatalf("CreateTopic with v1 organization file: %v", err)
	}
	if !topicIndexedInProjectsFile("", meta.ID) {
		t.Fatalf("projects-file index is missing the new topic %q", meta.ID)
	}
	organization, ok := loadProjectOrganizationFile()
	if !ok {
		t.Fatal("v1 organization sidecar was not rewritten as v1")
	}
	if !containsDesktopString(organization.Global.TopicOrder, meta.ID) {
		t.Fatalf("organization topicOrder = %v, want the new topic %q", organization.Global.TopicOrder, meta.ID)
	}
	if strings.Contains(logBuf.String(), "project organization file version is newer") {
		t.Fatalf("v1 sidecar must not trigger the degrade WARN; log=%s", logBuf.String())
	}
}
