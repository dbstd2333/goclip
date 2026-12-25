package uiapp

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"goclip/internal/config"
	"goclip/internal/macos"
	"goclip/internal/migrate"
)

const (
	settingsWidth  = 560
	settingsHeight = 500
)

// OpenSettings opens or focuses the 4-tab native preferences window.
func (a *App) OpenSettings() {
	if a.settingsWin == nil {
		a.settingsWin = mygo.NewWindow(mygo.WindowOptions{
			Title:         "goclip 偏好设置",
			Width:         settingsWidth,
			Height:        settingsHeight,
			DisableResize: true,
			Content:       ui.View(a.settingsView),
		})
		a.settingsWin.OnClose(func(e *mygo.CloseEvent) {
			if e.Quitting {
				return
			}
			e.PreventDefault()
			a.settingsWin.Hide()
		})
	}
	a.refreshSettingsData()
	a.settingsWin.Show()
	a.settingsWin.Focus()
}

func (a *App) refreshSettingsData() {
	a.accessGranted.Set(a.checkAccessibility())
	go func() {
		st, err := a.store.Stats()
		if err != nil {
			return
		}
		a.postSettings(func() {
			a.statsSig.Set(st)
		})
	}()
	a.maccyExists.Set(fileExists(migrate.DefaultMaccyDBPath()))
}

func (a *App) settingsView() {
	c := ui.Current()
	a.postSettings = c.Post
	a.applyTheme(c)

	c.Root().Style(s.Background(s.Palette.Background))

	tab := ui.NewSignal(0)
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12))).Children(func() {
		ui.Tabs(tab, "通用", "存储与迁移", "外观", "忽略")
		ui.Box().Style(s.Of(s.Grow(1), s.Height(0), s.Width(s.Fill))).Children(func() {
			ui.TabPanels(tab, a.settingsGeneral, a.settingsStorage, a.settingsAppearance, a.settingsIgnore)
		})
	})
}

