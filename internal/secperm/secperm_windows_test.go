//go:build windows

package secperm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// requireCompliant fails the test unless path currently satisfies the
// protected three-grantee contract. This is the Windows assertion behind the
// tl2543 acceptance item (受保护 + 授权集合精确三条).
func requireCompliant(t *testing.T, path string, dir bool) {
	t.Helper()
	st, err := inspect(path, dir)
	if err != nil {
		t.Fatalf("inspect %s: %v", path, err)
	}
	if !st.protected {
		t.Fatalf("%s DACL is not protected from inheritance: %s", path, st.sddl)
	}
	if !st.exact {
		t.Fatalf("%s grantee set is not exactly user+SYSTEM+Administrators: %s", path, st.sddl)
	}
}

func TestHardenFileSetsProtectedThreeGrantees(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway-token")
	if err := os.WriteFile(path, []byte(fakeToken), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := HardenFile(path)
	if err != nil {
		t.Fatalf("HardenFile: %v", err)
	}
	if !changed {
		t.Fatal("changed = false, want true: a loose 0644 file must be tightened")
	}
	requireCompliant(t, path, false)
	sddl, _, err := ProbeSDDL(path)
	if err != nil {
		t.Fatalf("ProbeSDDL: %v", err)
	}
	if !strings.Contains(sddl, "SY") || !strings.Contains(sddl, "BA") {
		t.Fatalf("SDDL missing SYSTEM or Administrators grant: %s", sddl)
	}
}

func TestHardenFileIdempotentWhenCompliant(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("KEY=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := HardenFile(path); err != nil {
		t.Fatalf("first HardenFile: %v", err)
	}
	changed, err := HardenFile(path)
	if err != nil {
		t.Fatalf("second HardenFile: %v", err)
	}
	if changed {
		t.Fatal("second HardenFile rewrote an already-compliant file (startup check must be read-only for compliant objects)")
	}
	requireCompliant(t, path, false)
}

// 对偶①：去掉当前用户那条 → 断言必须红。The fixture is a protected DACL with
// only SYSTEM+Administrators — exactly the "locked out of our own file" shape
// the tl2539 §2.5 analysis warned about. inspect must reject it, and HardenFile
// must repair it.
func TestMissingUserGrantIsRejectedAndRepaired(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("KEY=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setRawSDDL(t, path, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if st, err := inspect(path, false); err != nil || st.exact {
		t.Fatalf("fixture with the user grant dropped must fail the exact-set assertion (exact=%v err=%v sddl=%s)", st.exact, err, st.sddl)
	}
	changed, err := HardenFile(path)
	if err != nil {
		t.Fatalf("HardenFile repair: %v", err)
	}
	if !changed {
		t.Fatal("HardenFile repair changed = false, want true")
	}
	requireCompliant(t, path, false)
}

// 对偶②：改回继承 → 断言必须红。A fresh file inherits its parent directory's
// DACL (no explicit descriptor at all), which is precisely the pre-fix state
// of every sensitive object in the wild.
func TestInheritedDACLIsRejectedAndRepaired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serve.token")
	if err := os.WriteFile(path, []byte(fakeToken), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := inspect(path, false); err != nil || st.protected {
		t.Fatalf("fresh inherited fixture must fail the protected assertion (protected=%v err=%v)", st.protected, err)
	}
	changed, err := HardenFile(path)
	if err != nil {
		t.Fatalf("HardenFile repair: %v", err)
	}
	if !changed {
		t.Fatal("HardenFile repair changed = false, want true")
	}
	requireCompliant(t, path, false)
}

func TestHardenDirMigratesExistingChildren(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credential")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "sample.env")
	if err := os.WriteFile(child, []byte("KEY=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := inspect(dir, true); err != nil || st.protected {
		t.Fatalf("fixture dir must start inherited/unprotected (protected=%v err=%v)", st.protected, err)
	}
	changed, err := HardenDir(dir)
	if err != nil {
		t.Fatalf("HardenDir: %v", err)
	}
	if !changed {
		t.Fatal("changed = false, want true")
	}
	requireCompliant(t, dir, true)
	// The already-stored file must have been reached by the inheritable-ACE
	// propagation (SetNamedSecurityInfo re-stamps existing children): its
	// effective grantee set is the three grants, inherited.
	assertChildInheritsThreeGrantees(t, child)
	// And a file created after the fact inherits too.
	newChild := filepath.Join(dir, "later.env")
	if err := os.WriteFile(newChild, []byte("KEY=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertChildInheritsThreeGrantees(t, newChild)
}

func assertChildInheritsThreeGrantees(t *testing.T, child string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(child, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo(%s): %v", child, err)
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		t.Fatalf("child DACL missing (err=%v)", err)
	}
	user, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{user: 0, systemSID: 0, adminSID: 0}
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

func TestApplyProtectedFileACLRedoesInheritedObject(t *testing.T) {
	// 迁移口径：继承型旧对象一次重做到收紧态。
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("KEY=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyProtectedFileACL(path); err != nil {
		t.Fatalf("ApplyProtectedFileACL: %v", err)
	}
	requireCompliant(t, path, false)
}

// setRawSDDL installs an arbitrary protected DACL on path — the fixture
// builder for the breaking counterparts (对偶).
func setRawSDDL(t *testing.T, path, daclSDDL string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(daclSDDL)
	if err != nil {
		t.Fatalf("parse fixture SDDL %q: %v", daclSDDL, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(
		path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil,
	); err != nil {
		t.Fatalf("set fixture DACL: %v", err)
	}
}
