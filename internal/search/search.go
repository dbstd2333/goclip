package search

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"goclip/internal/config"
	"goclip/internal/model"
)

// MatchResult pairs a filtered Item with its ranking score and matched rune indices
// within the display title string (used for highlight rendering).
type MatchResult struct {
	Item         model.Item
	Score        int
	MatchIndices []int
}

// Options controls filtering, matching mode, and pinned section ordering.
type Options struct {
	Query              string
	Tab                model.FilterTab
	Mode               string // config.SearchFuzzy | config.SearchExact
	PinPosition        string // config.PinTop | config.PinBottom
	ShowSpecialSymbols bool
}

// Filter filters and orders items into pinned and unpinned sections according to opts.
// It returns pinned, unpinned, and combined slices so the UI can render headers and
// bind Cmd+1..9 strictly to unpinned rows.
func Filter(items []model.Item, opts Options) (combined []MatchResult, pinnedCount int) {
	q := strings.TrimSpace(opts.Query)
	qLower := strings.ToLower(q)
	exact := opts.Mode == config.SearchExact

	var pinned []MatchResult
	var unpinned []MatchResult

	for _, it := range items {
		if !opts.Tab.MatchesKind(it.Kind) {
			continue
		}
		var res MatchResult
		res.Item = it
		if qLower != "" {
			title := it.DisplayTitle(opts.ShowSpecialSymbols)
			score, indices, ok := matchItem(it, title, qLower, exact)
			if !ok {
				continue
			}
			res.Score = score
			res.MatchIndices = indices
		}
		if it.IsPinned() {
			pinned = append(pinned, res)
		} else {
			unpinned = append(unpinned, res)
		}
	}

	if qLower != "" {
		sortByScore := func(a, b MatchResult) int {
			if c := cmp.Compare(b.Score, a.Score); c != 0 {
				return c
			}
			return b.Item.LastCopiedAt.Compare(a.Item.LastCopiedAt)
		}
		slices.SortStableFunc(pinned, sortByScore)
		slices.SortStableFunc(unpinned, sortByScore)
	}

	combined = make([]MatchResult, 0, len(pinned)+len(unpinned))
	if opts.PinPosition == config.PinBottom {
		combined = append(combined, unpinned...)
		combined = append(combined, pinned...)
	} else {
		combined = append(combined, pinned...)
		combined = append(combined, unpinned...)
	}
	return combined, len(pinned)
}

func matchItem(it model.Item, displayTitle, qLower string, exact bool) (score int, titleIndices []int, ok bool) {
	if s, idx, matched := matchText(displayTitle, qLower, exact); matched {
		return s + 100, idx, true
	}
	switch it.Kind {
	case model.KindText:
		if it.InlineText != "" && it.InlineText != displayTitle {
			if s, _, matched := matchText(it.InlineText, qLower, exact); matched {
				return s, nil, true
			}
		}
	case model.KindFiles:
		for _, p := range it.FilePaths {
			base := filepath.Base(p)
			if s, _, matched := matchText(base, qLower, exact); matched {
				return s + 50, nil, true
			}
			if s, _, matched := matchText(p, qLower, exact); matched {
				return s + 20, nil, true
			}
		}
	case model.KindImage:
		meta := strings.TrimSpace(it.SourceAppName + " " + it.BlobExt + " " + it.Title)
		if s, _, matched := matchText(meta, qLower, exact); matched {
			return s + 30, nil, true
		}
	}
	if it.SourceAppName != "" {
		if s, _, matched := matchText(it.SourceAppName, qLower, exact); matched {
			return s, nil, true
		}
	}
	return 0, nil, false
}

func matchText(text, qLower string, exact bool) (score int, indices []int, ok bool) {
	if exact {
		return exactMatch(text, qLower)
	}
	return fuzzyMatch(text, qLower)
}

func exactMatch(text, qLower string) (score int, indices []int, ok bool) {
	lower := strings.ToLower(text)
	pos := strings.Index(lower, qLower)
	if pos < 0 {
		return 0, nil, false
	}
	startRune := utf8.RuneCountInString(lower[:pos])
	qLen := utf8.RuneCountInString(qLower)
	indices = make([]int, qLen)
	for i := range qLen {
		indices[i] = startRune + i
	}
	score = 500 - min(pos, 200)
	if pos == 0 {
		score += 300
	}
	return score, indices, true
}

func fuzzyMatch(text, qLower string) (score int, indices []int, ok bool) {
	// Fast substring boost first.
	if s, idx, matched := exactMatch(text, qLower); matched {
		return s + 200, idx, true
	}

	tRunes := []rune(text)
	qRunes := []rune(qLower)
	if len(qRunes) == 0 {
		return 0, nil, true
	}
	indices = make([]int, 0, len(qRunes))

	ti := 0
	prev := -2
	for _, qr := range qRunes {
		found := -1
		for ; ti < len(tRunes); ti++ {
			if unicode.ToLower(tRunes[ti]) == qr {
				found = ti
				ti++
				break
			}
		}
		if found < 0 {
			return 0, nil, false
		}
		indices = append(indices, found)
		score += 10
		if found == 0 {
			score += 25
		} else if isWordBoundary(tRunes[found-1]) {
			score += 18
		}
		if found == prev+1 {
			score += 15
		} else if prev >= 0 {
			score -= min(found-prev-1, 8)
		}
		prev = found
	}
	return score, indices, true
}

func isWordBoundary(r rune) bool {
	return unicode.IsSpace(r) || r == '_' || r == '-' || r == '/' || r == '.' || r == '\\' || r == ':'
}

// HighlightRun segments s into alternating unmatched/matched spans according to rune indices.
type Span struct {
	Text    string
	Matched bool
}

// HighlightSpans splits s into runs for rich-text match highlighting.
func HighlightSpans(s string, matchIndices []int) []Span {
	if len(matchIndices) == 0 || s == "" {
		return []Span{{Text: s, Matched: false}}
	}
	runes := []rune(s)
	matched := make(map[int]bool, len(matchIndices))
	for _, idx := range matchIndices {
		if idx >= 0 && idx < len(runes) {
			matched[idx] = true
		}
	}
	var spans []Span
	start := 0
	cur := matched[0]
	for i := 1; i < len(runes); i++ {
		m := matched[i]
		if m != cur {
			spans = append(spans, Span{Text: string(runes[start:i]), Matched: cur})
			start = i
			cur = m
		}
	}
	spans = append(spans, Span{Text: string(runes[start:]), Matched: cur})
	return spans
}