func (a *App) settingsGeneral() {
	cfg := a.cfgSig.Peek()
	openLogin := false
	if a.hooks.OpenAtLogin != nil {
		openLogin = a.hooks.OpenAtLogin()
	}
	launchAtLogin := ui.NewSignal(openLogin)
	pasteByDefault := ui.NewSignal(cfg.PasteByDefault)
	savedShortcut, _ := ui.ParseKeyShortcut(cfg.Hotkey)
	shortcutSig := ui.NewSignal(savedShortcut)
	searchModeLabels := []string{"模糊匹配", "精确匹配"}
	searchModeSig := ui.NewSignal(searchModeLabel(cfg.SearchMode))
	hotkeyStatus := ui.NewSignal("")
	var recording bool

	applyShortcut := func(ks ui.KeyShortcut, fromRecorder bool) {
		prevAcc := a.cfgSig.Peek().Hotkey
		acc := ks.Accelerator()
		var err error
		if fromRecorder {
			err = a.resumeOrApplyHotkey(acc, prevAcc)
		} else {
			err = a.reregisterHotkey(acc)
		}
		if err != nil {
			// Revert recorder display to the last working shortcut.
			prevKS, _ := ui.ParseKeyShortcut(prevAcc)
			shortcutSig.Set(prevKS)
			hotkeyStatus.Set("注册失败: " + err.Error())
			return
		}
		a.updateConfig(func(c *config.Config) { c.Hotkey = acc })
		if acc == "" {
			hotkeyStatus.Set("已清除全局快捷键")
		} else {
			hotkeyStatus.Set("已生效：" + ks.String())
		}
	}

	ui.Watch(shortcutSig.Get, func(ks, prev ui.KeyShortcut) {
		if recording || ks == prev {
			return
		}
		applyShortcut(ks, false)
	})

	ui.Watch(launchAtLogin.Get, func(on, prev bool) {
		if on == prev {
			return
		}
		if a.hooks.SetOpenAtLogin != nil {
			_ = a.hooks.SetOpenAtLogin(on)
		}
	})
	ui.Watch(pasteByDefault.Get, func(on, prev bool) {
		if on == prev {
			return
		}
		a.updateConfig(func(c *config.Config) { c.PasteByDefault = on })
	})
	ui.Watch(searchModeSig.Get, func(label, prev string) {
		if label == prev || prev == "" {
			return
		}
		mode := config.SearchFuzzy
		if label == "精确匹配" {
			mode = config.SearchExact
		}
		a.updateConfig(func(c *config.Config) { c.SearchMode = mode })
	})

	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(14), s.Padding(4, 2))).Children(func() {
			settingsSection("启动与全局快捷键", func() {
				ui.Switch(launchAtLogin, "开机自启动")
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("唤起快捷键").Style(s.Of(s.FontSize(13), s.Width(100)))
					ui.ShortcutRecorder(shortcutSig).
						Label("全局快捷键").
						Placeholder("点击后按下快捷键（支持方向键）").
						OnRecording(func(on bool) {
							recording = on
							if on {
								a.suspendHotkey()
								hotkeyStatus.Set("请直接按下组合键（含 ↑ ↓ ← → 等），Esc 取消，⌫ 清除")
								return
							}
							applyShortcut(shortcutSig.Peek(), true)
						}).
						Style(s.Of(s.Width(210)))
					ui.Button("恢复默认").OnClick(func() {
						defKS, _ := ui.ParseKeyShortcut(config.DefaultHotkey)
						if shortcutSig.Peek() == defKS {
							applyShortcut(defKS, false)
							return
						}
						shortcutSig.Set(defKS)
					})
				})
				ui.Show(func() bool { return hotkeyStatus.Get() != "" }, func() {
					ui.Text(hotkeyStatus.Get).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
				})
			})

			ui.Divider()

			settingsSection("行为与搜索", func() {
				ui.Switch(pasteByDefault, "单击或按 Enter 自动粘贴到原应用（否则仅复制）")
				ui.Text("提示：无论默认项为何，按住 ⌥ (Option) 点击或按 ⌥+Enter 均执行反向操作。").
					Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("搜索模式").Style(s.Of(s.FontSize(13), s.Width(100)))
					ui.Select(searchModeSig, searchModeLabels).Label("搜索模式").Style(s.Of(s.Width(160)))
				})
			})

			ui.Divider()

			settingsSection("辅助功能权限", func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
					ui.Text(func() string {
						if a.accessGranted.Get() {
							return "✓ 已授权：可自动模拟 ⌘+V 粘贴"
						}
						return "⚠ 未授权：当前自动降级为「仅复制」"
					}).Style(s.Dynamic(func() s.Attr {
						col := s.Palette.Warning
						if a.accessGranted.Get() {
							col = s.Palette.Success
						}
						return s.Of(s.FontSize(12), s.TextColor(col), s.Grow(1))
					}))
					ui.Button("刷新状态").OnClick(func() {
						a.accessGranted.Set(a.checkAccessibility())
					})
					ui.PrimaryButton("前往授权").OnClick(func() {
						a.requestAccessibilityGuide()
					})
				})
			})
		})
	})
}

