package topic

// 迁移自根（tl2013 波1，topic legacy 侧车路径族）；分层归属=域服务。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/topicstate"
)

func TitlesPath(workspaceRoot string) string {
	if workspaceRoot == "" {
		return filepath.Join(tabcore.DesktopConfigDir(), "global", tabcore.TopicTitlesFile)
	}
	return filepath.Join(workspaceRoot, ".reasonix", tabcore.TopicTitlesFile)
}

func TitleSourcesPath(workspaceRoot string) string {
	if workspaceRoot == "" {
		return filepath.Join(tabcore.DesktopConfigDir(), "global", tabcore.TopicTitleSourcesFile)
	}
	return filepath.Join(workspaceRoot, ".reasonix", tabcore.TopicTitleSourcesFile)
}

func CreatedAtsPath(workspaceRoot string) string {
	if workspaceRoot == "" {
		return filepath.Join(tabcore.DesktopConfigDir(), "global", tabcore.TopicCreatedAtsFile)
	}
	return filepath.Join(workspaceRoot, ".reasonix", tabcore.TopicCreatedAtsFile)
}

func AutoTitleMetaPath(workspaceRoot string) string {
	if workspaceRoot == "" {
		return filepath.Join(tabcore.DesktopConfigDir(), "global", tabcore.TopicAutoTitlesFile)
	}
	return filepath.Join(workspaceRoot, ".reasonix", tabcore.TopicAutoTitlesFile)
}

func LegacyTopicPaths(workspaceRoot string) [4]string {
	return [4]string{
		TitlesPath(workspaceRoot), TitleSourcesPath(workspaceRoot),
		CreatedAtsPath(workspaceRoot), AutoTitleMetaPath(workspaceRoot),
	}
}

func LegacyTopicFilesExist(workspaceRoot string) bool {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(workspaceRoot, "..") {
		return false
	}
	for _, path := range LegacyTopicPaths(workspaceRoot) {
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(path, "..") {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func TopicScopeKind(workspaceRoot string) string {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "global"
	}
	return "project"
}

func TopicStateErrorType(err error) string {
	if err == nil {
		return "none"
	}
	var future *topicstate.FutureSchemaError
	if errors.As(err, &future) {
		return "future_schema"
	}
	if topicstate.IsCorruptionError(err) {
		return "corruption"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission"
	}
	return "io"
}
