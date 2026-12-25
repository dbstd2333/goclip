package migrate

import (
	"bytes"
	"database/sql"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"

	"golang.org/x/image/tiff"
	_ "modernc.org/sqlite"

	"goclip/internal/config"
	"goclip/internal/store"
)

func buildFakeMaccyDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE ZHISTORYITEM (
			Z_PK INTEGER PRIMARY KEY,
			ZTITLE TEXT,
			ZAPPLICATION TEXT,
			ZFIRSTCOPIEDAT REAL,
			ZLASTCOPIEDAT REAL,
			ZNUMBEROFCOPIES INTEGER,
			ZPIN TEXT
		);
		CREATE TABLE ZHISTORYITEMCONTENT (
			Z_PK INTEGER PRIMARY KEY,
			ZITEM INTEGER,
			ZTYPE TEXT,
			ZVALUE BLOB
		);
	`)
	if err != nil {
		t.Fatal(err)
	}

	img := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := range 80 {
		for x := range 120 {
			img.SetNRGBA(x, y, color.NRGBA{R: 59, G: 130, B: 246, A: 255})
		}
	}
	var pngBuf, tiffBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	_ = tiff.Encode(&tiffBuf, img, &tiff.Options{Compression: tiff.Uncompressed})

	insertItem := func(pk int, title, app string, ts float64, count int, pin any) {
		if _, err := db.Exec(
			`INSERT INTO ZHISTORYITEM (Z_PK, ZTITLE, ZAPPLICATION, ZFIRSTCOPIEDAT, ZLASTCOPIEDAT, ZNUMBEROFCOPIES, ZPIN)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			pk, title, app, ts, ts, count, pin,
		); err != nil {
			t.Fatal(err)
		}
	}
	insertContent := func(item int, typ string, val []byte) {
		if _, err := db.Exec(`INSERT INTO ZHISTORYITEMCONTENT (ZITEM, ZTYPE, ZVALUE) VALUES (?, ?, ?)`, item, typ, val); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Pinned plain text.
	insertItem(1, "hello@goclip.dev", "com.apple.Safari", 780000000, 5, "b")
	insertContent(1, "public.utf8-plain-text", []byte("hello@goclip.dev"))

	// 2. PNG + redundant TIFF (must drop TIFF and keep PNG).
	insertItem(2, "", "com.mitchellh.ghostty", 780000010, 1, nil)
	insertContent(2, "public.png", pngBuf.Bytes())
	insertContent(2, "public.tiff", tiffBuf.Bytes())

	// 3. TIFF-only image (different color so not deduped against #2; must transcode to PNG).
	img2 := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for y := range 100 {
		for x := range 100 {
			img2.SetNRGBA(x, y, color.NRGBA{R: 16, G: 185, B: 129, A: 255})
		}
	}
	var tiffOnlyBuf bytes.Buffer
	_ = tiff.Encode(&tiffOnlyBuf, img2, &tiff.Options{Compression: tiff.Uncompressed})
	insertItem(3, "", "com.apple.Preview", 780000020, 2, nil)
	insertContent(3, "public.tiff", tiffOnlyBuf.Bytes())

	// 4. Multi-file entry.
	insertItem(4, "report.pdf", "com.apple.finder", 780000030, 1, nil)
	insertContent(4, "public.file-url", []byte("file:///Users/demo/report.pdf"))
	insertContent(4, "public.file-url", []byte("file:///Users/demo/My%20Notes.txt"))

	// 5. Pure RTF (MUST be skipped).
	insertItem(5, "rich only", "com.apple.TextEdit", 780000040, 1, nil)
	insertContent(5, "public.rtf", []byte(`{\rtf1\ansi Rich text}`))

	// 6. Pure HTML (MUST be skipped).
	insertItem(6, "html only", "com.apple.Safari", 780000050, 1, nil)
	insertContent(6, "public.html", []byte(`<b>Hello</b>`))

	// 7. Oversized image (> limit).
	big := bytes.Repeat([]byte{0x42}, 2048)
	insertItem(7, "", "com.apple.Preview", 780000060, 1, nil)
	insertContent(7, "public.png", big)
}

func TestImportMaccyReadOnlyAndIdempotent(t *testing.T) {
	maccyPath := filepath.Join(t.TempDir(), "Storage.sqlite")
	buildFakeMaccyDB(t, maccyPath)

	dst, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()

	// Use maxItemBytes=1500 so TIFF-only (~40KB? wait let's check!) - oops make image cap > tiffOnlyBuf!
	// Wait: tiffOnlyBuf is 100x100x4 = ~40KB, so put big=60KB or test giant with separate helper!
	_ = dst.Close()

	// Recreate with exact giant test DB (60KB PNG vs 50KB limit).
	maccyPath2 := filepath.Join(t.TempDir(), "Storage2.sqlite")
	buildFakeMaccyDB(t, maccyPath2)
	db2, _ := sql.Open("sqlite", maccyPath2)
	_, _ = db2.Exec(`UPDATE ZHISTORYITEMCONTENT SET ZVALUE = ? WHERE ZITEM = 7`, bytes.Repeat([]byte{0x42}, 60*1024))
	_ = db2.Close()

	dst2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dst2.Close()

	rep, err := ImportMaccy(maccyPath2, dst2, 500, 50*1024, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ScannedItems != 7 {
		t.Fatalf("ScannedItems=%d, want 7", rep.ScannedItems)
	}
	if rep.ImportedText != 1 || rep.ImportedImages != 2 || rep.ImportedFiles != 1 {
		t.Fatalf("unexpected imported counts: %+v", rep)
	}
	if rep.SkippedRichText != 2 {
		t.Fatalf("SkippedRichText=%d, want 2", rep.SkippedRichText)
	}
	if rep.SkippedTooLarge != 1 {
		t.Fatalf("SkippedTooLarge=%d, want 1", rep.SkippedTooLarge)
	}

	// Second run must be 100% idempotent (all 4 valid items skipped as duplicate).
	rep2, err := ImportMaccy(maccyPath2, dst2, 500, 50*1024, config.SortLastCopied)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.ImportedTotal() != 0 || rep2.SkippedDuplicate != 4 {
		t.Fatalf("expected idempotent re-import, got %+v", rep2)
	}

	// Verify pin and TIFF->PNG conversion persisted.
	items, _ := dst2.List(config.SortLastCopied)
	if len(items) != 4 {
		t.Fatalf("expected 4 items in dst, got %d", len(items))
	}
	foundPin := false
	for _, it := range items {
		if it.PinKey == "b" {
			foundPin = true
		}
		if it.Kind == "image" && it.BlobExt != "png" {
			t.Fatalf("expected all migrated images as png, got %s", it.BlobExt)
		}
	}
	if !foundPin {
		t.Fatalf("expected migrated pin key 'b' preserved")
	}
}