func (a *App) settingsStorage() {
	cfg := a.cfgSig.Peek()
	saveText := ui.NewSignal(cfg.SaveText)
	saveImages := ui.NewSignal(cfg.SaveImages)
	saveFiles := ui.NewSignal(cfg.SaveFiles)
	maxHist := ui.NewSignal(float64(cfg.MaxHistorySize))
	sortLabels := []string{"最近复制", "首次复制", "复制次数"}
	sortSig := ui.NewSignal(sortLabel(cfg.SortBy))
	cleanupMsg := ui.NewSignal("")

	ui.Watch(saveText.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.SaveText = v })
		}
	})
	ui.Watch(saveImages.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.SaveImages = v })
		}
	})
	ui.Watch(saveFiles.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.SaveFiles = v })
		}
	})
	ui.Watch(maxHist.Get, func(v, prev float64) {
		if v == prev || prev == 0 {
			return
		}
		n := int(v)
		a.updateConfig(func(c *config.Config) { c.MaxHistorySize = n })
		go func() {
			_, _ = a.store.Trim(n, a.cfgSig.Peek().SortBy)
			a.reloadItems()
			a.refreshSettingsData()
		}()
	})
	ui.Watch(sortSig.Get, func(label, prev string) {
		if label == prev || prev == "" {
			return
		}
		a.updateConfig(func(c *config.Config) { c.SortBy = sortValue(label) })
		a.reloadItems()
	})

	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(14), s.Padding(4, 2))).Children(func() {
			settingsSection("保存内容类型（轻量模式：跳过 RTF / HTML，单条 > 20 MB 自动跳过）", func() {
				ui.Row().Style(s.Of(s.Gap(20))).Children(func() {
					ui.Switch(saveText, "纯文本")
					ui.Switch(saveImages, "图片")
					ui.Switch(saveFiles, "文件路径")
				})
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
					ui.Text("保留上限").Style(s.Of(s.FontSize(13), s.Width(80)))
					ui.NumberInput(maxHist, config.MinHistorySize, config.MaxHistorySize, 50).Label("最大历史条数").Style(s.Of(s.Width(130)))
					ui.Text("条（置顶项不计入上限）").Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
				})
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
					ui.Text("排序方式").Style(s.Of(s.FontSize(13), s.Width(80)))
					ui.Select(sortSig, sortLabels).Label("排序方式").Style(s.Of(s.Width(150)))
				})
			})

			ui.Divider()

			settingsSection("磁盘占用统计", func() {
				ui.Text(func() string {
					st := a.statsSig.Get()
					return fmt.Sprintf("条目: %d（置顶 %d）· 总计: %s（索引 %s / 图片文本 Blob %s / 缩略图 %s）",
						st.ItemCount, st.PinnedCount,
						formatBytes(st.TotalBytes()),
						formatBytes(st.SQLiteBytes),
						formatBytes(st.BlobsBytes),
						formatBytes(st.ThumbsBytes),
					)
				}).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
				ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
					ui.Button("清理孤立文件").OnClick(func() {
						go func() {
							removed, bytesFreed, err := a.store.CleanupOrphans()
							a.postSettings(func() {
								if err != nil {
									cleanupMsg.Set("清理失败: " + err.Error())
								} else {
									cleanupMsg.Set(fmt.Sprintf("已清理 %d 个孤立文件，释放 %s", removed, formatBytes(bytesFreed)))
								}
							})
							a.refreshSettingsData()
						}()
					})
					ui.Button("清空未置顶").OnClick(func() {
						a.ClearHistory(false)
						a.refreshSettingsData()
					})
					ui.Button("清空全部").OnClick(func() {
						a.ClearHistory(true)
						a.refreshSettingsData()
					})
				})
				ui.Show(func() bool { return cleanupMsg.Get() != "" }, func() {
					ui.Text(cleanupMsg.Get).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
				})
			})

			ui.Divider()

			settingsSection("从 Maccy 一键迁移（严格只读，绝不修改原库）", func() {
				ui.Text(func() string {
					if a.maccyExists.Get() {
						return "已检测到默认 Maccy 数据库：" + migrate.DefaultMaccyDBPath()
					}
					return "未在默认位置检测到 Maccy 数据库，可手动选择 Storage.sqlite 文件。"
				}).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
				ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
					ui.PrimaryButton("一键导入 Maccy 历史").
						Disabled(func() bool { return a.migrating.Get() || !a.maccyExists.Get() }).
						OnClick(func() {
							a.runMaccyMigration(migrate.DefaultMaccyDBPath())
						})
					ui.Button("选择其他数据库…").
						Disabled(a.migrating.Get).
						OnClick(func() {
							go func() {
								paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
									Parent: a.settingsWin,
									Title:  "选择 Maccy Storage.sqlite",
									Filters: []mygo.FileFilter{
										{Name: "SQLite 数据库", Extensions: []string{"sqlite", "db"}},
									},
								})
								if err != nil || len(paths) == 0 {
									return
								}
								a.runMaccyMigration(paths[0])
							}()
						})
				})
				ui.Show(func() bool { return a.migrateMsg.Get() != "" }, func() {
					ui.Box().Style(s.Of(s.Padding(10), s.Radius(8), s.Background(s.Palette.Surface))).Children(func() {
						ui.Text(a.migrateMsg.Get).Style(s.Of(s.FontSize(11), s.LineHeight(1.45)))
					})
				})
			})
		})
	})
}

