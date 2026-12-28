package install

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Hosted Windows runners can have backup/restore privileges enabled. In
// particular SeRestorePrivilege can grant FILE_ADD_SUBDIRECTORY despite a
// deny ACE. Drop those privileges on a copy of this thread's own identity,
// not the process token. Keep the same restrictions for the recovery retry.
func userWithoutBackupPrivileges(t *testing.T) *windows.Tokenuser {
	t.Helper()
	runtime.LockOSThread()
	if _, err := windows.GetCurrentThreadToken().GetTokenUser(); err != windows.ERROR_NO_TOKEN {
		runtime.UnlockOSThread()
		t.Fatalf("expected a test thread without an impersonation token: %v", err)
	}
	if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
		runtime.UnlockOSThread()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		must(t, windows.RevertToSelf())
		runtime.UnlockOSThread()
	})
	var token windows.Token
	must(t, windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, true, &token))
	defer token.Close()
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
		privilege, err := windows.UTF16PtrFromString(name)
		must(t, err)
		disable := windows.Tokenprivileges{PrivilegeCount: 1} // zero attributes disable the privilege
		must(t, windows.LookupPrivilegeValue(nil, privilege, &disable.Privileges[0].Luid))
		var previous windows.Tokenprivileges
		var size uint32
		must(t, windows.AdjustTokenPrivileges(token, false, &disable, uint32(unsafe.Sizeof(previous)), &previous, &size))
		enabled := previous.PrivilegeCount == 1 && previous.Privileges[0].Attributes&windows.SE_PRIVILEGE_ENABLED != 0
		t.Logf("%s initially enabled: %t", name, enabled)
	}
	user, err := token.GetTokenUser()
	must(t, err)
	return user
}

// The directory read-only attribute is not a write barrier on Windows.
// Deny only file/subdirectory creation to this user on this test directory.
func denyCreation(t *testing.T, dir string) func() {
	t.Helper()
	user := userWithoutBackupPrivileges(t)
	const kind = windows.SE_FILE_OBJECT
	const info = windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetNamedSecurityInfo(dir, kind, info)
	must(t, err)
	if sd == nil {
		t.Fatal("temporary directory has no security descriptor")
	}
	original, _, err := sd.DACL()
	must(t, err)
	if original == nil {
		t.Fatal("temporary directory has no restorable DACL")
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		// On directories these are FILE_ADD_FILE and FILE_ADD_SUBDIRECTORY.
		AccessPermissions: windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA,
		AccessMode:        windows.DENY_ACCESS, Inheritance: windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}, original)
	runtime.KeepAlive(user)
	must(t, err)
	must(t, windows.SetNamedSecurityInfo(dir, kind, info, nil, nil, acl, nil))
	return func() { must(t, windows.SetNamedSecurityInfo(dir, kind, info, nil, nil, original, nil)) }
}
