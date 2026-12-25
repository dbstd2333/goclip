package model

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ItemKind identifies the canonical lightweight payload category.
type ItemKind string

const (
	KindText  ItemKind = "text"
	KindImage ItemKind = "image"
	KindFiles ItemKind = "files"
)

// FilterTab represents the 4 filter tabs in the main panel header.
type FilterTab int

const (
	FilterAll FilterTab = iota
	FilterText
	FilterImage
	FilterFiles
)

const FilterTabCount = 4

// Label returns the localized Chinese tab label.
func (t FilterTab) Label() string {
	switch t {
	case FilterText:
		return "文本"
	case FilterImage:
		return "图片"
	case FilterFiles:
		return "文件"
	default:
		return "全部"
	}
}

// MatchesKind reports whether k passes this filter tab.
func (t FilterTab) MatchesKind(k ItemKind) bool {
	switch t {
	case FilterText:
		return k == KindText
	case FilterImage:
		return k == KindImage
	case FilterFiles:
		return k == KindFiles
	default:
		return true
	}
}

// InlineTextLimit is the maximum UTF-8 byte length stored directly in SQLite.
// Larger text payloads are stored in external content-addressed blobs.
const InlineTextLimit = 64 * 1024

// MaxTitleRunes caps single-line display summaries.
const MaxTitleRunes = 512

// Item holds lightweight clipboard metadata loaded into memory for the list view.
// Heavy image pixels and >64 KiB text bodies live exclusively on disk in blobs/.
type Item struct {
	ID            int64
	ContentHash   string
	Kind          ItemKind
	Title         string
	InlineText    string
	FilePaths     []string
	BlobHash      string
	BlobExt       string
	BlobSize      int64
	Width         int
	Height        int
	HexColor      string
	SourceAppID   string
	SourceAppName string
	SourceAppPath string
	PinKey        string
	FirstCopiedAt time.Time
	LastCopiedAt  time.Time
	CopyCount     int
}

// IsPinned reports whether the item is pinned.
func (it Item) IsPinned() bool {
	return it.PinKey != ""
}

// DisplayTitle formats Title according to showSpecialSymbols.
func (it Item) DisplayTitle(showSpecialSymbols bool) string {
	if it.Kind != KindText {
		return it.Title
	}
	if !showSpecialSymbols {
		return strings.TrimSpace(it.Title)
	}
	return FormatSpecialSymbols(it.Title)
}

// FormatSpecialSymbols renders leading/trailing spaces as '·', newlines as '⏎', tabs as '⇥'.
func FormatSpecialSymbols(s string) string {
	lead := 0
	for lead < len(s) && s[lead] == ' ' {
		lead++
	}
	trail := 0
	for trail < len(s)-lead && s[len(s)-1-trail] == ' ' {
		trail++
	}
	mid := s[lead : len(s)-trail]
	var b strings.Builder
	b.Grow(len(s) + 8)
	for range lead {
		b.WriteRune('·')
	}
	for _, r := range mid {
		switch r {
		case '\n':
			b.WriteRune('⏎')
		case '\r':
		case '\t':
			b.WriteRune('⇥')
		default:
			b.WriteRune(r)
		}
	}
	for range trail {
		b.WriteRune('·')
	}
	return b.String()
}

// MakeTitle constructs a safe, truncated summary string suitable for list rendering.
func MakeTitle(kind ItemKind, text string, files []string, width, height int, ext string) string {
	switch kind {
	case KindImage:
		upper := strings.ToUpper(strings.TrimPrefix(ext, "."))
		if upper == "" {
			upper = "IMG"
		}
		if width > 0 && height > 0 {
			return fmt.Sprintf("%d×%d · %s", width, height, upper)
		}
		return "图片 · " + upper
	case KindFiles:
		if len(files) == 0 {
			return "文件"
		}
		name := filepath.Base(files[0])
		if len(files) == 1 {
			return sanitizeTitle(name)
		}
		return fmt.Sprintf("%s (+%d 个文件)", sanitizeTitle(name), len(files)-1)
	default:
		return sanitizeTitle(text)
	}
}

// sanitizeTitle strips unsafe control/formatting scalars (preventing CoreText/shaper hangs)
// and truncates to MaxTitleRunes.
func sanitizeTitle(s string) string {
	var b strings.Builder
	b.Grow(min(len(s), MaxTitleRunes*2))
	count := 0
	for _, r := range s {
		if count >= MaxTitleRunes {
			break
		}
		if r == '\r' {
			continue
		}
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || r == '\uFFFD' || (r >= 0x200B && r <= 0x200F) || (r >= 0x202A && r <= 0x202E)) {
			continue
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

// ParseHexColor detects trimmed #RGB or #RRGGBB color strings.
// It returns the normalized uppercase #RRGGBB form and RGB bytes.
func ParseHexColor(s string) (normalized string, r, g, b uint8, ok bool) {
	t := strings.TrimSpace(s)
	if len(t) != 4 && len(t) != 7 {
		return "", 0, 0, 0, false
	}
	if t[0] != '#' {
		return "", 0, 0, 0, false
	}
	hexPart := t[1:]
	if len(hexPart) == 3 {
		hexPart = string([]byte{
			hexPart[0], hexPart[0],
			hexPart[1], hexPart[1],
			hexPart[2], hexPart[2],
		})
	}
	v, err := strconv.ParseUint(hexPart, 16, 24)
	if err != nil {
		return "", 0, 0, 0, false
	}
	r = uint8((v >> 16) & 0xFF)
	g = uint8((v >> 8) & 0xFF)
	b = uint8(v & 0xFF)
	return fmt.Sprintf("#%02X%02X%02X", r, g, b), r, g, b, true
}
