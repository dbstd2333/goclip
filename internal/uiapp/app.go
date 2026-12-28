package uiapp

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"slices"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"goclip/internal/clipboard"
	"goclip/internal/config"
	"goclip/internal/macos"
	"goclip/internal/model"
	"goclip/internal/search"
	"goclip/internal/store"
)

const evictDelay = 5 * time.Second

// PlatformHooks abstracts side effects (pasteboard write, hide, paste, permission check)
// so uiapp logic can be tested cleanly with ui.NewTester without AppKit windows.
type PlatformHooks struct {
	WriteText          func(string) error
	WriteImage         func([]byte, string) error
	WriteFiles         func([]string) error
	SimulatePaste      func() error
	CheckAccessibility func() bool
	GuideAccessibility func()
	HidePanels         func()
	ShowPreview        func()
	HidePreview        func()
	SyncNow            func()
	OpenAtLogin        func() bool
	SetOpenAtLogin     func(bool) error
	RegisterHotkey     func(acc string) error
	UnregisterHotkey   func(acc string)
}

// App owns goclip's reactive UI state, MyGo windows, tray, hotkey, and background wiring.
type App struct {
	dataDir string
	store   *store.Store
	monitor *clipboard.Monitor
	cache   *ImageCache
	hooks   PlatformHooks

	mainPanel    *mygo.Window
	previewPanel *mygo.Window
	settingsWin  *mygo.Window
	tray         *mygo.Tray

	activeHotkey string
	offClipboard func()

	// Reactive signals
	cfgSig            *ui.Signal[*config.Config]
	items             *ui.Signal[[]model.Item]
	query             *ui.Signal[string]
	activeTab         *ui.Signal[model.FilterTab]
	focusArea         *ui.Signal[FocusArea]
	chosenID          *ui.Signal[int64]
	paused            *ui.Signal[bool]
	noticeMsg         *ui.Signal[string]
	needsAccessBanner *ui.Signal[bool]
	filtered          *ui.Memo[[]search.MatchResult]
	pinnedCount       int

	previewItem   *ui.Signal[model.Item]
	previewText   *ui.Signal[string]
	previewBitmap *ui.Signal[*ui.Bitmap]
	previewManual bool
	previewShown  bool

	statsSig      *ui.Signal[store.StorageStats]
	accessGranted *ui.Signal[bool]
	maccyExists   *ui.Signal[bool]
	migrating     *ui.Signal[bool]
	migrateMsg    *ui.Signal[string]

	searchInput *ui.TextInputElement
	listEl      *ui.ListElement[search.MatchResult, int64]

	postMain     func(func())
	postSettings func(func())
	afterFn      func(time.Duration, func()) func()

	cancelPreview func()
	cancelEvict   func()

	resetTopOnReload bool
	listSeq          atomic.Uint64
}

// New constructs an App instance wired to dataDir, store, and initial config.
func New(dataDir string, st *store.Store, cfg *config.Config) *App {
	a := &App{
		dataDir:           dataDir,
		store:             st,
		cache:             NewImageCache(nil),
		cfgSig:            ui.NewSignalFunc(cfg.Clone(), nil),
		items:             ui.NewSignalFunc[[]model.Item](nil, nil),
		query:             ui.NewSignal(""),
		activeTab:         ui.NewSignal(model.FilterAll),
		focusArea:         ui.NewSignal(FocusSearchList),
		chosenID:          ui.NewSignal[int64](0),
		paused:            ui.NewSignal(false),
		noticeMsg:         ui.NewSignal(""),
		needsAccessBanner: ui.NewSignal(false),
		previewItem:       ui.NewSignalFunc(model.Item{}, nil),
		previewText:       ui.NewSignal(""),
		previewBitmap:     ui.NewSignalFunc[*ui.Bitmap](nil, nil),
		statsSig:          ui.NewSignalFunc(store.StorageStats{}, nil),
		accessGranted:     ui.NewSignal(false),
		maccyExists:       ui.NewSignal(false),
		migrating:         ui.NewSignal(false),
		migrateMsg:        ui.NewSignal(""),
		postMain:          func(fn func()) { fn() },
		postSettings:      func(fn func()) { fn() },
	}
	a.hooks = PlatformHooks{
		WriteText:     macos.WriteText,
		WriteImage:    macos.WriteImage,
		WriteFiles:    macos.WriteFiles,
		SimulatePaste: macos.SimulatePaste,
		CheckAccessibility: func() bool {
			st, err := permissionflow.Check(permissionflow.Accessibility)
			return err == nil && st == permissionflow.Granted
		},
		GuideAccessibility: func() {
			go func() {
				_, _ = permissionflow.Guide(context.Background(), permissionflow.Accessibility, permissionflow.GuideOptions{})
				a.postUI(func() {
					granted := a.checkAccessibility()
					a.accessGranted.Set(granted)
					if granted {
						a.needsAccessBanner.Set(false)
						a.noticeMsg.Set("")
					}
				})
			}()
		},
		HidePanels:     a.hidePanelsNative,
		ShowPreview:    a.showPreviewNative,
		HidePreview:    a.hidePreviewNative,
		OpenAtLogin:    mygo.App.OpenAtLogin,
		SetOpenAtLogin: mygo.App.SetOpenAtLogin,
		UnregisterHotkey: func(acc string) {
			mygo.GlobalShortcut.Unregister(acc)
		},
	}
	a.hooks.RegisterHotkey = func(acc string) error {
		return mygo.GlobalShortcut.Register(acc, a.TogglePanel)
	}
	return a
}

