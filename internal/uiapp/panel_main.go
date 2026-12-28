package uiapp

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/plugins/sfsymbols"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"goclip/internal/config"
	"goclip/internal/model"
	"goclip/internal/search"
)

const (
	mainWidth  = 400
	mainHeight = 540
)

var (
	mainPageStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	searchBar     = s.Of(s.Direction(s.Horizontal), s.Padding(10, 12), s.Gap(8), s.Align(s.Center))
	searchInputSt = s.Of(s.Grow(1), s.FontSize(14), s.Background(s.Transparent), s.BorderColor(s.Transparent), s.Focused(s.BorderColor(s.Transparent)))
	filterBarSt   = s.Of(s.Direction(s.Horizontal), s.Padding(4, 10, 8, 10), s.Gap(6), s.Align(s.Center))
	listWrapSt    = s.Of(s.Grow(1), s.Height(0), s.Width(s.Fill))
	listSt        = s.Of(s.Grow(1), s.Padding(4, 6), s.Background(s.Transparent))
	footerSt      = s.Of(s.Direction(s.Horizontal), s.Padding(6, 12), s.Gap(8), s.Align(s.Center))
	rowBase       = s.Of(s.Direction(s.Horizontal), s.Padding(6, 8), s.Gap(8), s.Align(s.Center), s.Radius(7), s.Width(s.Fill))
	rowSelected   = s.Of(rowBase, s.Background(s.Palette.Accent.Alpha(0.85)), s.TextColor(s.Palette.AccentText))
	rowListStyle  = s.Of(s.Padding(1, 0), s.Background(s.Transparent))
)

