package agent

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"reasonix/internal/evidence"
	"reasonix/internal/store"
)

func (a *Agent) persistTodoState(todos []evidence.TodoItem) {
	a.PersistTodoStateAt(a.SessionPath(), todos)
}

// PersistTodoStateAt writes the current canonical list beside a newly-created
// recovery lineage without rebinding the live agent before the controller commits it.
func (a *Agent) PersistTodoStateAt(sessionPath string, todos []evidence.TodoItem) {
	path := store.SessionTodoState(sessionPath)
	if path == "" {
		return
	}
	data, err := json.Marshal(todos)
	if err == nil {
		err = writeTodoState(path, data)
	}
	if err != nil {
		slog.Warn("agent: persist todo state", "err", err)
	}
}

func writeTodoState(path string, data []byte) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".todo-state-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return nil
}

func (a *Agent) restoreTodoState() bool {
	path := store.SessionTodoState(a.SessionPath())
	if path == "" {
		return false
	}
	todos, ok := readTodoState(path)
	if !ok {
		return false
	}
	a.sess.todoMu.Lock()
	a.sess.todoState = todos
	a.sess.todoLifecycle.restoredFromSidecar = true
	a.sess.todoMu.Unlock()
	slog.Info("agent: todo state restored", "source", "sidecar", "items", len(todos))
	return true
}

// TodoStateRestoredFromSidecar reports whether the current session was hydrated
// from a readable canonical todo sidecar. An empty list is valid and still
// takes precedence over older todo snapshots embedded in goal state.
func (a *Agent) TodoStateRestoredFromSidecar() bool {
	a.sess.todoMu.Lock()
	defer a.sess.todoMu.Unlock()
	return a.sess.todoLifecycle.restoredFromSidecar
}

func readTodoState(path string) ([]evidence.TodoItem, bool) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		slog.Warn("agent: read todo state", "err", err)
		return nil, false
	}
	var todos []evidence.TodoItem
	if err := json.Unmarshal(data, &todos); err != nil {
		slog.Warn("agent: parse todo state", "err", err)
		return nil, false
	}
	todos = evidence.NormalizeSerialTodoInput(todos)
	return todos, true
}

func (a *Agent) captureTodoCancelBaseline() {
	a.sess.todoMu.Lock()
	defer a.sess.todoMu.Unlock()
	if a.sess.todoLifecycle.cancelBaselineSet {
		return
	}
	a.sess.todoLifecycle.cancelBaseline = append([]evidence.TodoItem(nil), a.sess.todoState...)
	a.sess.todoLifecycle.cancelBaselineSet = true
}

func (a *Agent) resetTodoCancelBaseline() {
	a.sess.todoMu.Lock()
	a.sess.todoLifecycle.cancelBaseline = nil
	a.sess.todoLifecycle.cancelBaselineSet = false
	a.sess.todoMu.Unlock()
}

// RollbackCancelledTodoWrite restores the list captured immediately before
// the current turn's first successful todo_write.
func (a *Agent) RollbackCancelledTodoWrite() bool {
	// A runner-only controller can be cancelled without a todo executor.
	if a == nil {
		return false
	}
	a.sess.todoMu.Lock()
	if !a.sess.todoLifecycle.cancelBaselineSet {
		a.sess.todoMu.Unlock()
		return false
	}
	todos := append([]evidence.TodoItem(nil), a.sess.todoLifecycle.cancelBaseline...)
	a.sess.todoLifecycle.cancelBaseline = nil
	a.sess.todoLifecycle.cancelBaselineSet = false
	a.sess.todoState = todos
	a.persistTodoState(todos)
	a.sess.todoMu.Unlock()
	slog.Info("agent: todo state rolled back after cancel", "items", len(todos))
	return true
}