// Ready creates windows, tray icon, global shortcut, and clipboard listener on App.WhenReady.
func (a *App) Ready() {
	a.monitor = clipboard.NewMonitor(clipboard.MacOSDriver{}, a.store, a.cfgSig.Peek(), func() {
		a.reloadItems()
	})
	a.hooks.SyncNow = a.monitor.SyncNow

	a.mainPanel = mygo.NewWindow(mygo.WindowOptions{
		Title:         "goclip",
		Panel:         true,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		Vibrancy:      mygo.VibrancyGlass,
		CornerRadius:  14,
		Width:         mainWidth,
		Height:        mainHeight,
		DisableResize: true,
		Content:       ui.View(a.mainView),
	})
	a.mainPanel.OnClose(func(e *mygo.CloseEvent) {
		if e.Quitting {
			return
		}
		e.PreventDefault()
		a.hideMain()
	})
	a.mainPanel.OnBlur(func() {
		// Record last position if user moved the panel.
		b := a.mainPanel.Bounds()
		if a.cfgSig.Peek().PopupPosition == config.PopupLast {
			a.updateConfig(func(c *config.Config) {
				c.LastX = b.X
				c.LastY = b.Y
				c.HasLastPos = true
			})
		}
		a.hideMain()
	})

	a.previewPanel = mygo.NewWindow(mygo.WindowOptions{
		Title:         "goclip Preview",
		Panel:         true,
		Parent:        a.mainPanel,
		DisableFocus:  true,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		Vibrancy:      mygo.VibrancyGlass,
		CornerRadius:  14,
		Width:         previewWidth,
		Height:        previewHeight,
		DisableResize: true,
		Content:       ui.View(a.previewView),
	})

	cfg := a.cfgSig.Peek()
	if err := a.reregisterHotkey(cfg.Hotkey); err != nil {
		log.Printf("goclip: register hotkey %q failed: %v", cfg.Hotkey, err)
	}

	a.setupTray()
	a.offClipboard = mygo.Clipboard.OnChanged(a.monitor.OnSystemChange)
	a.reloadItems()
	a.accessGranted.Set(a.checkAccessibility())

	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if a.offClipboard != nil {
			a.offClipboard()
			a.offClipboard = nil
		}
		if a.monitor != nil {
			a.monitor.Close()
		}
		if a.tray != nil {
			a.tray.Destroy()
		}
		mygo.GlobalShortcut.UnregisterAll()
	})
}

func (a *App) setupTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		Icon:           renderTrayIcon(false),
		IconIsTemplate: true,
		ToolTip:        "goclip — 剪贴板历史",
	})
	if err != nil {
		log.Printf("goclip: tray init failed: %v", err)
		return
	}
	a.tray = tray
	tray.OnClick(a.TogglePanel)
	tray.OnRightClick(func() {
		a.hideMain()
		paused := a.paused.Peek()
		menu := mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开 goclip", Accelerator: a.activeHotkey, Click: func(*mygo.MenuItem, *mygo.Window) { a.ShowPanel() }},
			mygo.Separator(),
			{
				Label:   "暂停监听",
				Type:    mygo.MenuItemCheckbox,
				Checked: paused,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					a.TogglePause()
				},
			},
			{
				Label: "仅忽略下一次复制",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if a.monitor != nil {
						a.monitor.IgnoreNext()
					}
				},
			},
			mygo.Separator(),
			{Label: "清空未置顶历史", Click: func(*mygo.MenuItem, *mygo.Window) { a.ClearHistory(false) }},
			{Label: "偏好设置…", Accelerator: "Cmd+,", Click: func(*mygo.MenuItem, *mygo.Window) { a.OpenSettings() }},
			mygo.Separator(),
			{Label: "退出 goclip", Role: mygo.RoleQuit},
		})
		tray.SetMenu(menu)
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})
}

