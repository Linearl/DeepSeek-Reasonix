package heartbeat

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"strings"
)

type TaskRef struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
}

type TaskDetail struct {
	Task     HeartbeatTask `json:"task"`
	Revision uint64        `json:"revision"`
	ETag     string        `json:"etag"`
	ReadOnly bool          `json:"readOnly"`
}

type TaskUpdate struct {
	Target   TaskRef        `json:"target"`
	Revision uint64         `json:"revision"`
	ETag     string         `json:"etag"`
	Changes  map[string]any `json:"changes"`
}

var (
	errTaskUnavailable = errors.New("heartbeat task unavailable")
	errTaskMissing     = errors.New("heartbeat task missing or replaced")
	errTaskReadOnly    = errors.New("heartbeat task read-only")
	errTaskPatch       = errors.New("invalid heartbeat task changes")
)

func (e *HeartbeatEngine) TaskDetail(ref TaskRef) (TaskDetail, error) {
	if e == nil {
		return TaskDetail{}, errTaskUnavailable
	}
	e.Mu.Lock()
	defer e.Mu.Unlock()
	_, _, detail, err := e.taskSnapshot(ref)
	return detail, err
}

// A sanitized snapshot is fine to inspect. Saving it would silently apply
// repairs to unrelated rows, so only a clean snapshot is editable here.
func (e *HeartbeatEngine) taskSnapshot(ref TaskRef) (ConfigSnapshot, int, TaskDetail, error) {
	if strings.TrimSpace(ref.ID) == "" || ref.CreatedAt <= 0 {
		return ConfigSnapshot{}, -1, TaskDetail{}, errTaskMissing
	}
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		slog.Warn("heartbeat task detail read failed", "task", ref.ID, "err", err)
		return ConfigSnapshot{}, -1, TaskDetail{}, errTaskUnavailable
	}
	idx := -1
	for i, task := range snapshot.Cfg.Tasks {
		if task.ID != ref.ID {
			continue
		}
		if idx >= 0 || task.CreatedAt != ref.CreatedAt {
			return ConfigSnapshot{}, -1, TaskDetail{}, errTaskMissing
		}
		idx = i
	}
	if idx < 0 {
		return ConfigSnapshot{}, -1, TaskDetail{}, errTaskMissing
	}
	info, err := os.Stat(e.ConfigPath())
	if err != nil {
		return ConfigSnapshot{}, -1, TaskDetail{}, errTaskUnavailable
	}
	return snapshot, idx, TaskDetail{
		Task: snapshot.Cfg.Tasks[idx], Revision: snapshot.Cfg.Revision, ETag: snapshot.view().ETag,
		ReadOnly: len(snapshot.sanitizeNotes) != 0 || info.Mode().Perm()&0222 == 0,
	}, nil
}

func (e *HeartbeatEngine) UpdateTask(update TaskUpdate) (TaskDetail, error) {
	if e == nil {
		return TaskDetail{}, errTaskUnavailable
	}
	e.Mu.Lock()
	defer e.Mu.Unlock()
	snapshot, idx, detail, err := e.taskSnapshot(update.Target)
	if err != nil {
		return TaskDetail{}, err
	}
	if detail.ReadOnly {
		return TaskDetail{}, errTaskReadOnly
	}
	if update.Revision != detail.Revision || update.ETag != detail.ETag {
		return TaskDetail{}, ErrHeartbeatConfigConflict
	}
	edited, err := applyTaskChanges(detail.Task, update.Changes)
	if err != nil {
		return TaskDetail{}, err
	}
	if reflect.DeepEqual(edited, detail.Task) {
		return detail, nil
	}
	if err := e.ValidateTopicBindings([]HeartbeatTask{edited}, []HeartbeatTask{detail.Task}); err != nil {
		return TaskDetail{}, err
	}
	tasks := append([]HeartbeatTask(nil), snapshot.Cfg.Tasks...)
	tasks[idx] = edited
	if err := e.writeTasks(tasks, snapshot, true, "conversation-task-edit"); err != nil {
		slog.Warn("heartbeat task detail write failed", "task", update.Target.ID, "err", err)
		if errors.Is(err, ErrHeartbeatConfigConflict) {
			return TaskDetail{}, ErrHeartbeatConfigConflict
		}
		return TaskDetail{}, errTaskUnavailable
	}
	latest, _, saved, err := e.taskSnapshot(update.Target)
	if err != nil {
		return TaskDetail{}, err
	}
	e.RecordConfigSnapshotLocked(latest)
	e.Tasks = latest.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
	if saved.Revision != detail.Revision+1 || !reflect.DeepEqual(saved.Task, tasks[idx]) {
		return TaskDetail{}, ErrHeartbeatConfigConflict
	}
	if detail.Task.GoalMode && !edited.GoalMode && detail.Task.TopicID != "" && e.host != nil && e.host.ClearGoalForTopic != nil {
		e.host.ClearGoalForTopic(detail.Task.TopicID)
	}
	return saved, nil
}

func applyTaskChanges(task HeartbeatTask, changes map[string]any) (HeartbeatTask, error) {
	if len(changes) == 0 {
		return HeartbeatTask{}, errTaskPatch
	}
	for field, value := range changes {
		if value == nil {
			return HeartbeatTask{}, errTaskPatch
		}
		switch field {
		case "enabled":
			if len(changes) != 1 {
				return HeartbeatTask{}, errTaskPatch
			}
		case "title", "prompt", "interval", "approvalMode", "newConversationEachRun", "reuseSession",
			"topicId", "maxRuns", "priority", "notifyChannels", "timeWindowStart", "timeWindowEnd",
			"provider", "model", "goalMode", "goalText":
		default:
			return HeartbeatTask{}, errTaskPatch
		}
	}
	if _, ok := changes["notifyChannels"]; ok {
		task.NotifyChannels = nil
	}
	raw, err := json.Marshal(changes)
	if err != nil || json.Unmarshal(raw, &task) != nil {
		return HeartbeatTask{}, errTaskPatch
	}
	return task, ValidateTaskEdit(task)
}
