package topic

// 随迁自根（tl2013 波1，纯域测试）；分层归属=域服务包内测试。

import (
	"reasonix/desktop/internal/desktop/tabcore"
	"context"
	"errors"
	"testing"
)

func TestTopicMutationBudgetStartsAfterStorePreparation(t *testing.T) {
	isolateTopicTestDirs(t)
	manager := NewTopicStateManager()
	t.Cleanup(manager.Close)
	root := t.TempDir()
	var operation context.Context
	manager.operationContext = func() (context.Context, context.CancelFunc) {
		// Simulate a cold-open phase consuming the pre-existing deadline. A
		// budget created before the store is prepared must already be expired.
		ctx, cancel := context.WithCancel(context.Background())
		operation = ctx
		if manager.scope(root).store == nil {
			cancel()
		}
		return ctx, cancel
	}
	if err := manager.SetTitle(root, "topic-budget", "Prepared first", tabcore.TopicTitleSourceManual); err != nil {
		t.Fatalf("title mutation received a pre-preparation deadline: %v", err)
	}
	if operation == nil || !errors.Is(operation.Err(), context.Canceled) {
		t.Fatal("completed mutation did not release its context")
	}
	snapshot, err := manager.Snapshot(root)
	if err != nil || snapshot.Records["topic-budget"].Title != "Prepared first" {
		t.Fatalf("title was not committed: %+v, %v", snapshot, err)
	}
}

func TestTopicMutationStillHonorsExpiredOperationBudget(t *testing.T) {
	isolateTopicTestDirs(t)
	manager := NewTopicStateManager()
	t.Cleanup(manager.Close)
	manager.operationContext = func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx, cancel
	}
	root := t.TempDir()
	err := manager.SetTitle(root, "cancelled", "must not commit", tabcore.TopicTitleSourceManual)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expired mutation budget was ignored: %v", err)
	}
	snapshot, err := manager.Snapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := snapshot.Records["cancelled"]; exists {
		t.Fatal("cancelled mutation committed a title")
	}
}
