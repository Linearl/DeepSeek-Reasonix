package contracts

import (
	"os"

	"reasonix/internal/fileutil"
	"reasonix/internal/fileutil/encoding"
	"reasonix/internal/shellrun"
	"reasonix/internal/tool"
)

func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	return fileutil.AtomicWriteFile(path, data, perm)
}

func AtomicCreateFile(path string, data []byte, perm os.FileMode) error {
	return fileutil.AtomicCreateFile(path, data, perm)
}

func ReadFileUTF8(path string) ([]byte, error) { return encoding.ReadFileUTF8(path) }

func DisplayShellName(execution *tool.ShellExecution) string {
	return shellrun.DisplayName(execution)
}
