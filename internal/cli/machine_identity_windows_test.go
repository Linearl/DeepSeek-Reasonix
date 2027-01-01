//go:build windows

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"golang.org/x/sys/windows"

	"reasonix/internal/contracts"
)

func openExclusiveMachineIdentityKey(t *testing.T, path string) windows.Handle {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Unlike os.OpenFile, a zero share mode blocks even a read-only open.
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestMachineIdentityKeyWaitsForConcurrentWriter(t *testing.T) {
	want := installMachineTestIdentity(t)
	path := filepath.Join(os.Getenv("REASONIX_HOME"), machineIdentityKeyFile)
	synctest.Test(t, func(t *testing.T) {
		unlock, err := contracts.AcquireFileLock(t.Context(), path+".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		h := openExclusiveMachineIdentityKey(t, path)

		var got []byte
		var readErr error
		go func() { got, readErr = loadMachineIdentityKey() }()
		// Keep the handle exclusive until the first read has failed and the reader waits on the lock.
		synctest.Wait()
		err = windows.CloseHandle(h)
		unlock()
		synctest.Wait()
		if err != nil {
			t.Fatal(err)
		}
		if readErr != nil {
			t.Fatalf("load machine identity key during initialization: %v", readErr)
		}
		if !bytes.Equal(got, want) {
			t.Fatal("reader did not reuse the writer's identity key")
		}
	})
}

func TestMachineIdentityKeyRejectsPersistentSharingViolation(t *testing.T) {
	want := installMachineTestIdentity(t)
	path := filepath.Join(os.Getenv("REASONIX_HOME"), machineIdentityKeyFile)
	h := openExclusiveMachineIdentityKey(t, path)
	got, readErr := loadMachineIdentityKey()
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if got != nil || !errors.Is(readErr, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("expected sharing violation without a key, got err=%v", readErr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, want) {
		t.Fatal("identity key changed while inaccessible")
	}
}

func TestMachineIdentityKeyBusyErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		busy bool
	}{
		{windows.ERROR_SHARING_VIOLATION, true},
		{windows.ERROR_USER_MAPPED_FILE, true},
		{windows.ERROR_ACCESS_DENIED, false},
		{os.ErrPermission, false},
	} {
		err := &os.PathError{Op: "open", Path: machineIdentityKeyFile, Err: tc.err}
		if got := isMachineIdentityKeyBusy(err); got != tc.busy {
			t.Errorf("isMachineIdentityKeyBusy(%v) = %v, want %v", err, got, tc.busy)
		}
	}
}

func TestMachineIdentityKeyDoesNotCreateWithoutLock(t *testing.T) {
	root := t.TempDir()
	t.Setenv("REASONIX_HOME", root)
	t.Setenv("REASONIX_STATE_HOME", "")
	path := filepath.Join(root, machineIdentityKeyFile)
	// An existing directory prevents creation of the lock file, including
	// for an elevated test process. Never proceed to the atomic key write.
	if err := os.Mkdir(path+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	if key, err := loadMachineIdentityKey(); err == nil || key != nil {
		t.Fatalf("key returned despite failed lock acquisition: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected key after failed lock acquisition: %v", err)
	}
}
