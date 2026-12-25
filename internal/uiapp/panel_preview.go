package uiapp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sfsymbols"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"goclip/internal/model"
)

const (
	previewWidth  = 340
	previewHeight = 460
)

func (a *App) previewView() {
	c := ui.Current()
	a.applyTheme(c)
	vibrant := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		if vibrant.Get() {
			return s.Background(s.Transparent)
		}
		return s.Background(s.Palette.Background)
	}))

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(14), s.Gap(10))).Children(func() {
		ui.Show(func() bool { return a.previewItem.Get().ID == 0 }, func() {
			ui.Column().Style(s.Of(s.Grow(1), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
				ui.Text("选择条目以预览").Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
			})
		}, func() {
			// Header
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
				ui.Text(func() string {
					it := a.previewItem.Get()
					switch it.Kind {
					case model.KindImage:
						return fmt.Sprintf("图片 · %d×%d · %s", it.Width, it.Height, strings.ToUpper(it.BlobExt))
					case model.KindFiles:
						return fmt.Sprintf("文件 · %d 项", len(it.FilePaths))
					default:
						if it.HexColor != "" {
							return "颜色 · " + it.HexColor
						}
						txt := a.previewText.Get()
						lines := strings.Count(txt, "\n") + 1
						return fmt.Sprintf("纯文本 · %d 字符 · %d 行", len([]rune(txt)), lines)
					}
				}).Style(s.Of(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true)))
				ui.Text(func() string {
					it := a.previewItem.Get()
					if it.BlobSize > 0 {
						return formatBytes(it.BlobSize)
					}
					return ""
				}).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
			})

			ui.Divider()

			// Body content
			ui.Box().Style(s.Of(s.Grow(1), s.Height(0), s.Width(s.Fill))).Children(func() {
				ui.Show(func() bool { return a.previewItem.Get().Kind == model.KindImage }, func() {
					ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
						ui.Dynamic(func() {
							bmp := a.previewBitmap.Get()
							if bmp != nil {
								ui.Image(bmp).Fit(ui.Contain).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Radius(6)))
							} else {
								ui.Text("正在加载图片…").Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
							}
						})
					})
				})

				ui.Show(func() bool { return a.previewItem.Get().Kind == model.KindFiles }, func() {
					ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
						ui.Column().Style(s.Of(s.Gap(8), s.Width(s.Fill))).Children(func() {
							ui.Dynamic(func() {
								for _, p := range a.previewItem.Get().FilePaths {
									info, err := os.Stat(p)
									missing := err != nil
									sizeStr := ""
									if err == nil {
										if info.IsDir() {
											sizeStr = "文件夹"
										} else {
											sizeStr = formatBytes(info.Size())
										}
									}
									ui.Row().Style(s.Of(
										s.Padding(8, 10),
										s.Gap(8),
										s.Align(s.Center),
										s.Radius(8),
										s.Background(s.Palette.Surface.Alpha(0.7)),
									)).Children(func() {
										iconName := "doc"
										if err == nil && info.IsDir() {
											iconName = "folder"
										}
										sfsymbols.Symbol(iconName).Size(16).Color(s.Palette.TextMuted)
										ui.Column().Style(s.Of(s.Grow(1), s.Gap(2))).Children(func() {
											ui.Text(filepath.Base(p)).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true)))
											ui.Text(p).Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)))
										})
										if missing {
											ui.Text("已失效").Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.Danger)))
										} else if sizeStr != "" {
											ui.Text(sizeStr).Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
										}
									})
								}
							})
						})
					})
				})

				ui.Show(func() bool { return a.previewItem.Get().Kind == model.KindText }, func() {
					ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10))).Children(func() {
						ui.Dynamic(func() {
							hex := a.previewItem.Get().HexColor
							if hex == "" {
								return
							}
							if _, r, g, b, ok := model.ParseHexColor(hex); ok {
								ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10), s.Padding(10), s.Radius(8), s.Background(s.Palette.Surface.Alpha(0.6)))).Children(func() {
									ui.Box().Style(s.Of(s.Width(40), s.Height(40), s.Radius(8), s.Background(s.RGB(r, g, b)), s.BorderWidth(1), s.BorderColor(s.Palette.Border)))
									ui.Column().Style(s.Of(s.Gap(2))).Children(func() {
										ui.Text(hex).Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold)))
										ui.Text(fmt.Sprintf("RGB(%d, %d, %d)", r, g, b)).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
									})
								})
							}
						})
						ui.ScrollView().Style(s.Of(s.Grow(1), s.Height(0), s.Width(s.Fill))).Children(func() {
							ui.Text(a.previewText.Get).Style(s.Of(s.FontSize(12), s.LineHeight(1.45)))
						})
					})
				})
			})

			ui.Divider()

			// Metadata footer
			ui.Column().Style(s.Of(s.Gap(3))).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
					ui.Dynamic(func() {
						appPath := a.previewItem.Get().SourceAppPath
						if appPath == "" {
							return
						}
						if bmp := a.cache.AppIcon(appPath); bmp != nil {
							ui.Image(bmp).Style(s.Of(s.Width(14), s.Height(14), s.NoShrink(true)))
						}
					})
					ui.Text(func() string {
						it := a.previewItem.Get()
						name := it.SourceAppName
						if name == "" {
							name = it.SourceAppID
						}
						if name == "" {
							name = "未知来源"
						}
						return fmt.Sprintf("来源: %s · 复制 %d 次", name, it.CopyCount)
					}).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true)))
					ui.Show(func() bool { return a.previewItem.Get().IsPinned() }, func() {
						ui.Text(func() string { return "📌 ⌘" + a.previewItem.Get().PinKey }).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.Accent)))
					})
				})
				ui.Text(func() string {
					it := a.previewItem.Get()
					return fmt.Sprintf("首次: %s · 最近: %s", formatTime(it.FirstCopiedAt), formatTime(it.LastCopiedAt))
				}).Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
			})
		})
	})
}

