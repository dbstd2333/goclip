package search

import (
	"testing"
	"time"

	"goclip/internal/config"
	"goclip/internal/model"
)

func TestFilterAndFuzzySearch(t *testing.T) {
	now := time.Now()
	items := []model.Item{
		{ID: 1, Kind: model.KindText, Title: "Visual Studio Code", InlineText: "Visual Studio Code", PinKey: "b", LastCopiedAt: now.Add(-10 * time.Minute)},
		{ID: 2, Kind: model.KindText, Title: "go test -race ./...", InlineText: "go test -race ./...", LastCopiedAt: now.Add(-2 * time.Minute)},
		{ID: 3, Kind: model.KindImage, Title: "1920×1080 · PNG", BlobExt: "png", SourceAppName: "Ghostty", LastCopiedAt: now.Add(-1 * time.Minute)},
		{ID: 4, Kind: model.KindFiles, Title: "report.pdf", FilePaths: []string{"/Users/demo/docs/report.pdf"}, LastCopiedAt: now},
	}

	// Tab filtering.
	res, pinned := Filter(items, Options{Tab: model.FilterImage, Mode: config.SearchFuzzy, PinPosition: config.PinTop})
	if len(res) != 1 || res[0].Item.ID != 3 || pinned != 0 {
		t.Fatalf("image filter got %+v pinned=%d", res, pinned)
	}

	// Pinned top vs bottom.
	res, pinned = Filter(items, Options{Tab: model.FilterAll, PinPosition: config.PinTop})
	if pinned != 1 || res[0].Item.ID != 1 {
		t.Fatalf("expected pinned first, got %+v pinned=%d", res, pinned)
	}
	res, _ = Filter(items, Options{Tab: model.FilterAll, PinPosition: config.PinBottom})
	if res[len(res)-1].Item.ID != 1 {
		t.Fatalf("expected pinned last, got %+v", res)
	}

	// Fuzzy match "vsc" hits Visual Studio Code with highlight indices.
	res, _ = Filter(items, Options{Tab: model.FilterAll, Query: "vsc", Mode: config.SearchFuzzy, PinPosition: config.PinTop})
	if len(res) != 1 || res[0].Item.ID != 1 || len(res[0].MatchIndices) != 3 {
		t.Fatalf("fuzzy vsc got %+v", res)
	}

	// Exact mode should not match "vsc".
	res, _ = Filter(items, Options{Tab: model.FilterAll, Query: "vsc", Mode: config.SearchExact, PinPosition: config.PinTop})
	if len(res) != 0 {
		t.Fatalf("exact vsc should miss, got %+v", res)
	}

	// Image matches source app name.
	res, _ = Filter(items, Options{Tab: model.FilterAll, Query: "ghost", Mode: config.SearchFuzzy, PinPosition: config.PinTop})
	if len(res) != 1 || res[0].Item.ID != 3 {
		t.Fatalf("source app search got %+v", res)
	}

	// Files match full path.
	res, _ = Filter(items, Options{Tab: model.FilterFiles, Query: "docs/rep", Mode: config.SearchExact, PinPosition: config.PinTop})
	if len(res) != 1 || res[0].Item.ID != 4 {
		t.Fatalf("file path search got %+v", res)
	}

	spans := HighlightSpans("Visual Studio Code", []int{0, 7, 14})
	if len(spans) < 4 || !spans[0].Matched || spans[0].Text != "V" {
		t.Fatalf("unexpected highlight spans: %+v", spans)
	}
}
