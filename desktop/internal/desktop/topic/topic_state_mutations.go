package topic

// 迁移自根（tl2013 波1，topic 状态写族：建题/自动标题/来源标记）；分层归属=域服务。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/topicstate"
)

func (m *TopicStateManager) CreateTopic(workspaceRoot, topicID, title, source string, createdAt int64) error {
	topicID, title, source = strings.TrimSpace(topicID), strings.TrimSpace(title), strings.TrimSpace(source)
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Update(ctx, topicID, func(record *topicstate.Record) {
			applyTopicTitle(record, title, source)
			record.CreatedAtMS = createdAt
		})
	}, func() error {
		if err := SetLegacyTopicTitle(workspaceRoot, topicID, title, source); err != nil {
			return err
		}
		return SetLegacyTopicCreatedAt(workspaceRoot, topicID, createdAt)
	})
}

func (m *TopicStateManager) ApplyAutoTitle(workspaceRoot, topicID, title string, value tabcore.TopicAutoTitleMeta) (bool, error) {
	topicID, title = strings.TrimSpace(topicID), strings.TrimSpace(title)
	applied := false
	err := m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Update(ctx, topicID, func(record *topicstate.Record) {
			if record.TitleSource != tabcore.TopicTitleSourceAuto {
				return
			}
			applyTopicTitle(record, title, tabcore.TopicTitleSourceAuto)
			record.AutoMeta = mergeKnownAutoMeta(record.AutoMeta, value)
			applied = true
		})
	}, func() error {
		sources, err := LoadLegacyStringMap(TitleSourcesPath(workspaceRoot))
		if err != nil {
			return err
		}
		if sources[topicID] != tabcore.TopicTitleSourceAuto {
			return nil
		}
		if err := SetLegacyTopicTitle(workspaceRoot, topicID, title, tabcore.TopicTitleSourceAuto); err != nil {
			return err
		}
		if err := SetLegacyTopicAutoMeta(workspaceRoot, topicID, &value); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}

// markTopicOrigin stamps where a topic came from. Automatic grouping (task 17)
// reads this rather than inferring from the title, which the user may rename at
// any time. Unknown keys in an existing blob are preserved.
func (m *TopicStateManager) MarkTopicOrigin(workspaceRoot, topicID, origin, taskID string) error {
	topicID, origin, taskID = strings.TrimSpace(topicID), strings.TrimSpace(origin), strings.TrimSpace(taskID)
	if topicID == "" || origin == "" {
		return nil
	}
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Update(ctx, topicID, func(record *topicstate.Record) {
			record.AutoMeta = mergeTopicOrigin(record.AutoMeta, origin, taskID)
		})
	}, nil)
}

func mergeTopicOrigin(raw json.RawMessage, origin, taskID string) json.RawMessage {
	meta := map[string]json.RawMessage{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &meta)
	}
	encodedOrigin, err := json.Marshal(origin)
	if err != nil {
		return raw
	}
	meta["origin"] = encodedOrigin
	if taskID != "" {
		if encodedTask, err := json.Marshal(taskID); err == nil {
			meta["taskId"] = encodedTask
		}
	}
	merged, err := json.Marshal(meta)
	if err != nil {
		return raw
	}
	return merged
}

func applyTopicTitle(record *topicstate.Record, title, source string) {
	record.Title = title
	if title == "" || source == "" {
		record.TitleSource = ""
	} else {
		record.TitleSource = source
	}
	if source == tabcore.TopicTitleSourceManual || (source == tabcore.TopicTitleSourceAuto && callIsDefaultTopicTitle(title)) {
		record.AutoMeta = nil
	}
}

func logTopicStateReadFallback(workspaceRoot string, stateErr, legacyErr error, legacyExists bool) {
	attrs := []any{"scope", TopicScopeKind(workspaceRoot), "error_type", TopicStateErrorType(stateErr), "legacy_available", legacyExists}
	if legacyErr != nil {
		attrs = append(attrs, "legacy_error_type", TopicStateErrorType(legacyErr))
	}
	slog.Warn("desktop: topic state read fallback", attrs...)
}

func TopicStateReadable(workspaceRoot string) error {
	if _, err := DesktopTopicState.Snapshot(workspaceRoot); err != nil {
		legacy, legacyErr := ReadLegacyTopicSnapshot(workspaceRoot)
		if legacyErr == nil && legacy.exists {
			return nil
		}
		logTopicStateReadFallback(workspaceRoot, err, legacyErr, legacy.exists)
		var future *topicstate.FutureSchemaError
		if errors.As(err, &future) {
			return errors.New("topic metadata was written by a newer Reasonix version; upgrade Reasonix to open it safely")
		}
		return fmt.Errorf("topic metadata is unavailable (%s); retry or check the Reasonix state directory permissions", TopicStateErrorType(err))
	}
	return nil
}

func mergeLegacyAutoMeta(existing, legacy json.RawMessage) json.RawMessage {
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(existing, &fields)
	legacyFields := map[string]json.RawMessage{}
	if json.Unmarshal(legacy, &legacyFields) != nil {
		return append(json.RawMessage(nil), existing...)
	}
	for _, key := range []string{"stage", "userTurns", "basisHash", "updatedAt"} {
		delete(fields, key)
	}
	maps.Copy(fields, legacyFields)
	data, _ := json.Marshal(fields)
	return data
}

func mergeLegacyMissingTitleIndex(workspaceRoot string, titles, sources map[string]string) error {
	currentTitles, err := LoadLegacyStringMap(TitlesPath(workspaceRoot))
	if err != nil {
		return err
	}
	currentSources, err := LoadLegacyStringMap(TitleSourcesPath(workspaceRoot))
	if err != nil {
		return err
	}
	deleted := deletedTopicSet()
	for id := range deleted {
		delete(currentTitles, id)
		delete(currentSources, id)
	}
	for id, title := range titles {
		if deleted[id] || strings.TrimSpace(currentTitles[id]) != "" {
			continue
		}
		currentTitles[id] = title
	}
	for id, source := range sources {
		if deleted[id] || strings.TrimSpace(currentSources[id]) != "" {
			continue
		}
		currentSources[id] = source
	}
	if err := WriteLegacyStringMap(workspaceRoot, TitlesPath(workspaceRoot), currentTitles); err != nil {
		return err
	}
	return WriteLegacyStringMap(workspaceRoot, TitleSourcesPath(workspaceRoot), currentSources)
}