func (a *App) settingsAppearance() {
	cfg := a.cfgSig.Peek()
	themeSig := ui.NewSignal(themeLabel(cfg.Theme))
	popupSig := ui.NewSignal(popupLabel(cfg.PopupPosition))
	pinPosSig := ui.NewSignal(pinPosLabel(cfg.PinPosition))
	autoPrev := ui.NewSignal(cfg.AutoPreview)
	delayMs := ui.NewSignal(float64(cfg.PreviewDelayMs))
	thumbH := ui.NewSignal(float64(cfg.ThumbHeight))
	showIcons := ui.NewSignal(cfg.ShowAppIcons)
	showHex := ui.NewSignal(cfg.ShowHexSwatch)
	showSym := ui.NewSignal(cfg.ShowSpecialSymbols)
	showFoot := ui.NewSignal(cfg.ShowFooter)

	ui.Watch(themeSig.Get, func(l, prev string) {
		if l != prev && prev != "" {
			a.updateConfig(func(c *config.Config) { c.Theme = themeValue(l) })
		}
	})
	ui.Watch(popupSig.Get, func(l, prev string) {
		if l != prev && prev != "" {
			a.updateConfig(func(c *config.Config) { c.PopupPosition = popupValue(l) })
		}
	})
	ui.Watch(pinPosSig.Get, func(l, prev string) {
		if l != prev && prev != "" {
			a.updateConfig(func(c *config.Config) { c.PinPosition = pinPosValue(l) })
		}
	})
	ui.Watch(autoPrev.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.AutoPreview = v })
		}
	})
	ui.Watch(delayMs.Get, func(v, prev float64) {
		if v != prev && prev != 0 {
			a.updateConfig(func(c *config.Config) { c.PreviewDelayMs = int(v) })
		}
	})
	ui.Watch(thumbH.Get, func(v, prev float64) {
		if v != prev && prev != 0 {
			a.updateConfig(func(c *config.Config) { c.ThumbHeight = int(v) })
		}
	})
	ui.Watch(showIcons.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.ShowAppIcons = v })
		}
	})
	ui.Watch(showHex.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.ShowHexSwatch = v })
		}
	})
	ui.Watch(showSym.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.ShowSpecialSymbols = v })
		}
	})
	ui.Watch(showFoot.Get, func(v, prev bool) {
		if v != prev {
			a.updateConfig(func(c *config.Config) { c.ShowFooter = v })
		}
	})

	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(12), s.Padding(4, 2))).Children(func() {
			settingsSection("主题与窗口位置", func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("界面主题").Style(s.Of(s.FontSize(13), s.Width(90)))
					ui.Select(themeSig, []string{"跟随系统", "浅色", "深色"}).Label("界面主题").Style(s.Of(s.Width(140)))
				})
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("弹出位置").Style(s.Of(s.FontSize(13), s.Width(90)))
					ui.Select(popupSig, []string{"光标附近", "屏幕居中", "状态栏下方", "上次位置"}).Label("弹出位置").Style(s.Of(s.Width(140)))
				})
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("置顶位置").Style(s.Of(s.FontSize(13), s.Width(90)))
					ui.Select(pinPosSig, []string{"列表顶部", "列表底部"}).Label("置顶位置").Style(s.Of(s.Width(140)))
				})
			})

			ui.Divider()

			settingsSection("侧滑预览与列表细节", func() {
				ui.Switch(autoPrev, "选中条目停留后自动弹出侧滑预览")
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("预览延迟").Style(s.Of(s.FontSize(13), s.Width(90)))
					ui.NumberInput(delayMs, config.MinDelayMs, config.MaxDelayMs, 100).Disabled(func() bool { return !autoPrev.Get() }).Label("预览延迟").Style(s.Of(s.Width(120)))
					ui.Text("ms").Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
				})
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("缩略图高度").Style(s.Of(s.FontSize(13), s.Width(90)))
					ui.NumberInput(thumbH, config.MinThumbHeight, config.MaxThumbHeight, 4).Label("缩略图高度").Style(s.Of(s.Width(120)))
					ui.Text("px").Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
				})
				ui.Switch(showIcons, "显示来源应用图标")
				ui.Switch(showHex, "显示 Hex 颜色色块")
				ui.Switch(showSym, "显示空白特殊符号（· ⏎ ⇥）")
				ui.Switch(showFoot, "显示底部操作栏")
			})
		})
	})
}