// TogglePause flips clipboard capture pause and updates the tray icon state.
func (a *App) TogglePause() {
	if a.monitor == nil {
		return
	}
	p := a.monitor.TogglePause()
	a.paused.Set(p)
	if a.tray != nil {
		_ = a.tray.SetIcon(renderTrayIcon(p), true)
	}
}

// suspendHotkey temporarily unregisters the active global shortcut while
// ShortcutRecorder is capturing key presses, without changing saved config.
func (a *App) suspendHotkey() {
	if a.activeHotkey == "" {
		return
	}
	if a.hooks.UnregisterHotkey != nil {
		a.hooks.UnregisterHotkey(a.activeHotkey)
	}
}

// resumeOrApplyHotkey registers acc (or clears if empty), restoring prev on failure.
func (a *App) resumeOrApplyHotkey(acc, prev string) error {
	if acc == "" {
		a.activeHotkey = ""
		return nil
	}
	if a.hooks.RegisterHotkey != nil {
		if err := a.hooks.RegisterHotkey(acc); err != nil {
			if prev != "" {
				if rErr := a.hooks.RegisterHotkey(prev); rErr == nil {
					a.activeHotkey = prev
				} else {
					a.activeHotkey = ""
				}
			} else {
				a.activeHotkey = ""
			}
			return err
		}
	}
	a.activeHotkey = acc
	return nil
}

func (a *App) reregisterHotkey(acc string) error {
	prev := a.activeHotkey
	if prev != "" && a.hooks.UnregisterHotkey != nil {
		a.hooks.UnregisterHotkey(prev)
	}
	return a.resumeOrApplyHotkey(acc, prev)
}

// TogglePanel shows or hides the main floating panel.
func (a *App) TogglePanel() {
	if a.mainPanel == nil {
		return
	}
	if a.mainPanel.IsVisible() {
		a.hideMain()
	} else {
		a.ShowPanel()
	}
}

// ShowPanel syncs the pasteboard immediately, resets the list to the top,
// positions the panel, and focuses search.
func (a *App) ShowPanel() {
	a.cancelEvictTimer()
	a.positionMainPanel()
	a.resetTopOnReload = true
	a.query.Set("")
	a.activeTab.Set(model.FilterAll)
	a.focusArea.Set(FocusSearchList)
	a.previewManual = false
	a.reloadItemsSync()
	a.resetToTop()
	if a.hooks.SyncNow != nil {
		a.hooks.SyncNow()
	}
	if a.searchInput != nil {
		a.searchInput.Focus()
	}
	if a.mainPanel != nil {
		a.mainPanel.Show()
	}
	a.resetToTop()
	a.postUI(a.resetToTop)
	a.scheduleAutoPreview()
}

func (a *App) positionMainPanel() {
	if a.mainPanel == nil {
		return
	}
	cfg := a.cfgSig.Peek()
	var x, y int
	var area mygo.Rectangle

	switch cfg.PopupPosition {
	case config.PopupCenter:
		d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
		area = d.WorkArea
		x = area.X + (area.Width-mainWidth)/2
		y = area.Y + (area.Height-mainHeight)/3
	case config.PopupStatusItem:
		if a.tray != nil {
			tb := a.tray.Bounds()
			if tb.Width > 0 && tb.Height > 0 {
				area = mygo.Screen.DisplayNearestPoint(mygo.Point{X: tb.X + tb.Width/2, Y: tb.Y + tb.Height/2}).WorkArea
				x = tb.X + (tb.Width-mainWidth)/2
				y = tb.Y + tb.Height + 6
				break
			}
		}
		area = mygo.Screen.PrimaryDisplay().WorkArea
		x = area.X + (area.Width-mainWidth)/2
		y = area.Y + 40
	case config.PopupLast:
		if cfg.HasLastPos {
			area = mygo.Screen.DisplayNearestPoint(mygo.Point{X: cfg.LastX, Y: cfg.LastY}).WorkArea
			x, y = cfg.LastX, cfg.LastY
			break
		}
		fallthrough
	default: // Cursor
		pt := mygo.Screen.CursorScreenPoint()
		area = mygo.Screen.DisplayNearestPoint(pt).WorkArea
		x = pt.X + 10
		y = pt.Y + 12
	}

	x = max(area.X, min(x, area.X+max(0, area.Width-mainWidth)))
	y = max(area.Y, min(y, area.Y+max(0, area.Height-mainHeight)))
	a.mainPanel.SetPosition(x, y)
}

