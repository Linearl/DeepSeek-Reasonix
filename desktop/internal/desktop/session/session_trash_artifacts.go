package session

// 迁移自根（tl2011 S2c，trash 工件登记族）；分层归属=域服务。

import (
	"path/filepath"
	"strings"

	"reasonix/internal/store"
)

// SessionTrashArtifact pairs the live source path of one session-owned
// artifact with the name it keeps inside the trash bucket.
// tl2011 S2c：类型与字段导出（main 消费面 session_restore/topic_archive_terminal
// 范围遍历后直读字段；tl2010e「字段全导出」先例）。
type SessionTrashArtifact struct {
	Src  string
	Name string
}

// SessionTrashArtifacts lists every file and directory a session owns, with
// the name each keeps inside the trash entry, so moving a session aside and
// restoring it round-trip the whole set.
//
// tl1442-ext（2026-11-07 用户裁决 A）：清单本体上移 store.SessionTrashSidecars
// 成为唯一事实源（宪法 III）——本函数只做派生：src 对 live 会话路径套清单，
// 桶内名对 key 套同一清单再剥 stem。桶内名与恢复目标路径因此保持既有的解耦
// 语义（key 是原名，sessionPath 可以是改名后的目标），store 布局变更时
// desktop/recovery/merge-promote 三面的行为在同一 commit 内同步变。
func SessionTrashArtifacts(sessionPath, key string) []SessionTrashArtifact {
	// The transcript itself stays the first entry: the trash bucket keeps it
	// under its original name, and restore's discardable-transcript special
	// case keys off src == target.
	artifacts := []SessionTrashArtifact{{Src: sessionPath, Name: key}}
	sessionStem := strings.TrimSuffix(filepath.Base(sessionPath), store.SessionTranscriptSuffix)
	keyStem := strings.TrimSuffix(key, store.SessionTranscriptSuffix)
	for _, src := range store.SessionTrashSidecars(sessionPath) {
		base := filepath.Base(src)
		name := base
		if sessionStem != keyStem && strings.HasPrefix(base, sessionStem) {
			// 改名后的目标：桶内名跟随 key 的 stem（src 与 key 的 stem 在
			// 现网所有调用点一致，这里只做防御性映射）。
			name = keyStem + strings.TrimPrefix(base, sessionStem)
		}
		artifacts = append(artifacts, SessionTrashArtifact{Src: src, Name: name})
	}
	return artifacts
}
