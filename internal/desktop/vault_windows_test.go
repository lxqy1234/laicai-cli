package desktop

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsCredentialManagerFailures(t *testing.T) {
	for _, tc := range []struct{ native, want error }{
		{windows.ERROR_NO_SUCH_LOGON_SESSION, keyringMissing},
		{windows.ERROR_NOT_LOGGED_ON, keyringMissing},
		{windows.ERROR_ACCESS_DENIED, keyringLocked},
		{windows.ERROR_ACCESS_DISABLED_BY_POLICY, keyringLocked},
		{windows.ERROR_TIMEOUT, keyringTimeout},
		{windows.WAIT_TIMEOUT, keyringTimeout},
	} {
		if vaultError(tc.native) != tc.want {
			t.Fatal("unclassified Windows credential error")
		}
	}
	v := scopedVault("laicai.vault-test.windows")
	b, err := v.backend()
	if err != nil || b.temporary || b.byteLimit != 2560 {
		t.Fatal("unexpected Windows storage contract")
	}
}
