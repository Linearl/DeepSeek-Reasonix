//go:build windows

package homemigrate

import "reasonix/internal/secperm"

// RedoEnvACL replaces the DACL of the copied .env with a protected descriptor:
// FULL control for the current user, SYSTEM and Administrators, nothing else,
// inheritance disabled (the "P" in the SDDL). This is the ACL-redo half of the
// task-846 credential copy: the file must not silently inherit looser ACEs
// from the destination directory tree, and any stale grantee from the old
// location is dropped wholesale rather than merged.
//
// tl2543 lifted the implementation into internal/secperm (adding the
// Administrators grant and the directory variant) so the same protected-DACL
// contract covers every sensitive object; this forwarding shim keeps the
// migration call sites and their tests untouched.
//
// Report wording (交付报告口径)：重做方式 = SetNamedSecurityInfo 显式替换保护型
// DACL（当前用户 SID + SYSTEM + Administrators，FILE_ALL_ACCESS，OICI，
// PROTECTED_DACL_SECURITY_INFORMATION），不继承、不合并旧 ACL。
func RedoEnvACL(path string) error {
	return secperm.ApplyProtectedFileACL(path)
}

// EnvACLOnDisk is the test probe: it reports the SDDL form of path's security
// descriptor and whether the DACL is protected from inheritance.
func EnvACLOnDisk(path string) (sddl string, protected bool, err error) {
	return secperm.ProbeSDDL(path)
}
