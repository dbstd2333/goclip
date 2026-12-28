package uiapp

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"goclip/internal/config"
	"goclip/internal/model"
	"goclip/internal/search"
	"goclip/internal/store"
)

func makePNGBytes(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestApp(t *testing.T) (*App, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Default()
	cfg.AutoPreview = true
	cfg.PreviewDelayMs = 800
	a := New(dir, st, cfg)
	a.hooks.OpenAtLogin = func() bool { return false }
	a.hooks.SetOpenAtLogin = func(bool) error { return nil }
	a.hooks.RegisterHotkey = func(string) error { return nil }
	a.hooks.UnregisterHotkey = func(string) {}
	return a, st
}

func TestMainPanelKeyboardFilterPastePinDeleteAndTimers(t *testing.T) {
	a, st := newTestApp(t)

	var pasted []string
	var copied []string
	previewShownCount := 0
	hiddenCount := 0

	a.hooks.WriteText = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	a.hooks.WriteImage = func([]byte, string) error { return nil }
	a.hooks.WriteFiles = func([]string) error { return nil }
	a.hooks.CheckAccessibility = func() bool { return true }
	a.hooks.SimulatePaste = func() error {
		if len(copied) > 0 {
			pasted = append(pasted, copied[len(copied)-1])
		}
		return nil
	}
	a.hooks.ShowPreview = func() { previewShownCount++ }
	a.hooks.HidePreview = func() {}
	a.hooks.HidePanels = func() { hiddenCount++ }

	// Seed text, image, files items.
	now := time.Now()
	_, _, err := st.UpsertText(store.TextInput{Text: "alpha-snippet", LastCopiedAt: now.Add(-3 * time.Minute)}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.UpsertText(store.TextInput{Text: "#3B82F6", LastCopiedAt: now.Add(-2 * time.Minute)}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	imgBytes := makePNGBytes(t, 200, 100, color.NRGBA{R: 255, G: 87, B: 51, A: 255})
	_, _, err = st.UpsertImage(store.ImageInput{Data: imgBytes, Ext: "png", SourceAppName: "Preview", LastCopiedAt: now.Add(-1 * time.Minute)}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.UpsertFiles(store.FilesInput{Paths: []string{"/tmp/report.pdf"}, LastCopiedAt: now}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}

	a.reloadItemsSync()

	tt := ui.NewTester(a.mainView, mainWidth, mainHeight)
	defer tt.Close()

	if !tt.HasText("alpha-snippet") || !tt.HasText("report.pdf") || !tt.HasText("200×100") {
		t.Fatalf("expected seeded items visible, got texts=%q", tt.Texts())
	}

	if err := tt.Focus("搜索剪贴板历史"); err != nil {
		t.Fatal(err)
	}

	// Tab cycles filter tabs: All -> Text -> Image -> Files -> All.
	tt.Key(0, ui.KeyTab)
	if a.activeTab.Peek() != model.FilterText {
		t.Fatalf("Tab expected FilterText, got %v", a.activeTab.Peek())
	}
	tt.Key(0, ui.KeyTab)
	if a.activeTab.Peek() != model.FilterImage {
		t.Fatalf("2nd Tab expected FilterImage, got %v", a.activeTab.Peek())
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if a.activeTab.Peek() != model.FilterText {
		t.Fatalf("Shift+Tab expected FilterText, got %v", a.activeTab.Peek())
	}

	// Empty query: Left/Right switch tabs directly.
	tt.Key(0, ui.KeyLeft)
	if a.activeTab.Peek() != model.FilterAll {
		t.Fatalf("Left with empty query expected FilterAll, got %v", a.activeTab.Peek())
	}
	tt.Key(0, ui.KeyRight)
	if a.activeTab.Peek() != model.FilterText {
		t.Fatalf("Right with empty query expected FilterText, got %v", a.activeTab.Peek())
	}

	// Non-empty query: Tab still cycles filter tabs, while Left/Right keep caret movement.
	tt.Type("alpha")
	tt.Frame()
	if a.activeTab.Peek() != model.FilterText {
		t.Fatalf("typing should keep FilterText, got %v", a.activeTab.Peek())
	}
	tt.Key(0, ui.KeyLeft)
	if a.activeTab.Peek() != model.FilterText {
		t.Fatalf("Left with non-empty query must NOT switch tab, got %v", a.activeTab.Peek())
	}
	tt.Key(0, ui.KeyTab)
	if a.activeTab.Peek() != model.FilterImage {
		t.Fatalf("Tab with non-empty query MUST cycle tab, got %v", a.activeTab.Peek())
	}

	// Clear query and go back to All.
	tt.Key(0, ui.KeyEscape) // clears query
	if a.query.Peek() != "" {
		t.Fatalf("Escape should clear query, got %q", a.query.Peek())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyLeft)
	if a.activeTab.Peek() != model.FilterAll {
		t.Fatalf("expected back at FilterAll, got %v", a.activeTab.Peek())
	}

	// Up from row 0 moves focus onto filter bar; Right switches tab; Down returns to row 0.
	tt.Key(0, ui.KeyUp)
	if a.focusArea.Peek() != FocusFilterBar {
		t.Fatalf("Up from row 0 should focus filter bar, got %v", a.focusArea.Peek())
	}
	tt.Key(0, ui.KeyRight)
	if a.activeTab.Peek() != model.FilterText {
		t.Fatalf("Right on filter bar should switch to FilterText, got %v", a.activeTab.Peek())
	}
	tt.Key(0, ui.KeyDown)
	if a.focusArea.Peek() != FocusSearchList {
		t.Fatalf("Down from filter bar should return to list, got %v", a.focusArea.Peek())
	}

	// Auto-preview timer fires after 800ms.
	tt.Advance(850 * time.Millisecond)
	if previewShownCount == 0 {
		t.Fatalf("expected auto-preview triggered after 850ms")
	}

	// Alt+Enter = copy only (no paste simulation).
	beforePasted := len(pasted)
	tt.Key(ui.Alt, ui.KeyEnter)
	if len(copied) == 0 {
		t.Fatalf("Alt+Enter should copy")
	}
	if len(pasted) != beforePasted {
		t.Fatalf("Alt+Enter should NOT simulate paste (pasted=%v)", pasted)
	}

	// Hide triggers 5s eviction timer.
	if a.cache.ThumbCount() == 0 {
		// Switch to All so image thumbnail is rendered.
		a.activeTab.Set(model.FilterAll)
		tt.Frame()
	}
	a.hideMain()
	tt.Advance(5500 * time.Millisecond)
	if a.cache.ThumbCount() != 0 || a.cache.HasPreview() {
		t.Fatalf("expected transient cache evicted after 5s hide: thumbs=%d preview=%v", a.cache.ThumbCount(), a.cache.HasPreview())
	}

	// Alt+P pins selected text item; Alt+Backspace deletes it.
	a.activeTab.Set(model.FilterText)
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyP)
	it, ok := a.selectedItem()
	if !ok || !it.IsPinned() {
		t.Fatalf("expected selected item pinned after Alt+P, got %+v", it)
	}
	beforeCount := len(a.items.Peek())
	tt.Key(ui.Alt, ui.KeyBackspace)
	if len(a.items.Peek()) != beforeCount-1 {
		t.Fatalf("expected item deleted after Alt+Backspace: %d -> %d", beforeCount, len(a.items.Peek()))
	}

	// Verify Enter triggers default auto-paste (uses goroutine with 45ms delay in prod; test hook synchronously).
	calledPaste := make(chan struct{}, 1)
	a.hooks.SimulatePaste = func() error {
		calledPaste <- struct{}{}
		return nil
	}
	tt.Key(0, ui.KeyEnter)
	select {
	case <-calledPaste:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected Enter to trigger auto-paste")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}

func TestClickAndAltClickFireExactlyOnce(t *testing.T) {
	a, st := newTestApp(t)
	var copiedCount, pastedCount int
	pasteDone := make(chan struct{}, 4)

	a.hooks.WriteText = func(string) error {
		copiedCount++
		return nil
	}
	a.hooks.CheckAccessibility = func() bool { return true }
	a.hooks.SimulatePaste = func() error {
		pastedCount++
		pasteDone <- struct{}{}
		return nil
	}
	a.hooks.HidePanels = func() {}
	a.hooks.HidePreview = func() {}

	_, _, err := st.UpsertText(store.TextInput{Text: "click-target"}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	a.reloadItemsSync()

	tt := ui.NewTester(a.mainView, mainWidth, mainHeight)
	defer tt.Close()

	// Normal single click -> copy + paste exactly once.
	r, ok := tt.Find("click-target")
	if !ok {
		t.Fatalf("could not find row text click-target in %q", tt.Texts())
	}
	tt.ClickAt(r.Center())
	select {
	case <-pasteDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected single click to simulate paste")
	}
	// Give any spurious duplicate goroutine a moment to show up if it existed.
	time.Sleep(80 * time.Millisecond)
	if copiedCount != 1 || pastedCount != 1 {
		t.Fatalf("single click expected copy=1 paste=1, got copy=%d paste=%d", copiedCount, pastedCount)
	}

	// Alt+Click -> copy only, no paste, exactly once.
	tt.HoldModifiers(ui.Alt)
	tt.ClickAt(r.Center())
	tt.HoldModifiers(0)
	time.Sleep(80 * time.Millisecond)
	if copiedCount != 2 || pastedCount != 1 {
		t.Fatalf("Alt+Click expected copy=2 paste=1, got copy=%d paste=%d", copiedCount, pastedCount)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}

func TestPreviewViewReactive(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.previewView, previewWidth, previewHeight)
	defer tt.Close()

	if !tt.HasText("选择条目以预览") {
		t.Fatalf("expected empty preview placeholder, got %q", tt.Texts())
	}

	// Text item with hex color.
	a.previewItem.Set(model.Item{
		ID:            1,
		Kind:          model.KindText,
		Title:         "#3B82F6",
		InlineText:    "#3B82F6",
		HexColor:      "#3B82F6",
		SourceAppName: "Figma",
		CopyCount:     3,
		FirstCopiedAt: time.Now(),
		LastCopiedAt:  time.Now(),
	})
	a.previewText.Set("#3B82F6")
	tt.Frame()
	if !tt.HasText("RGB(59, 130, 246)") {
		t.Fatalf("expected RGB breakdown for hex color, got %q", tt.Texts())
	}

	// Switch to second text item with different hex color.
	a.previewItem.Set(model.Item{
		ID:            2,
		Kind:          model.KindText,
		Title:         "#10B981",
		InlineText:    "#10B981",
		HexColor:      "#10B981",
		SourceAppName: "Ghostty",
		CopyCount:     1,
	})
	a.previewText.Set("#10B981")
	tt.Frame()
	if !tt.HasText("RGB(16, 185, 129)") {
		t.Fatalf("expected updated RGB breakdown, got %q", tt.Texts())
	}

	// Image item: loading -> async bitmap arrives.
	a.previewItem.Set(model.Item{
		ID:       3,
		Kind:     model.KindImage,
		Width:    200,
		Height:   100,
		BlobExt:  "png",
		BlobSize: 4096,
	})
	a.previewBitmap.Set(nil)
	tt.Frame()
	if !tt.HasText("正在加载图片…") {
		t.Fatalf("expected image loading placeholder, got %q", tt.Texts())
	}
	bmp, err := ui.DecodeBitmapScaled(makePNGBytes(t, 64, 32, color.NRGBA{R: 10, G: 20, B: 30, A: 255}), 128)
	if err != nil {
		t.Fatal(err)
	}
	a.previewBitmap.Set(bmp)
	tt.Frame()
	if tt.HasText("正在加载图片…") {
		t.Fatalf("expected loading placeholder replaced once bitmap arrived")
	}

	// Files item: switch between two file lists.
	a.previewItem.Set(model.Item{
		ID:        4,
		Kind:      model.KindFiles,
		FilePaths: []string{"/nonexistent/first.pdf"},
	})
	tt.Frame()
	if !tt.HasText("first.pdf") || !tt.HasText("已失效") {
		t.Fatalf("expected first.pdf missing badge, got %q", tt.Texts())
	}
	a.previewItem.Set(model.Item{
		ID:        5,
		Kind:      model.KindFiles,
		FilePaths: []string{"/nonexistent/second.txt"},
	})
	tt.Frame()
	if !tt.HasText("second.txt") || tt.HasText("first.pdf") {
		t.Fatalf("expected files list updated to second.txt, got %q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("preview untracked signal reads: %v", u)
	}
}

func TestSettingsViewAllTabsAndIgnore(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.settingsView, settingsWidth, settingsHeight)
	defer tt.Close()

	// General tab.
	if !tt.HasText("启动与全局快捷键") || !tt.HasText("辅助功能权限") {
		t.Fatalf("expected general tab content, got %q", tt.Texts())
	}

	// Storage & Migration tab.
	if err := tt.Click("存储与迁移"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("磁盘占用统计") || !tt.HasText("从 Maccy 一键迁移") {
		t.Fatalf("expected storage tab content, got %q", tt.Texts())
	}

	// Appearance tab.
	if err := tt.Click("外观"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("主题与窗口位置") || !tt.HasText("侧滑预览与列表细节") {
		t.Fatalf("expected appearance tab content, got %q", tt.Texts())
	}

	// Ignore tab: add and remove an app reactively.
	if err := tt.Click("忽略"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("尚未添加忽略应用") {
		t.Fatalf("expected empty ignored apps hint, got %q", tt.Texts())
	}
	if err := tt.Focus("忽略应用 Bundle ID"); err != nil {
		t.Fatal(err)
	}
	tt.Type("com.1password.1password")
	// First "添加" button is for IgnoredApps.
	r, ok := tt.Find("添加")
	if !ok {
		t.Fatalf("could not find 添加 button in %q", tt.Texts())
	}
	tt.ClickAt(r.Center())
	tt.Frame()
	if !tt.HasText("com.1password.1password") || tt.HasText("尚未添加忽略应用") {
		t.Fatalf("expected ignored app added, got %q", tt.Texts())
	}
	rm, ok := tt.Find("移除")
	if !ok {
		t.Fatalf("could not find 移除 button in %q", tt.Texts())
	}
	tt.ClickAt(rm.Center())
	tt.Frame()
	if tt.HasText("com.1password.1password") || !tt.HasText("尚未添加忽略应用") {
		t.Fatalf("expected ignored app removed, got %q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("settings untracked signal reads: %v", u)
	}
}

func TestHotkeyRecorderArrowsAndModifiers(t *testing.T) {
	a, _ := newTestApp(t)
	a.activeHotkey = config.DefaultHotkey

	var registered, unregistered []string
	a.hooks.RegisterHotkey = func(acc string) error {
		registered = append(registered, acc)
		return nil
	}
	a.hooks.UnregisterHotkey = func(acc string) {
		unregistered = append(unregistered, acc)
	}

	tt := ui.NewTester(a.settingsView, settingsWidth, settingsHeight)
	defer tt.Close()

	// Enter recording -> suspends existing global hotkey.
	if err := tt.Click("全局快捷键"); err != nil {
		t.Fatal(err)
	}
	if len(unregistered) == 0 || unregistered[0] != config.DefaultHotkey {
		t.Fatalf("expected %s suspended while recording, got unregistered=%v", config.DefaultHotkey, unregistered)
	}

	// Press Cmd+Alt+Down arrow.
	tt.Key(ui.Cmd|ui.Alt, ui.KeyDown)
	wantDown := ui.KeyShortcut{Mods: ui.Cmd | ui.Alt, Key: ui.KeyDown}
	if !tt.HasText(wantDown.String()) {
		t.Fatalf("expected recorder showing %q, got texts=%q", wantDown.String(), tt.Texts())
	}
	if a.cfgSig.Peek().Hotkey != "Super+Alt+Down" {
		t.Fatalf("expected saved hotkey Super+Alt+Down, got %q", a.cfgSig.Peek().Hotkey)
	}
	if len(registered) == 0 || registered[len(registered)-1] != "Super+Alt+Down" {
		t.Fatalf("expected Super+Alt+Down registered, got %v", registered)
	}

	// Record Cmd+Shift+Left arrow.
	if err := tt.Click("全局快捷键"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyLeft)
	if a.cfgSig.Peek().Hotkey != "Super+Shift+Left" {
		t.Fatalf("expected saved hotkey Super+Shift+Left, got %q", a.cfgSig.Peek().Hotkey)
	}
	if registered[len(registered)-1] != "Super+Shift+Left" {
		t.Fatalf("expected Super+Shift+Left registered, got %v", registered)
	}

	// Reset to default.
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	if a.cfgSig.Peek().Hotkey != config.DefaultHotkey {
		t.Fatalf("expected reset to %q, got %q", config.DefaultHotkey, a.cfgSig.Peek().Hotkey)
	}
	if registered[len(registered)-1] != config.DefaultHotkey {
		t.Fatalf("expected %q re-registered, got %v", config.DefaultHotkey, registered)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("hotkey recorder untracked signal reads: %v", u)
	}
}

func TestMemoryAndPerfSLA(t *testing.T) {
	a, st := newTestApp(t)

	// Measure baseline after GC.
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)

	// Seed 500 items including 100 unique PNG images.
	now := time.Now()
	for i := range 100 {
		imgBytes := makePNGBytes(t, 256, 256, color.NRGBA{R: uint8(i * 2), G: uint8(i), B: 180, A: 255})
		_, _, err := st.UpsertImage(store.ImageInput{
			Data:          imgBytes,
			Ext:           "png",
			SourceAppName: "Screenshot",
			LastCopiedAt:  now.Add(time.Duration(i) * time.Millisecond),
		}, 500, config.SortLastCopied)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 400 {
		_, _, err := st.UpsertText(store.TextInput{
			Text:          fmt.Sprintf("history snippet #%d for performance benchmark", i),
			SourceAppName: "Ghostty",
			LastCopiedAt:  now.Add(time.Duration(100+i) * time.Millisecond),
		}, 500, config.SortLastCopied)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Verify List + Fuzzy filter stays well under 10ms.
	items, err := st.List(config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 500 {
		t.Fatalf("expected 500 items, got %d", len(items))
	}
	start := time.Now()
	res, _ := search.Filter(items, search.Options{
		Query:       "snpt 35",
		Tab:         model.FilterAll,
		Mode:        config.SearchFuzzy,
		PinPosition: config.PinTop,
	})
	elapsed := time.Since(start)
	if elapsed > 10*time.Millisecond {
		t.Fatalf("fuzzy search over 500 items took %v, want < 10ms", elapsed)
	}
	if len(res) == 0 {
		t.Fatalf("expected fuzzy matches")
	}

	// Decode thumbnails into cache, then evict and check heap delta < 10 MiB.
	for _, it := range items {
		if it.Kind == model.KindImage {
			_ = a.cache.Thumbnail(it.BlobHash, func() ([]byte, error) { return st.ReadThumb(it) })
		}
	}
	if a.cache.ThumbCount() > maxThumbEntries {
		t.Fatalf("LRU exceeded bound: %d > %d", a.cache.ThumbCount(), maxThumbEntries)
	}
	a.cache.EvictTransient()
	items = nil
	res = nil
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	var delta uint64
	if after.HeapAlloc > base.HeapAlloc {
		delta = after.HeapAlloc - base.HeapAlloc
	}
	const maxDelta = 10 << 20
	if delta > maxDelta {
		t.Fatalf("heap delta after evict = %.2f MiB, want < 10 MiB", float64(delta)/(1<<20))
	}
	t.Logf("SLA OK: 500 items (100 PNGs), fuzzy filter=%v, LRU bounded=%d, heap delta=%.2f MiB",
		elapsed, maxThumbEntries, float64(delta)/(1<<20))
}

func TestShowPanelAlwaysScrollsToTop(t *testing.T) {
	a, st := newTestApp(t)
	a.hooks.HidePanels = func() {}
	a.hooks.HidePreview = func() {}
	a.hooks.ShowPreview = func() {}

	base := time.Now().Add(-time.Hour)
	for i := range 40 {
		_, _, err := st.UpsertText(store.TextInput{
			Text:          fmt.Sprintf("item-%02d", i),
			SourceAppName: "Ghostty",
			LastCopiedAt:  base.Add(time.Duration(i) * time.Second),
		}, 500, config.SortLastCopied)
		if err != nil {
			t.Fatal(err)
		}
	}
	a.reloadItemsSync()

	tt := ui.NewTester(a.mainView, mainWidth, mainHeight)
	defer tt.Close()

	if !tt.HasText("item-39") {
		t.Fatalf("expected newest item-39 visible initially, got %q", tt.Texts())
	}

	// Scroll deep down so the newest item is completely off-screen.
	for range 30 {
		a.moveSelection(1)
	}
	tt.Frame()
	if tt.HasText("item-39") {
		t.Fatalf("expected item-39 scrolled off-screen after moving down 30 rows")
	}
	if a.selectedIndex() != 30 {
		t.Fatalf("expected selected index 30, got %d", a.selectedIndex())
	}

	// Hide, copy a brand-new item while hidden, then show panel again.
	a.hideMain()
	_, _, err := st.UpsertText(store.TextInput{
		Text:          "newest-while-hidden",
		SourceAppName: "Ghostty",
		LastCopiedAt:  base.Add(time.Minute),
	}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	a.ShowPanel()
	tt.Frame()

	if a.selectedIndex() != 0 {
		t.Fatalf("expected selected index reset to 0 on ShowPanel, got %d", a.selectedIndex())
	}
	if !tt.HasText("newest-while-hidden") || !tt.HasText("item-39") {
		t.Fatalf("expected top items visible after ShowPanel, got %q", tt.Texts())
	}
	if tt.HasText("item-05") {
		t.Fatalf("expected deep row item-05 no longer visible after scrolling to top")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}