func (a *App) hideMain() {
	a.cancelPreviewTimer()
	a.hidePreview()
	if a.hooks.HidePanels != nil {
		a.hooks.HidePanels()
	}
	a.query.Set("")
	a.activeTab.Set(model.FilterAll)
	a.focusArea.Set(FocusSearchList)
	a.resetToTop()
	a.scheduleEvictTimer()
}

func (a *App) hidePanelsNative() {
	if a.previewPanel != nil {
		a.previewPanel.Hide()
	}
	if a.mainPanel != nil {
		a.mainPanel.Hide()
	}
}

func (a *App) showPreviewNative() {
	if a.previewPanel == nil || a.mainPanel == nil {
		return
	}
	a.positionPreviewPanel()
	a.previewPanel.Show()
}

func (a *App) hidePreviewNative() {
	if a.previewPanel != nil {
		a.previewPanel.Hide()
	}
}

func (a *App) togglePreviewManual() {
	if a.previewShown {
		a.hidePreview()
		return
	}
	it, ok := a.selectedItem()
	if !ok {
		return
	}
	a.cancelPreviewTimer()
	a.previewManual = true
	a.previewShown = true
	a.loadPreviewData(it)
	if a.hooks.ShowPreview != nil {
		a.hooks.ShowPreview()
	}
}

func (a *App) hidePreview() {
	a.previewManual = false
	a.previewShown = false
	a.previewBitmap.Set(nil)
	a.cache.ClearPreview()
	if a.hooks.HidePreview != nil {
		a.hooks.HidePreview()
	}
}

func (a *App) scheduleAutoPreview() {
	a.cancelPreviewTimer()
	cfg := a.cfgSig.Peek()
	if !cfg.AutoPreview && !a.previewManual {
		return
	}
	it, ok := a.selectedItem()
	if !ok {
		if a.previewShown {
			a.hidePreview()
		}
		return
	}
	if a.previewShown {
		a.loadPreviewData(it)
		return
	}
	if a.afterFn == nil {
		return
	}
	delay := time.Duration(cfg.PreviewDelayMs) * time.Millisecond
	targetID := it.ID
	a.cancelPreview = a.afterFn(delay, func() {
		cur, ok := a.selectedItem()
		if !ok || cur.ID != targetID {
			return
		}
		a.previewShown = true
		a.loadPreviewData(cur)
		if a.hooks.ShowPreview != nil {
			a.hooks.ShowPreview()
		}
	})
}

func (a *App) cancelPreviewTimer() {
	if a.cancelPreview != nil {
		a.cancelPreview()
		a.cancelPreview = nil
	}
}

func (a *App) scheduleEvictTimer() {
	a.cancelEvictTimer()
	if a.afterFn == nil {
		return
	}
	a.cancelEvict = a.afterFn(evictDelay, func() {
		a.cache.EvictTransient()
	})
}

func (a *App) cancelEvictTimer() {
	if a.cancelEvict != nil {
		a.cancelEvict()
		a.cancelEvict = nil
	}
}

func (a *App) activateSelected(alternate bool) {
	it, ok := a.selectedItem()
	if !ok {
		return
	}
	a.activateItem(it, alternate)
}

