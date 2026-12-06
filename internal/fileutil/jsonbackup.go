package fileutil

import "os"

// BackupCorruptJSONFile preserves unreadable JSON beside itself (best effort)
// before a later write replaces it. Callers pass the same mode the live file
// is written with.
func BackupCorruptJSONFile(path string, data []byte, mode os.FileMode) error {
	_ = os.Remove(path + ".corrupt")
	return os.WriteFile(path+".corrupt", data, mode)
}
