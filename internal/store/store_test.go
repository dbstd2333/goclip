package store

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"goclip/internal/config"
	"goclip/internal/model"
)

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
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

func makeTestTIFF(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, img, &tiff.Options{Compression: tiff.Uncompressed}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStoreDedupPinTrimAndBlobCleanup(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Text dedup + hex color.
	it1, dedup, err := st.UpsertText(TextInput{Text: "#3b82f6", SourceAppName: "Figma"}, 5, config.SortLastCopied)
	if err != nil || dedup {
		t.Fatalf("first insert: err=%v dedup=%v", err, dedup)
	}
	if it1.HexColor != "#3B82F6" {
		t.Fatalf("expected #3B82F6, got %q", it1.HexColor)
	}
	it1b, dedup, err := st.UpsertText(TextInput{Text: "#3b82f6", SourceAppName: "Ghostty"}, 5, config.SortLastCopied)
	if err != nil || !dedup || it1b.CopyCount != 2 {
		t.Fatalf("dedup failed: err=%v dedup=%v count=%d", err, dedup, it1b.CopyCount)
	}

	// Pin survives trim.
	pinKey, err := st.TogglePin(it1.ID)
	if err != nil || pinKey == "" {
		t.Fatalf("toggle pin: err=%v key=%q", err, pinKey)
	}

	// Image TIFF transcode to PNG + blob/thumb cleanup on delete.
	rawTIFF := makeTestTIFF(t, 240, 120, color.NRGBA{R: 20, G: 140, B: 220, A: 255})
	imgItem, dedup, err := st.UpsertImage(ImageInput{Data: rawTIFF, Ext: "tiff", SourceAppName: "Preview"}, 5, config.SortLastCopied)
	if err != nil || dedup {
		t.Fatalf("image upsert: err=%v dedup=%v", err, dedup)
	}
	if imgItem.BlobExt != "png" || imgItem.Width != 240 || imgItem.Height != 120 {
		t.Fatalf("unexpected image metadata: ext=%s %dx%d", imgItem.BlobExt, imgItem.Width, imgItem.Height)
	}
	if imgItem.BlobSize >= int64(len(rawTIFF)) {
		t.Fatalf("expected PNG smaller than uncompressed TIFF (%d >= %d)", imgItem.BlobSize, len(rawTIFF))
	}
	if thumb, err := st.ReadThumb(*imgItem); err != nil || len(thumb) == 0 {
		t.Fatalf("read thumb failed: err=%v len=%d", err, len(thumb))
	}
	if err := st.Delete(imgItem.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReadImageBlob(*imgItem); err == nil {
		t.Fatal("expected image blob deleted after ref_count reached 0")
	}

	// Giant text > max limit skipped.
	bigText := strings.Repeat("A", 1024)
	if _, _, err := st.UpsertText(TextInput{Text: bigText, MaxBytes: 512}, 5, config.SortLastCopied); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}

	// Large text (>64 KiB) externalized to blob and read back on demand.
	largeBody := strings.Repeat("hello-goclip-line\n", 4500) // ~81 KiB
	largeItem, _, err := st.UpsertText(TextInput{Text: largeBody}, 5, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if largeItem.InlineText != "" || largeItem.BlobHash == "" {
		t.Fatalf("expected >64 KiB text externalized, got inline=%d blob=%q", len(largeItem.InlineText), largeItem.BlobHash)
	}
	gotFull, err := st.LoadFullText(*largeItem)
	if err != nil || gotFull != largeBody {
		t.Fatalf("LoadFullText mismatch: err=%v len=%d want=%d", err, len(gotFull), len(largeBody))
	}

	// Trim enforces maxHistory on unpinned items while preserving pinned item.
	for i := range 8 {
		_, _, err := st.UpsertText(TextInput{
			Text:          fmt.Sprintf("item-%d", i),
			LastCopiedAt:  time.Now().Add(time.Duration(i) * time.Millisecond),
			FirstCopiedAt: time.Now().Add(time.Duration(i) * time.Millisecond),
		}, 5, config.SortLastCopied)
		if err != nil {
			t.Fatal(err)
		}
	}
	items, err := st.List(config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 6 { // 1 pinned + 5 unpinned
		t.Fatalf("expected 6 items (1 pinned + 5 unpinned), got %d", len(items))
	}

	// Orphan cleanup test.
	orphanPath := st.blobs.blobPath("deadbeef", "png")
	if err := os.MkdirAll(filepath.Dir(orphanPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanPath, []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, _, err := st.CleanupOrphans()
	if err != nil || removed != 1 {
		t.Fatalf("CleanupOrphans: removed=%d err=%v", removed, err)
	}
}

func TestStoreFilesAndClear(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	it, _, err := st.UpsertFiles(FilesInput{Paths: []string{"/tmp/a.pdf", "/tmp/b.png"}}, 500, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != model.KindFiles || !strings.Contains(it.Title, "a.pdf") || !strings.Contains(it.Title, "+1") {
		t.Fatalf("unexpected files item: %+v", it)
	}
	_, _ = st.TogglePin(it.ID)
	_, _, _ = st.UpsertText(TextInput{Text: "temporary"}, 500, config.SortLastCopied)

	deleted, err := st.Clear(false)
	if err != nil || deleted != 1 {
		t.Fatalf("Clear(false): deleted=%d err=%v", deleted, err)
	}
	items, _ := st.List(config.SortLastCopied)
	if len(items) != 1 || items[0].ID != it.ID {
		t.Fatalf("expected pinned files item kept, got %+v", items)
	}
}