func (a *App) activateItem(it model.Item, alternate bool) {
	cfg := a.cfgSig.Peek()
	wantPaste := cfg.PasteByDefault
	if alternate {
		wantPaste = !wantPaste
	}

	// Write payload back to system pasteboard tagged with SelfMarkerType.
	var writeErr error
	switch it.Kind {
	case model.KindImage:
		data, err := a.store.ReadImageBlob(it)
		if err != nil {
			writeErr = err
		} else if a.hooks.WriteImage != nil {
			writeErr = a.hooks.WriteImage(data, it.BlobExt)
		}
	case model.KindFiles:
		if a.hooks.WriteFiles != nil {
			writeErr = a.hooks.WriteFiles(it.FilePaths)
		}
	default:
		text, err := a.store.LoadFullText(it)
		if err != nil {
			writeErr = err
		} else if a.hooks.WriteText != nil {
			writeErr = a.hooks.WriteText(text)
		}
	}
	if writeErr != nil {
		a.noticeMsg.Set("写入剪贴板失败: " + writeErr.Error())
		return
	}

	// Bump reuse metadata off UI thread.
	go func(id int64) {
		_ = a.store.TouchCopied(id)
		a.reloadItems()
	}(it.ID)

	if wantPaste {
		if a.hooks.CheckAccessibility != nil && !a.hooks.CheckAccessibility() {
			a.needsAccessBanner.Set(true)
			a.noticeMsg.Set("已复制（未授予辅助功能权限，请授权后自动粘贴）")
			return
		}
		a.hideMain()
		if a.hooks.SimulatePaste != nil {
			go func() {
				// Allow macOS window server to finish returning keyboard focus to the previous app.
				time.Sleep(45 * time.Millisecond)
				if err := a.hooks.SimulatePaste(); err != nil {
					log.Printf("goclip: simulate paste error: %v", err)
				}
			}()
		}
		return
	}

	// Copy-only mode hides panel cleanly without synthesizing Cmd+V.
	a.hideMain()
}

func (a *App) triggerUnpinnedAt(unpinnedIdx int, alternate bool) {
	if a.filtered == nil {
		return
	}
	res := a.filtered.Peek()
	cfg := a.cfgSig.Peek()
	seen := 0
	for _, r := range res {
		if r.Item.IsPinned() {
			continue
		}
		if seen == unpinnedIdx {
			a.chosenID.Set(r.Item.ID)
			a.activateItem(r.Item, alternate)
			return
		}
		seen++
	}
	_ = cfg
}

func (a *App) triggerPinnedKey(pinKey string, alternate bool) bool {
	if a.filtered == nil {
		return false
	}
	for _, r := range a.filtered.Peek() {
		if r.Item.PinKey == pinKey {
			a.chosenID.Set(r.Item.ID)
			a.activateItem(r.Item, alternate)
			return true
		}
	}
	return false
}

func (a *App) togglePinSelected() {
	it, ok := a.selectedItem()
	if !ok {
		return
	}
	if _, err := a.store.TogglePin(it.ID); err != nil {
		a.noticeMsg.Set("置顶失败: " + err.Error())
		return
	}
	a.reloadItemsSync()
}

func (a *App) deleteSelected() {
	it, ok := a.selectedItem()
	if !ok {
		return
	}
	idx := a.selectedIndex()
	if err := a.store.Delete(it.ID); err != nil {
		a.noticeMsg.Set("删除失败: " + err.Error())
		return
	}
	a.reloadItemsSync()
	if a.filtered != nil {
		res := a.filtered.Peek()
		if len(res) > 0 {
			next := min(idx, len(res)-1)
			a.chosenID.Set(res[next].Item.ID)
		}
	}
	a.scheduleAutoPreview()
}

// ClearHistory deletes unpinned entries (or all entries if includePinned is true).
func (a *App) ClearHistory(includePinned bool) {
	if _, err := a.store.Clear(includePinned); err != nil {
		a.noticeMsg.Set("清空失败: " + err.Error())
		return
	}
	a.cache.EvictTransient()
	a.hidePreview()
	a.reloadItemsSync()
}

func (a *App) reloadItems() {
	seq := a.listSeq.Add(1)
	sortBy := a.cfgSig.Peek().SortBy
	go func() {
		list, err := a.store.List(sortBy)
		if err != nil {
			log.Printf("goclip: list items failed: %v", err)
			return
		}
		a.postUI(func() {
			if a.listSeq.Load() == seq {
				a.items.Set(list)
				if a.resetTopOnReload || a.mainPanel == nil || !a.mainPanel.IsVisible() {
					a.resetToTop()
					if a.mainPanel != nil && a.mainPanel.IsVisible() {
						a.resetTopOnReload = false
					}
				}
			}
		})
	}()
}

func (a *App) reloadItemsSync() {
	a.listSeq.Add(1)
	list, err := a.store.List(a.cfgSig.Peek().SortBy)
	if err != nil {
		log.Printf("goclip: list items failed: %v", err)
		return
	}
	a.items.Set(list)
}

