package config

import (
	"reasonix/internal/fileutil"
	"reasonix/internal/secperm"
)

// saveCredentialFileReplace is writeCredentialFileLines' atomic-swap step
// with the tl2543 ACL pin attached: the saved credential file lands with the
// temp file's inherited DACL, so every save (and tombstone rewrite) re-applies
// the protected three-grantee redo — os.Chmod's 0600 never tightens a Windows
// ACL. Best effort: the save itself already succeeded, and the hardening layer
// must not become a failure source.
func saveCredentialFileReplace(tmp, path string) error {
	if err := fileutil.ReplaceFile(tmp, path); err != nil {
		return err
	}
	secperm.HardenFileBestEffort(secperm.KindEnvFile, path)
	return nil
}
