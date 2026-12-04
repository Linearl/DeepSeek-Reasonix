package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/heartbeat"
)

func TestMergeHeartbeatRunUpdatesKeepsPanelRebind(t *testing.T) {
	isolateDesktopUserDirs(t)

	// ① Bound task re-bound mid-run: disk T2 beats the run's stale T1.
	tasks := []HeartbeatTask{{ID: "a", Title: "t", Prompt: "p", Interval: "1h", Enabled: true, TopicID: "topic_new"}}
	heartbeat.MergeRunUpdates(tasks, map[string]HeartbeatTask{
		"a": {ID: "a", TopicID: "topic_old", LastRunAt: 500, RunHistory: []HeartbeatRun{{At: 500, TopicID: "topic_old"}}},
	}, topicDeletedTombstoned)
	if tasks[0].TopicID != "topic_new" {
		t.Fatalf("panel re-bind rolled back by run write-back: topic=%q", tasks[0].TopicID)
	}
	// Run-state fields still advance: the timestamp and history are the run's.
	if tasks[0].LastRunAt != 500 || len(tasks[0].RunHistory) != 1 {
		t.Fatalf("run state not merged: lastRunAt=%d history=%d", tasks[0].LastRunAt, len(tasks[0].RunHistory))
	}

	// ② First bind (disk empty) still takes the run's topic.
	first := []HeartbeatTask{{ID: "b", Title: "t", Prompt: "p", Interval: "1h", Enabled: true}}
	heartbeat.MergeRunUpdates(first, map[string]HeartbeatTask{
		"b": {ID: "b", TopicID: "topic_first", LastRunAt: 100},
	}, nil)
	if first[0].TopicID != "topic_first" {
		t.Fatalf("first-run bind lost: topic=%q", first[0].TopicID)
	}

	// ③ Fresh-conversation task: the topic advance always wins (unchanged).
	fresh := []HeartbeatTask{{ID: "c", Title: "t", Prompt: "p", Interval: "1h", Enabled: true, NewConversationEachRun: true, TopicID: "topic_prev"}}
	heartbeat.MergeRunUpdates(fresh, map[string]HeartbeatTask{
		"c": {ID: "c", TopicID: "topic_next", LastRunAt: 300},
	}, nil)
	if fresh[0].TopicID != "topic_next" {
		t.Fatalf("fresh-mode topic advance blocked: topic=%q", fresh[0].TopicID)
	}

	// ④ Tombstoned disk binding: the run's recreated topic passes through
	// (tl1363b dead-binding self-heal must survive the new guard).
	tombstoned := "topic_dead_tombstoned"
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.DeletedTopics = prependUniqueString(f.DeletedTopics, tombstoned)
		return true, nil
	}); err != nil {
		t.Fatalf("seed tombstone: %v", err)
	}
	dead := []HeartbeatTask{{ID: "d", Title: "t", Prompt: "p", Interval: "1h", Enabled: true, TopicID: tombstoned}}
	heartbeat.MergeRunUpdates(dead, map[string]HeartbeatTask{
		"d": {ID: "d", TopicID: "topic_recreated", LastRunAt: 200},
	}, topicDeletedTombstoned)
	if dead[0].TopicID != "topic_recreated" {
		t.Fatalf("dead-binding recreation blocked by re-bind guard: topic=%q", dead[0].TopicID)
	}
}
