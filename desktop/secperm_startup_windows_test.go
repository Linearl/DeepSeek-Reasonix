//go:build windows

package main

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// assertChildInheritsProtectedGrants checks that a file stored inside the
// hardened credential dir now carries exactly the three inherited grants
// (user + SYSTEM + Administrators, full control) — the migration acceptance
// item for class #3.
func assertChildInheritsProtectedGrants(t *testing.T, child string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(child, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo(%s): %v", child, err)
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		t.Fatalf("child DACL missing (err=%v): %s", err, sd.String())
	}
	const fileAllAccess = 0x001F01FF
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		t.Fatalf("open process token: %v", err)
	}
	defer token.Close()
	tu, err := token.GetTokenUser()
	if err != nil {
		t.Fatalf("token user: %v", err)
	}
	userSID := tu.User.Sid.String()
	want := map[string]int{
		userSID:        0, // current user — must be explicitly present
		"S-1-5-18":     0, // SYSTEM
		"S-1-5-32-544": 0, // Administrators
	}
	for i := 0; i < int(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce: %v", err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatalf("child carries a non-allow ACE: %s", sd.String())
		}
		if ace.Header.AceFlags&windows.INHERITED_ACE == 0 {
			t.Fatalf("child ACE is not flagged inherited: %s", sd.String())
		}
		if uint32(ace.Mask)&fileAllAccess != fileAllAccess {
			t.Fatalf("child ACE is not full control: %s", sd.String())
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if _, ok := want[sid]; !ok {
			t.Fatalf("child carries an unexpected grantee %s: %s", sid, sd.String())
		}
		want[sid]++
	}
	for sid, n := range want {
		if n != 1 {
			t.Fatalf("child grantee %s count = %d, want 1: %s", sid, n, sd.String())
		}
	}
}
