package clipboard

import (
	"errors"
	"log"
	"sync"

	"goclip/internal/config"
	"goclip/internal/macos"
	"goclip/internal/store"
)

// Driver abstracts system pasteboard access so Monitor can be unit-tested headlessly.
type Driver interface {
	ChangeCount() int
	Capture(opts macos.CaptureOptions) (macos.CapturedPayload, macos.CaptureStatus, error)
}

// MacOSDriver delegates directly to internal/macos purego bindings.
type MacOSDriver struct{}

func (MacOSDriver) ChangeCount() int { return macos.ChangeCount() }
func (MacOSDriver) Capture(opts macos.CaptureOptions) (macos.CapturedPayload, macos.CaptureStatus, error) {
	return macos.Capture(opts)
}

// Monitor coordinates clipboard change detection (driven by mygo.Clipboard.OnChanged
// plus SyncNow on panel open), pause/ignore-next toggles, and serialized background writes.
type Monitor struct {
	driver    Driver
	store     *store.Store
	onUpdated func()

	mu         sync.Mutex
	cfg        *config.Config
	lastChange int
	paused     bool
	ignoreNext bool
	closed     bool

	jobs chan macos.CapturedPayload
	wg   sync.WaitGroup
}

// NewMonitor initializes a Monitor with a single serialized persistence worker goroutine.
func NewMonitor(driver Driver, st *store.Store, cfg *config.Config, onUpdated func()) *Monitor {
	if driver == nil {
		driver = MacOSDriver{}
	}
	m := &Monitor{
		driver:     driver,
		store:      st,
		onUpdated:  onUpdated,
		cfg:        cfg.Clone(),
		lastChange: driver.ChangeCount(),
		jobs:       make(chan macos.CapturedPayload, 32),
	}
	m.wg.Add(1)
	go m.worker()
	return m
}

// Close stops accepting new jobs and waits for the persistence worker to finish.
func (m *Monitor) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.jobs)
	m.mu.Unlock()
	m.wg.Wait()
}

// SetConfig updates capture options safely from any goroutine.
func (m *Monitor) SetConfig(cfg *config.Config) {
	m.mu.Lock()
	m.cfg = cfg.Clone()
	m.mu.Unlock()
}

// Paused reports whether clipboard recording is paused.
func (m *Monitor) Paused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.paused
}

// TogglePause toggles recording pause state and returns the new state.
func (m *Monitor) TogglePause() bool {
	m.mu.Lock()
	m.paused = !m.paused
	if !m.paused {
		m.ignoreNext = false
	}
	p := m.paused
	m.mu.Unlock()
	return p
}

// IgnoreNext skips exactly one subsequent external clipboard change.
func (m *Monitor) IgnoreNext() {
	m.mu.Lock()
	m.ignoreNext = true
	m.mu.Unlock()
}

// OnSystemChange is registered directly with mygo.Clipboard.OnChanged.
func (m *Monitor) OnSystemChange() {
	m.SyncNow()
}

// SyncNow checks pasteboard changeCount immediately (used on panel show for 0ms lag).
func (m *Monitor) SyncNow() {
	cc := m.driver.ChangeCount()

	m.mu.Lock()
	if m.closed || cc == m.lastChange {
		m.mu.Unlock()
		return
	}
	m.lastChange = cc

	if m.paused {
		m.mu.Unlock()
		return
	}
	if m.ignoreNext {
		m.ignoreNext = false
		m.mu.Unlock()
		return
	}
	cfg := m.cfg.Clone()
	m.mu.Unlock()

	payload, status, err := m.driver.Capture(macos.CaptureOptions{
		SaveText:               cfg.SaveText,
		SaveImages:             cfg.SaveImages,
		SaveFiles:              cfg.SaveFiles,
		MaxBytes:               cfg.MaxItemBytes,
		IgnoredApps:            cfg.IgnoredApps,
		IgnoredPasteboardTypes: cfg.IgnoredPasteboardTypes,
	})
	if err != nil {
		log.Printf("goclip: clipboard capture error: %v", err)
		return
	}
	if status != macos.StatusOK {
		return
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	select {
	case m.jobs <- payload:
	default:
		log.Printf("goclip: clipboard worker queue full, dropping event")
	}
	m.mu.Unlock()
}

func (m *Monitor) worker() {
	defer m.wg.Done()
	for payload := range m.jobs {
		m.mu.Lock()
		maxHist := m.cfg.MaxHistorySize
		maxBytes := m.cfg.MaxItemBytes
		sortBy := m.cfg.SortBy
		m.mu.Unlock()

		var err error
		switch payload.Kind {
		case macos.CaptureText:
			_, _, err = m.store.UpsertText(store.TextInput{
				Text:          payload.Text,
				SourceAppID:   payload.SourceApp.BundleID,
				SourceAppName: payload.SourceApp.Name,
				SourceAppPath: payload.SourceApp.Path,
				MaxBytes:      maxBytes,
			}, maxHist, sortBy)
		case macos.CaptureImage:
			_, _, err = m.store.UpsertImage(store.ImageInput{
				Data:          payload.ImageData,
				Ext:           payload.ImageExt,
				SourceAppID:   payload.SourceApp.BundleID,
				SourceAppName: payload.SourceApp.Name,
				SourceAppPath: payload.SourceApp.Path,
				MaxBytes:      maxBytes,
			}, maxHist, sortBy)
		case macos.CaptureFiles:
			_, _, err = m.store.UpsertFiles(store.FilesInput{
				Paths:         payload.FilePaths,
				SourceAppID:   payload.SourceApp.BundleID,
				SourceAppName: payload.SourceApp.Name,
				SourceAppPath: payload.SourceApp.Path,
			}, maxHist, sortBy)
		}

		if err != nil {
			if !errors.Is(err, store.ErrTooLarge) {
				log.Printf("goclip: persist %s error: %v", payload.Kind, err)
			}
			continue
		}
		if m.onUpdated != nil {
			m.onUpdated()
		}
	}
}
