package desktop

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestSessionMemoryPromotionCannotExtendExpiry(t *testing.T) {
	start := time.Now()
	expiry := start.Add(5 * time.Minute)
	m := newSessionMemory(start)
	defer m.clear()
	call := func(op, slot string, when time.Time, after time.Duration) (string, bool) {
		t.Helper()
		res, stop := m.handle(sessionRequest{Op: op, Slot: slot, Value: []byte("synthetic"), Expires: when}, start.Add(after))
		return res.Code, stop
	}
	for _, slot := range []string{pending + ".gateway", pending, current + ".gateway", current} {
		if code, stop := call("set", slot, expiry, 0); code != "ok" || stop {
			t.Fatal("staging failed")
		}
	}
	for _, slot := range []string{pending, pending + ".gateway"} {
		if code, stop := call("remove", slot, time.Time{}, 0); code != "ok" || stop {
			t.Fatal("promotion killed current")
		}
	}
	if code, _ := call("set", current+".gateway", expiry, time.Minute); code != "ok" {
		t.Fatal("gateway refresh failed")
	}
	if code, _ := call("set", pending+".gateway", expiry.Add(time.Minute), time.Minute); code != "restart" {
		t.Fatal("a replacement silently extended the helper")
	}
	if _, ok := m.items[pending+".gateway"]; ok || !m.until.Equal(expiry) {
		t.Fatal("failed replacement touched the original grant")
	}
	if code, stop := call("get", current, time.Time{}, 5*time.Minute); code != "missing" || !stop {
		t.Fatal("helper survived expiry")
	}
}

func TestSessionMemoryRejectsAbandonedAndOversizeWrites(t *testing.T) {
	start := time.Now()
	m := newSessionMemory(start)
	defer m.clear()
	for _, req := range []sessionRequest{
		{Op: "set", Slot: pending, Expires: start.Add(sessionTTL + time.Second), Value: []byte("x")},
		{Op: "set", Slot: pending, Expires: start, Value: []byte("x")},
		{Op: "set", Slot: pending, Expires: start.Add(time.Minute), Value: make([]byte, sessionItemLimit+1)},
		{Op: "set", Slot: "unknown", Expires: start.Add(time.Minute), Value: []byte("x")},
	} {
		if res, _ := m.handle(req, start); res.Code != "invalid" || len(m.items) != 0 {
			t.Fatal("unexpected helper mutation")
		}
	}
	m.handle(sessionRequest{Op: "set", Slot: pending + ".gateway", Value: []byte("test"), Expires: start.Add(sessionTTL)}, start)
	if _, stop := m.handle(sessionRequest{Op: "status"}, start.Add(startupLimit)); !stop {
		t.Fatal("abandoned write survived its deadline")
	}
	held := m.items[pending+".gateway"]
	m.clear()
	if len(m.items) > 0 || !bytes.Equal(held, make([]byte, len(held))) {
		t.Fatal("discarded slot not cleared")
	}
}

func TestSessionMemoryProbeDoesNotLeaseOrExtendAProcess(t *testing.T) {
	now := time.Now()
	m := newSessionMemory(now)
	probe := sessionRequest{Op: "probe", Value: []byte("synthetic")}
	if r, stop := m.handle(probe, now); !stop || !bytes.Equal(r.Value, probe.Value) {
		t.Fatal("probe left an empty helper")
	}
	for _, slot := range []string{current + ".gateway", current} {
		m.handle(sessionRequest{Op: "set", Slot: slot, Expires: now.Add(sessionTTL), Value: []byte("value")}, now)
	}
	probe.Replace = true
	if r, stop := m.handle(probe, now.Add(time.Minute)); r.Code != "restart" || stop {
		t.Fatal("replacement not caught before consent")
	}
	probe.Replace = false
	if r, stop := m.handle(probe, now.Add(time.Minute)); r.Code != "ok" || stop || !m.until.Equal(now.Add(sessionTTL)) {
		t.Fatal("probe extended the original grant")
	}
	m.handle(sessionRequest{Op: "remove", Slot: current}, now.Add(time.Minute))
	if _, stop := m.handle(sessionRequest{Op: "remove", Slot: current + ".gateway"}, now.Add(time.Minute)); !stop || len(m.items) != 0 {
		t.Fatal("logout did not stop the helper")
	}
}

func TestSessionSelectionDoesNotResurrectAnOldIdentity(t *testing.T) {
	absent := keyring.ErrNotFound
	failed := errors.New("native read failed")
	for _, tc := range []struct {
		name    string
		desktop bool
		worker  error
		held    bool
		kernel  error
		want    linuxStorage
		failure error
	}{
		{"ordinary desktop", true, absent, false, nil, secretServiceStore, nil},
		{"desktop without keyctl", true, absent, false, noKernel, secretServiceStore, nil},
		{"kernel fallback", false, absent, false, nil, kernelStore, nil},
		{"blocked kernel", false, absent, false, noKernel, processMemoryStore, nil},
		{"live kernel before desktop", true, absent, true, nil, kernelStore, nil},
		{"live worker before desktop", true, nil, false, noKernel, processMemoryStore, nil},
		{"live worker before empty kernel", false, nil, false, nil, processMemoryStore, nil},
		{"worker inaccessible with desktop", true, failed, false, nil, 0, sessionUnreadable},
		{"kernel inaccessible with desktop", true, absent, false, failed, 0, sessionUnreadable},
		{"worker inaccessible with active kernel", false, failed, true, nil, 0, sessionUnreadable},
		{"two active short grants", true, nil, true, nil, 0, sessionConflict},
		{"unreadable kernel and live worker", false, nil, false, failed, 0, sessionUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := selectLinuxStorage(tc.desktop, tc.worker, tc.held, tc.kernel)
			if actual != tc.want || err != tc.failure {
				t.Fatal("ambiguous backend decision", actual, err)
			}
		})
	}
}