func (a *App) mainView() {
	c := ui.Current()
	a.postMain = c.Post
	a.afterFn = c.After
	a.applyTheme(c)

	vibrant := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		if vibrant.Get() {
			return s.Background(s.Transparent)
		}
		return s.Background(s.Palette.Background)
	}))

	a.filtered = ui.NewMemoFunc(func() []search.MatchResult {
		cfg := a.cfgSig.Get()
		res, pinnedCnt := search.Filter(a.items.Get(), search.Options{
			Query:              a.query.Get(),
			Tab:                a.activeTab.Get(),
			Mode:               cfg.SearchMode,
			PinPosition:        cfg.PinPosition,
			ShowSpecialSymbols: cfg.ShowSpecialSymbols,
		})
		a.pinnedCount = pinnedCnt
		return res
	}, matchResultsEqual)

	ui.WatchFunc(a.filtered.Get, func(res, _ []search.MatchResult) {
		curID := a.chosenID.Peek()
		if len(res) == 0 {
			a.chosenID.Set(0)
			return
		}
		if slices.ContainsFunc(res, func(r search.MatchResult) bool { return r.Item.ID == curID }) {
			return
		}
		a.chosenID.Set(res[0].Item.ID)
	}, matchResultsEqual)

	// Window-level shortcuts act as fallback when focus is not inside TextInput.
	c.Root().OnKey(func(ev ui.KeyEvent) bool {
		return a.handleKey(ev.Mods, ev.Key)
	})

	ui.Column().Style(mainPageStyle).Children(func() {
		// Search Header
		ui.Row().Style(searchBar).Children(func() {
			sfsymbols.Symbol("magnifyingglass").Size(15).Color(s.Palette.TextMuted)
			ti := ui.TextInput(a.query).
				Placeholder("搜索剪贴板历史…")
			ti.Label("搜索剪贴板历史").
				Style(searchInputSt).
				OnKey(func(ev ui.KeyEvent) bool {
					if ti.Composing() {
						return false
					}
					return a.handleKey(ev.Mods, ev.Key)
				})
			a.searchInput = ti
			ui.Show(func() bool { return a.paused.Get() }, func() {
				ui.Badge("已暂停").Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.Warning)))
			})
			ui.Show(func() bool { return a.query.Get() != "" }, func() {
				ui.Button("清除").OnClick(func() {
					a.query.Set("")
					a.focusArea.Set(FocusSearchList)
					if a.searchInput != nil {
						a.searchInput.Focus()
					}
				}).Style(s.Of(s.FontSize(11), s.Padding(2, 6)))
			})
		})

		// Filter Tabs (全部 / 文本 / 图片 / 文件)
		ui.Row().Style(filterBarSt).Children(func() {
			for i := range model.FilterTabCount {
				tab := model.FilterTab(i)
				ui.Button(tab.Label()).
					Label("筛选:" + tab.Label()).
					Style(s.Dynamic(func() s.Attr {
						active := a.activeTab.Get() == tab
						barFocused := a.focusArea.Get() == FocusFilterBar
						base := s.Of(s.FontSize(11), s.Padding(3, 10), s.Radius(10))
						if active {
							if barFocused {
								return s.Of(base, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText), s.BorderWidth(1.5), s.BorderColor(s.Palette.Focus))
							}
							return s.Of(base, s.Background(s.Palette.Accent.Alpha(0.85)), s.TextColor(s.Palette.AccentText))
						}
						return s.Of(base, s.Background(s.Palette.Surface.Alpha(0.6)), s.TextColor(s.Palette.TextMuted))
					})).
					OnClick(func() {
						a.activeTab.Set(tab)
						a.focusArea.Set(FocusSearchList)
						a.selectFirst()
						if a.searchInput != nil {
							a.searchInput.Focus()
						}
						a.scheduleAutoPreview()
					})
			}
			ui.Spacer()
			ui.Text(func() string {
				return fmt.Sprintf("%d 条", len(a.filtered.Get()))
			}).Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
		})

		ui.Divider()

		// Optional notice banner (e.g. Accessibility missing degradation notice)
		ui.Show(func() bool { return a.noticeMsg.Get() != "" }, func() {
			ui.Row().Style(s.Of(s.Padding(6, 12), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.Warning.Alpha(0.16)))).Children(func() {
				ui.Text(a.noticeMsg.Get).Style(s.Of(s.FontSize(11), s.Grow(1), s.SingleLine(true)))
				ui.Show(func() bool { return a.needsAccessBanner.Get() }, func() {
					ui.Button("授权").OnClick(func() {
						a.requestAccessibilityGuide()
					}).Style(s.Of(s.FontSize(11), s.Padding(2, 8)))
				})
				ui.Button("×").Label("关闭提示").OnClick(func() {
					a.noticeMsg.Set("")
					a.needsAccessBanner.Set(false)
				}).Style(s.Of(s.FontSize(11), s.Padding(1, 5)))
			})
		})

		// Virtualized History List
		ui.Box().Style(listWrapSt).Children(func() {
			a.listEl = ui.List(a.filtered, func(r search.MatchResult) int64 { return r.Item.ID }, a.renderRow).
				Select(a.chosenID).
				RowHeight(float32(a.cfgSig.Peek().ThumbHeight + 12)).
				RowStyle(rowListStyle).
				RowLabel(func(r search.MatchResult) string { return r.Item.Title }).
				KeepAccent().
				KeepOffset(true).
				Style(listSt)

			ui.Show(func() bool { return len(a.filtered.Get()) == 0 }, func() {
				ui.Column().Style(s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6))).Children(func() {
					sfsymbols.Symbol("tray").Size(24).Color(s.Palette.TextMuted)
					ui.Text(func() string {
						if a.query.Get() != "" {
							return "未找到匹配的剪贴板记录"
						}
						return "暂无剪贴板历史"
					}).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
				})
			})
		})

		// Hideable Footer
		ui.Show(func() bool { return a.cfgSig.Get().ShowFooter }, func() {
			ui.Divider()
			ui.Row().Style(footerSt).Children(func() {
				ui.Button("清空").OnClick(func() {
					a.ClearHistory(false)
				}).Style(s.Of(s.FontSize(11), s.Padding(2, 8)))
				ui.Button("偏好设置 ⌘,").OnClick(a.OpenSettings).Style(s.Of(s.FontSize(11), s.Padding(2, 8)))
				ui.Spacer()
				ui.Text("↵ 粘贴  ⌥↵ 复制  ⌥P 置顶").Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
			})
		})
	})
}

