package desktop

import "testing"

func TestEnvironmentHintsNeverConfuseSSHWithLoopbackDesktop(t *testing.T) {
	for _, tc := range []struct {
		os          string
		env         map[string]string
		marker      string
		interactive bool
		desktop     bool
		kind        string
	}{
		{"darwin", nil, "", true, true, "desktop"},
		{"darwin", map[string]string{"SSH_TTY": "console"}, "", true, false, "ssh"},
		{"linux", nil, "", true, false, "headless"},
		{"linux", map[string]string{"WAYLAND_DISPLAY": "test"}, "", true, true, "desktop"},
		{"linux", map[string]string{"DISPLAY": ":0"}, "", true, true, "desktop"},
		{"linux", map[string]string{"DISPLAY": ":1", "SSH_CONNECTION": "synthetic"}, "", true, false, "ssh"},
		{"linux", map[string]string{"SSH_CLIENT": "synthetic"}, "/.dockerenv", true, false, "ssh"},
		{"linux", map[string]string{"container": "test"}, "", true, false, "container"},
		{"linux", map[string]string{"KUBERNETES_SERVICE_HOST": "test"}, "", true, false, "container"},
		{"linux", nil, "/.dockerenv", true, false, "container"},
		{"linux", nil, "/run/.containerenv", true, false, "container"},
		{"windows", nil, "", false, false, "headless"},
		{"windows", map[string]string{"SESSIONNAME": "Services"}, "", true, false, "headless"},
		{"windows", map[string]string{"SESSIONNAME": "RDP-Tcp#7"}, "", true, true, "desktop"},
		{"windows", map[string]string{"SSH_CONNECTION": "test"}, "", true, false, "ssh"},
	} {
		getenv := func(k string) string { return tc.env[k] }
		has := desktopAvailable(tc.os, getenv, tc.interactive)
		kind := environmentKind(tc.os, getenv, has, func(k string) bool { return k == tc.marker })
		if has != tc.desktop || kind != tc.kind {
			t.Errorf("%s: expected desktop=%t, kind=%s; got %t, %s", tc.os, tc.desktop, tc.kind, has, kind)
		}
	}
}
