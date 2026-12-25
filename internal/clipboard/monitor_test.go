package clipboard

import (
	"sync"
	"testing"

	"goclip/internal/config"
	"goclip/internal/macos"
	"goclip/internal/store"
)

type fakeDriver struct {
	mu      sync.Mutex
	count   int
	payload macos.CapturedPayload
	status  macos.CaptureStatus
}

func (f *fakeDriver) push(p macos.CapturedPayload, st macos.CaptureStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count++
	f.payload = p
	f.status = st
}

func (f *fakeDriver) ChangeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count
}

func (f *fakeDriver) Capture(macos.CaptureOptions) (macos.CapturedPayload, macos.CaptureStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.payload, f.status, nil
}

func TestMonitorPauseIgnoreNextAndCapture(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	updated := make(chan struct{}, 10)
	drv := &fakeDriver{}
	m := NewMonitor(drv, st, config.Default(), func() {
		updated <- struct{}{}
	})

	// Normal capture.
	drv.push(macos.CapturedPayload{Kind: macos.CaptureText, Text: "first"}, macos.StatusOK)
	m.OnSystemChange()
	<-updated

	// IgnoreNext skips exactly one event.
	m.IgnoreNext()
	drv.push(macos.CapturedPayload{Kind: macos.CaptureText, Text: "secret"}, macos.StatusOK)
	m.SyncNow()

	drv.push(macos.CapturedPayload{Kind: macos.CaptureText, Text: "after-secret"}, macos.StatusOK)
	m.SyncNow()
	<-updated

	// Paused skips until resumed.
	if !m.TogglePause() {
		t.Fatal("expected paused=true")
	}
	drv.push(macos.CapturedPayload{Kind: macos.CaptureText, Text: "while-paused"}, macos.StatusOK)
	m.SyncNow()
	if m.TogglePause() {
		t.Fatal("expected paused=false")
	}

	// Self copy ignored by driver status.
	drv.push(macos.CapturedPayload{Kind: macos.CaptureText, Text: "echo"}, macos.StatusSelfCopy)
	m.SyncNow()

	m.Close()

	items, err := st.List(config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d: %+v", len(items), items)
	}
}