func (a *App) renderRow(mr search.MatchResult, row ui.ListRow) {
	it := mr.Item
	cfg := a.cfgSig.Peek()
	displayTitle := it.DisplayTitle(cfg.ShowSpecialSymbols)

	el := ui.Row().
		Style(s.Dynamic(func() s.Attr {
			if row.Selected() {
				return rowSelected
			}
			return rowBase
		})).
		OnHover(func(in bool) {
			if in {
				a.resetTopOnReload = false
				a.chosenID.Set(it.ID)
				a.scheduleAutoPreview()
			}
		}).
		OnClick(func() {
			a.resetTopOnReload = false
			copyOnly := ui.Current().Modifiers()&ui.Alt != 0
			a.chosenID.Set(it.ID)
			a.activateItem(it, copyOnly)
		})

	el.Children(func() {
		// Optional source app icon
		if cfg.ShowAppIcons && it.SourceAppPath != "" {
			if bmp := a.cache.AppIcon(it.SourceAppPath); bmp != nil {
				ui.Image(bmp).Style(s.Of(s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(4)))
			}
		}

		// Kind visual indicator / thumbnail / hex color swatch
		switch it.Kind {
		case model.KindImage:
			thumbH := float32(cfg.ThumbHeight)
			bmp := a.cache.Thumbnail(it.BlobHash, func() ([]byte, error) {
				return a.store.ReadThumb(it)
			})
			if bmp != nil {
				ui.Image(bmp).Fit(ui.Contain).Style(s.Of(s.Width(thumbH*1.35), s.Height(thumbH), s.NoShrink(true), s.Radius(4)))
			} else {
				sfsymbols.Symbol("photo").Size(16).Color(s.Palette.TextMuted)
			}
		case model.KindFiles:
			sfsymbols.Symbol("doc").Size(15).Color(s.Palette.TextMuted)
		default:
			if cfg.ShowHexSwatch && it.HexColor != "" {
				if _, r, g, b, ok := model.ParseHexColor(it.HexColor); ok {
					ui.Box().Style(s.Of(
						s.Width(14), s.Height(14), s.NoShrink(true), s.Radius(4),
						s.Background(s.RGB(r, g, b)),
						s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					))
				}
			}
		}

		// Title with fuzzy match highlight spans
		if len(mr.MatchIndices) > 0 {
			spans := search.HighlightSpans(displayTitle, mr.MatchIndices)
			ui.RichText(func() {
				for _, sp := range spans {
					run := ui.Text(sp.Text)
					if sp.Matched {
						run.Style(s.Of(s.FontWeight(s.Bold)))
					}
				}
			}).Style(s.Of(s.Grow(1), s.FontSize(13), s.SingleLine(true)))
		} else {
			ui.Text(displayTitle).Style(s.Of(s.Grow(1), s.FontSize(13), s.SingleLine(true)))
		}

		// Right-side shortcut badge
		if it.IsPinned() {
			ui.Text("📌 ⌘"+it.PinKey).Style(s.Dynamic(func() s.Attr {
				if row.Selected() {
					return s.Of(s.FontSize(10), s.NoShrink(true), s.TextColor(s.Palette.AccentText))
				}
				return s.Of(s.FontSize(10), s.NoShrink(true), s.TextColor(s.Palette.Accent))
			}))
		} else {
			ui.Text(func() string {
				return a.unpinnedBadge(row.Index(), cfg.PinPosition)
			}).Style(s.Dynamic(func() s.Attr {
				if row.Selected() {
					return s.Of(s.FontSize(10), s.NoShrink(true), s.TextColor(s.Palette.AccentText.Alpha(0.9)))
				}
				return s.Of(s.FontSize(10), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
			}))
		}
	})
}

func (a *App) unpinnedBadge(rowIdx int, pinPos string) string {
	uIdx := rowIdx
	if pinPos != config.PinBottom {
		uIdx = rowIdx - a.pinnedCount
	}
	if uIdx >= 0 && uIdx < 9 {
		return fmt.Sprintf("⌘%d", uIdx+1)
	}
	return ""
}

func matchResultsEqual(a, b []search.MatchResult) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Item.ID != b[i].Item.ID ||
			a[i].Item.PinKey != b[i].Item.PinKey ||
			a[i].Item.Title != b[i].Item.Title ||
			a[i].Item.CopyCount != b[i].Item.CopyCount ||
			!slices.Equal(a[i].MatchIndices, b[i].MatchIndices) {
			return false
		}
	}
	return true
}