func (a *App) loadPreviewData(it model.Item) {
	if it.ID == 0 {
		a.previewItem.Set(model.Item{})
		a.previewText.Set("")
		a.previewBitmap.Set(nil)
		a.cache.ClearPreview()
		return
	}
	a.previewItem.Set(it)
	switch it.Kind {
	case model.KindImage:
		a.previewText.Set("")
		a.previewBitmap.Set(nil)
		hash := it.BlobHash
		go func() {
			bmp := a.cache.PreviewBitmap(hash, func() ([]byte, error) {
				return a.store.ReadImageBlob(it)
			})
			a.postUI(func() {
				if a.previewItem.Peek().BlobHash == hash {
					a.previewBitmap.Set(bmp)
				}
			})
		}()
	case model.KindText:
		a.previewBitmap.Set(nil)
		a.cache.ClearPreview()
		if it.InlineText != "" {
			a.previewText.Set(truncatePreviewText(it.InlineText))
			return
		}
		a.previewText.Set("正在加载完整文本…")
		id := it.ID
		go func() {
			full, err := a.store.LoadFullText(it)
			if err != nil {
				full = "加载失败: " + err.Error()
			}
			a.postUI(func() {
				if a.previewItem.Peek().ID == id {
					a.previewText.Set(truncatePreviewText(full))
				}
			})
		}()
	default:
		a.previewText.Set("")
		a.previewBitmap.Set(nil)
		a.cache.ClearPreview()
	}
}

func truncatePreviewText(s string) string {
	const maxRunes = 16000
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "\n\n…（内容过长，预览已截断）"
}

func (a *App) positionPreviewPanel() {
	if a.previewPanel == nil || a.mainPanel == nil {
		return
	}
	mb := a.mainPanel.Bounds()
	area := mygo.Screen.DisplayNearestPoint(mygo.Point{
		X: mb.X + mb.Width/2,
		Y: mb.Y + mb.Height/2,
	}).WorkArea

	const gap = 8
	x := mb.X + mb.Width + gap
	if x+previewWidth > area.X+area.Width {
		x = mb.X - previewWidth - gap
	}
	x = max(area.X, min(x, area.X+max(0, area.Width-previewWidth)))
	y := max(area.Y, min(mb.Y, area.Y+max(0, area.Height-previewHeight)))
	a.previewPanel.SetPosition(x, y)
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04:05")
	}
	return t.Format("01-02 15:04")
}