func (a *App) settingsIgnore() {
	newAppInput := ui.NewSignal("")
	newTypeInput := ui.NewSignal("")

	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(s.Of(s.Gap(14), s.Padding(4, 2))).Children(func() {
			settingsSection("忽略来源应用（Bundle ID）", func() {
				ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.TextInput(newAppInput).Placeholder("如 com.1password.1password").Label("忽略应用 Bundle ID").Style(s.Of(s.Grow(1)))
					ui.Button("添加").OnClick(func() {
						bid := strings.TrimSpace(newAppInput.Peek())
						if bid == "" {
							return
						}
						a.updateConfig(func(c *config.Config) {
							if !slices.Contains(c.IgnoredApps, bid) {
								c.IgnoredApps = append(c.IgnoredApps, bid)
							}
						})
						newAppInput.Set("")
					})
					ui.Button("选择 .app…").OnClick(func() {
						go func() {
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Parent:      a.settingsWin,
								Title:       "选择要忽略的应用",
								DefaultPath: "/Applications",
								Filters:     []mygo.FileFilter{{Name: "应用程序", Extensions: []string{"app"}}},
							})
							if err != nil || len(paths) == 0 {
								return
							}
							bid := macos.ReadAppBundleID(paths[0])
							if bid == "" {
								return
							}
							a.postSettings(func() {
								a.updateConfig(func(c *config.Config) {
									if !slices.Contains(c.IgnoredApps, bid) {
										c.IgnoredApps = append(c.IgnoredApps, bid)
									}
								})
							})
						}()
					})
				})

				ui.Column().Style(s.Of(s.Gap(4))).Children(func() {
					ui.For(func() []string { return a.cfgSig.Get().IgnoredApps }, func(v string) string { return v }, func(appID string) {
						ui.Row().Style(s.Of(s.Align(s.Center), s.Padding(4, 8), s.Radius(6), s.Background(s.Palette.Surface))).Children(func() {
							ui.Text(appID).Style(s.Of(s.FontSize(12), s.Grow(1)))
							ui.Button("移除").OnClick(func() {
								a.updateConfig(func(c *config.Config) {
									c.IgnoredApps = slices.DeleteFunc(c.IgnoredApps, func(v string) bool { return v == appID })
								})
							}).Style(s.Of(s.FontSize(11), s.Padding(2, 8)))
						})
					})
					ui.Show(func() bool { return len(a.cfgSig.Get().IgnoredApps) == 0 }, func() {
						ui.Text("尚未添加忽略应用").Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
					})
				})
			})

			ui.Divider()

			settingsSection("忽略剪贴板类型（UTI）", func() {
				ui.Text("强制忽略（始终生效）：" + strings.Join(macos.MandatoryIgnoredTypes, "、")).
					Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
				ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.TextInput(newTypeInput).Placeholder("如 com.apple.is-remote-clipboard").Label("忽略剪贴板类型").Style(s.Of(s.Grow(1)))
					ui.Button("添加").OnClick(func() {
						t := strings.TrimSpace(newTypeInput.Peek())
						if t == "" {
							return
						}
						a.updateConfig(func(c *config.Config) {
							if !slices.Contains(c.IgnoredPasteboardTypes, t) {
								c.IgnoredPasteboardTypes = append(c.IgnoredPasteboardTypes, t)
							}
						})
						newTypeInput.Set("")
					})
				})
				ui.Column().Style(s.Of(s.Gap(4))).Children(func() {
					ui.For(func() []string { return a.cfgSig.Get().IgnoredPasteboardTypes }, func(v string) string { return v }, func(tp string) {
						ui.Row().Style(s.Of(s.Align(s.Center), s.Padding(4, 8), s.Radius(6), s.Background(s.Palette.Surface))).Children(func() {
							ui.Text(tp).Style(s.Of(s.FontSize(12), s.Grow(1)))
							ui.Button("移除").OnClick(func() {
								a.updateConfig(func(c *config.Config) {
									c.IgnoredPasteboardTypes = slices.DeleteFunc(c.IgnoredPasteboardTypes, func(v string) bool { return v == tp })
								})
							}).Style(s.Of(s.FontSize(11), s.Padding(2, 8)))
						})
					})
				})
			})
		})
	})
}

