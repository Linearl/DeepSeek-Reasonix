//go:build windows

package secperm

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is the FILE_ALL_ACCESS mask (the SDDL "FA" generic mapping
// resolves to this standard+specific combination on file objects).
const fileAllAccess = 0x001F01FF

// Well-known SIDs for the two non-user grantees of the protected DACL.
const (
	systemSID = "S-1-5-18"      // SYSTEM
	adminSID  = "S-1-5-32-544"  // Administrators
)

// status is the on-disk inspection result. ok reports whether the object
// already carries the protected three-grantee contract, so HardenFile can
// skip the rewrite.
type status struct {
	protected bool // DACL protected from inheritance (SE_DACL_PROTECTED)
	exact     bool // exactly the expected grantees, no more, no fewer
	sddl      string
}

func (s status) ok() bool { return s.protected && s.exact }

// harden inspects and, when the object is not already compliant, replaces its
// ACL and re-inspects to confirm the on-disk result (a silent no-op rewrite
// would be a false green).
func harden(path string, dir bool) (changed bool, err error) {
	st, err := inspect(path, dir)
	if err != nil {
		return false, fmt.Errorf("secperm: inspect %s: %w", path, err)
	}
	if st.ok() {
		return false, nil
	}
	if err := setProtectedACL(path, dir); err != nil {
		return false, fmt.Errorf("secperm: set protected ACL on %s: %w", path, err)
	}
	after, err := inspect(path, dir)
	if err != nil {
		return true, fmt.Errorf("secperm: verify %s: %w", path, err)
	}
	if !after.ok() {
		return true, fmt.Errorf("secperm: %s still not compliant after tightening: protected=%v exact=%v sddl=%s",
			path, after.protected, after.exact, after.sddl)
	}
	return true, nil
}

// setProtectedACL replaces the DACL with the protected descriptor: current
// user + SYSTEM + Administrators, full control, inheritable (OICI), inheritance
// disabled (the "P"). For directories SetNamedSecurityInfo propagates the
// inheritable ACEs to existing children, which is how the credential dir's
// already-stored files migrate to the new grants without a manual walk.
//
// Report wording (交付报告口径)：重做方式 = SetNamedSecurityInfo 显式替换保护型
// DACL（当前用户 SID + SYSTEM + Administrators，FILE_ALL_ACCESS，OICI，
// PROTECTED_DACL_SECURITY_INFORMATION），不继承、不合并旧 ACL。
func setProtectedACL(path string, dir bool) error {
	sddl, err := protectedDACLSDDL()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("parse SDDL %q: %w", sddl, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil,
		dacl,
		nil,
	); err != nil {
		return err
	}
	return nil
}

// protectedDACLSDDL builds the SDDL string: three full-control allow ACEs,
// each inheritable (OI CI), inside a protected DACL. The current user's SID is
// explicit — the Administrators grant alone would lock the un-elevated desktop
// process out of its own file (tl2539 §2.5).
func protectedDACLSDDL() (string, error) {
	user, err := currentUserSID()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FA;;;%s)(A;OICI;FA;;;%s)", user, systemSID, adminSID), nil
}

// currentUserSID returns the process token user's SID string.
func currentUserSID() (string, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", fmt.Errorf("open process token: %w", err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("token user: %w", err)
	}
	return user.User.Sid.String(), nil
}

// inspect reads the DACL back and judges it against the contract: protected,
// and exactly three allow ACEs (current user, SYSTEM, Administrators) each
// carrying full access. Directory mode additionally requires the inheritable
// (OI CI) flags on every ACE — without them existing/new children would not
// inherit the grants, which is the whole point of the credential-dir variant.
func inspect(path string, dir bool) (status, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return status{}, err
	}
	if sd == nil {
		return status{}, fmt.Errorf("no security descriptor on %s", path)
	}
	control, _, err := sd.Control()
	if err != nil {
		return status{}, err
	}
	st := status{protected: control&windows.SE_DACL_PROTECTED != 0, sddl: sd.String()}
	user, err := currentUserSID()
	if err != nil {
		return status{}, err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return status{}, err
	}
	if acl == nil {
		return st, nil
	}
	seen := map[string]int{user: 0, systemSID: 0, adminSID: 0}
	count := int(acl.AceCount)
	for i := 0; i < count; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, uint32(i), &ace); err != nil {
			return st, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return st, nil // a deny/audit entry breaks "exactly three allows"
		}
		if dir {
			const inheritable = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
			if ace.Header.AceFlags&inheritable != inheritable {
				return st, nil // directory grants must be inheritable
			}
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		name, ok := seen[sid.String()]
		if !ok {
			return st, nil // an unexpected grantee breaks the exact set
		}
		if uint32(ace.Mask)&fileAllAccess != fileAllAccess {
			return st, nil // a narrow grant would strand the object half-open
		}
		seen[sid.String()] = name + 1
	}
	for _, n := range seen {
		if n != 1 {
			return st, nil // missing grantee or duplicate
		}
	}
	st.exact = true
	return st, nil
}

// ProbeSDDL reports the SDDL form of path's security descriptor and whether
// the DACL is protected from inheritance. Test probe, kept public for the
// homemigrate tests (EnvACLOnDisk forwards here).
func ProbeSDDL(path string) (sddl string, protected bool, err error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", false, err
	}
	if sd == nil {
		return "", false, fmt.Errorf("no security descriptor on %s", path)
	}
	control, _, err := sd.Control()
	if err != nil {
		return "", false, err
	}
	return sd.String(), control&windows.SE_DACL_PROTECTED != 0, nil
}
