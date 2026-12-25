package config

import (
	"testing"
)

func TestConfigSaveLoadNormalize(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxHistorySize != 500 || !cfg.PasteByDefault || cfg.MaxItemBytes != 20<<20 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	cfg.MaxHistorySize = 99999
	cfg.PreviewDelayMs = 10
	cfg.ThumbHeight = 500
	cfg.SortBy = "invalid"
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.MaxHistorySize != MaxHistorySize {
		t.Fatalf("expected clamped max history %d, got %d", MaxHistorySize, loaded.MaxHistorySize)
	}
	if loaded.PreviewDelayMs != MinDelayMs {
		t.Fatalf("expected clamped delay %d, got %d", MinDelayMs, loaded.PreviewDelayMs)
	}
	if loaded.ThumbHeight != MaxThumbHeight {
		t.Fatalf("expected clamped thumb height %d, got %d", MaxThumbHeight, loaded.ThumbHeight)
	}
	if loaded.SortBy != SortLastCopied {
		t.Fatalf("expected default sort, got %q", loaded.SortBy)
	}
}