func (a *App) runMaccyMigration(path string) {
	a.postSettings(func() {
		a.migrating.Set(true)
		a.migrateMsg.Set("正在只读扫描并清洗 Maccy 数据库…")
	})
	cfg := a.cfgSig.Peek()
	go func() {
		rep, err := migrate.ImportMaccy(path, a.store, cfg.MaxHistorySize, cfg.MaxItemBytes, cfg.SortBy)
		a.reloadItems()
		a.refreshSettingsData()
		a.postSettings(func() {
			a.migrating.Set(false)
			if err != nil {
				a.migrateMsg.Set("导入失败：" + err.Error())
				return
			}
			savings := ""
			if rep.SourceSizeBytes > 0 {
				pct := float64(rep.SourceSizeBytes-rep.ImportedNetBytes()) * 100 / float64(rep.SourceSizeBytes)
				if pct > 0 {
					savings = fmt.Sprintf("（瘦身 %.1f%%）", pct)
				}
			}
			a.migrateMsg.Set(fmt.Sprintf(
				"迁移完成！扫描 %d 条 · 新增 %d 条（文本 %d / 图片 %d / 文件 %d）\n跳过：纯富文本 %d / 巨图或超大 %d / 重复 %d / 空 %d / 错误 %d\n原库体积：%s → 新增占用：%s %s",
				rep.ScannedItems, rep.ImportedTotal(), rep.ImportedText, rep.ImportedImages, rep.ImportedFiles,
				rep.SkippedRichText, rep.SkippedTooLarge, rep.SkippedDuplicate, rep.SkippedEmpty, rep.Errors,
				formatBytes(rep.SourceSizeBytes), formatBytes(rep.ImportedNetBytes()), savings,
			))
		})
	}()
}

func settingsSection(title string, body func()) {
	ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
		ui.Text(title).Style(s.Of(s.FontSize(12), s.FontWeight(s.Semibold)))
		body()
	})
}

func searchModeLabel(m string) string {
	if m == config.SearchExact {
		return "精确匹配"
	}
	return "模糊匹配"
}

func sortLabel(v string) string {
	switch v {
	case config.SortFirstCopied:
		return "首次复制"
	case config.SortCopyCount:
		return "复制次数"
	default:
		return "最近复制"
	}
}

func sortValue(l string) string {
	switch l {
	case "首次复制":
		return config.SortFirstCopied
	case "复制次数":
		return config.SortCopyCount
	default:
		return config.SortLastCopied
	}
}

func themeLabel(v string) string {
	switch v {
	case config.ThemeLight:
		return "浅色"
	case config.ThemeDark:
		return "深色"
	default:
		return "跟随系统"
	}
}

func themeValue(l string) string {
	switch l {
	case "浅色":
		return config.ThemeLight
	case "深色":
		return config.ThemeDark
	default:
		return config.ThemeSystem
	}
}

func popupLabel(v string) string {
	switch v {
	case config.PopupCenter:
		return "屏幕居中"
	case config.PopupStatusItem:
		return "状态栏下方"
	case config.PopupLast:
		return "上次位置"
	default:
		return "光标附近"
	}
}

func popupValue(l string) string {
	switch l {
	case "屏幕居中":
		return config.PopupCenter
	case "状态栏下方":
		return config.PopupStatusItem
	case "上次位置":
		return config.PopupLast
	default:
		return config.PopupCursor
	}
}

func pinPosLabel(v string) string {
	if v == config.PinBottom {
		return "列表底部"
	}
	return "列表顶部"
}

func pinPosValue(l string) string {
	if l == "列表底部" {
		return config.PinBottom
	}
	return config.PinTop
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// Keep unused permissionflow reference valid if stubbed on non-darwin.
var _ = permissionflow.Accessibility
