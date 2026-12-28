package install

import (
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

// The directory read-only attribute is not a write barrier on Windows.
// Deny only file/subdirectory creation to this user on this test directory.
func denyCreation(t *testing.T, dir string) func() {
	t.Helper()
	const kind = windows.SE_FILE_OBJECT
	const info = windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetNamedSecurityInfo(dir, kind, info)
	must(t, err)
	original, _, err := sd.DACL()
	must(t, err)
	if original == nil {
		t.Fatal("temporary directory has no restorable DACL")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	must(t, err)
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