func (a *App) selectedIndex() int {
	if a.filtered == nil {
		return -1
	}
	id := a.chosenID.Peek()
	res := a.filtered.Peek()
	return slices.IndexFunc(res, func(r search.MatchResult) bool { return r.Item.ID == id })
}

func (a *App) selectedItem() (model.Item, bool) {
	idx := a.selectedIndex()
	if idx < 0 {
		return model.Item{}, false
	}
	res := a.filtered.Peek()
	return res[idx].Item, true
}

func (a *App) resetToTop() {
	a.chosenID.Set(0)
	if a.filtered != nil {
		res := a.filtered.Peek()
		if len(res) > 0 {
			a.chosenID.Set(res[0].Item.ID)
		}
	}
	if a.listEl != nil {
		a.listEl.ScrollTo(0, s.Start)
	}
}

func (a *App) selectFirst() {
	if a.filtered == nil {
		return
	}
	res := a.filtered.Peek()
	if len(res) > 0 {
		a.chosenID.Set(res[0].Item.ID)
		if a.listEl != nil {
			a.listEl.ScrollTo(0, s.Start)
		}
	} else {
		a.chosenID.Set(0)
	}
}

func (a *App) moveSelection(delta int) {
	a.resetTopOnReload = false
	if a.filtered == nil {
		return
	}
	res := a.filtered.Peek()
	if len(res) == 0 {
		return
	}
	idx := a.selectedIndex()
	if idx < 0 {
		idx = 0
	} else {
		idx = max(0, min(idx+delta, len(res)-1))
	}
	a.chosenID.Set(res[idx].Item.ID)
	if a.listEl != nil {
		a.listEl.ScrollTo(idx, 0)
	}
	a.scheduleAutoPreview()
}

func (a *App) updateConfig(fn func(*config.Config)) {
	cfg := a.cfgSig.Peek().Clone()
	fn(cfg)
	cfg.Normalize()
	a.cfgSig.Set(cfg)
	if a.monitor != nil {
		a.monitor.SetConfig(cfg)
	}
	go func(snapshot *config.Config) {
		if err := snapshot.Save(a.dataDir); err != nil {
			log.Printf("goclip: save config error: %v", err)
		}
	}(cfg.Clone())
}

func (a *App) applyTheme(c *ui.Context) {
	ui.Watch(func() string { return a.cfgSig.Get().Theme }, func(theme, _ string) {
		switch theme {
		case config.ThemeLight:
			c.SetTheme(ui.LightTheme())
		case config.ThemeDark:
			c.SetTheme(ui.DarkTheme())
		default:
			c.SetThemes(ui.LightTheme(), ui.DarkTheme())
		}
	})
}

func (a *App) checkAccessibility() bool {
	if a.hooks.CheckAccessibility == nil {
		return false
	}
	return a.hooks.CheckAccessibility()
}

func (a *App) requestAccessibilityGuide() {
	if a.hooks.GuideAccessibility != nil {
		a.hooks.GuideAccessibility()
	}
}

func (a *App) postUI(fn func()) {
	if a.mainPanel != nil {
		a.mainPanel.Update(fn)
		return
	}
	if a.postMain != nil {
		a.postMain(fn)
		return
	}
	fn()
}

// renderTrayIcon draws a crisp 32x32 template clipboard icon for the macOS menu bar.
func renderTrayIcon(paused bool) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	alpha := uint8(255)
	if paused {
		alpha = 110
	}
	ink := color.NRGBA{A: alpha}
	for _, r := range []image.Rectangle{
		image.Rect(11, 2, 21, 7),  // clip top
		image.Rect(6, 5, 26, 8),   // top border
		image.Rect(6, 26, 26, 29), // bottom border
		image.Rect(6, 5, 9, 29),   // left border
		image.Rect(23, 5, 26, 29), // right border
		image.Rect(11, 13, 21, 15),
		image.Rect(11, 18, 21, 20),
		image.Rect(11, 22, 17, 24),
	} {
		draw.Draw(img, r, image.NewUniform(ink), image.Point{}, draw.Src)
	}
	if paused {
		// Subtle diagonal slash to indicate paused capture.
		for i := range 22 {
			x, y := 5+i, 26-i
			draw.Draw(img, image.Rect(x, y, x+2, y+2), image.NewUniform(color.NRGBA{A: 255}), image.Point{}, draw.Src)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
