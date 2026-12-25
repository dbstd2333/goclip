package migrate

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"goclip/internal/config"
	"goclip/internal/store"
)

const (
	coreDataEpochOffset = 978307200 // seconds between 1970-01-01 and 2001-01-01
	utFileURL           = "public.file-url"
	utString            = "public.utf8-plain-text"
	utPNG               = "public.png"
	utJPEG              = "public.jpeg"
	utHEIC              = "public.heic"
	utTIFF              = "public.tiff"
	utRTF               = "public.rtf"
	utHTML              = "public.html"
)

// MigrationReport summarizes the outcome and storage savings of a Maccy import.
type MigrationReport struct {
	SourcePath       string
	SourceSizeBytes  int64
	ScannedItems     int
	ImportedText     int
	ImportedImages   int
	ImportedFiles    int
	SkippedRichText  int
	SkippedTooLarge  int
	SkippedDuplicate int
	SkippedEmpty     int
	Errors           int
	BeforeTotalBytes int64
	AfterTotalBytes  int64
}

// ImportedTotal returns the count of newly imported items.
func (r MigrationReport) ImportedTotal() int {
	return r.ImportedText + r.ImportedImages + r.ImportedFiles
}

// ImportedNetBytes returns the disk delta added to goclip's store.
func (r MigrationReport) ImportedNetBytes() int64 {
	if r.AfterTotalBytes < r.BeforeTotalBytes {
		return 0
	}
	return r.AfterTotalBytes - r.BeforeTotalBytes
}

// DefaultMaccyDBPath returns ~/Library/Application Support/Maccy/Storage.sqlite.
func DefaultMaccyDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "Maccy", "Storage.sqlite")
}

type maccyContent struct {
	typ   string
	value []byte
}

type maccyItem struct {
	pk            int64
	application   string
	firstCopiedAt time.Time
	lastCopiedAt  time.Time
	copyCount     int
	pin           string
	contents      []maccyContent
}

// ImportMaccy opens a Maccy SwiftData/CoreData SQLite database strictly read-only,
// converts lightweight items (text, images without redundant TIFF, file lists),
// skips pure RTF/HTML items, and idempotently upserts them into dst.
func ImportMaccy(sourcePath string, dst *store.Store, maxHistory int, maxItemBytes int64, sortBy string) (MigrationReport, error) {
	report := MigrationReport{SourcePath: sourcePath}
	if sourcePath == "" {
		return report, errors.New("migrate: empty Maccy database path")
	}
	absPath, err := filepath.Abs(sourcePath)
	if err != nil {
		return report, fmt.Errorf("resolve maccy db path: %w", err)
	}
	report.SourcePath = absPath

	info, err := os.Stat(absPath)
	if err != nil {
		return report, fmt.Errorf("stat maccy db %s: %w", absPath, err)
	}
	report.SourceSizeBytes = info.Size()

	// Include companion WAL size when computing original Maccy footprint.
	if walInfo, wErr := os.Stat(absPath + "-wal"); wErr == nil {
		report.SourceSizeBytes += walInfo.Size()
	}

	if maxItemBytes <= 0 {
		maxItemBytes = config.MaxItemBytes
	}

	beforeStats, _ := dst.Stats()
	report.BeforeTotalBytes = beforeStats.TotalBytes()

	dsn := (&url.URL{
		Scheme:   "file",
		Path:     absPath,
		RawQuery: "mode=ro&immutable=1",
	}).String()

	srcDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return report, fmt.Errorf("open maccy db read-only: %w", err)
	}
	defer func() { _ = srcDB.Close() }()

	items, err := readMaccyItems(srcDB)
	if err != nil {
		return report, err
	}
	report.ScannedItems = len(items)

	for _, mi := range items {
		importOne(mi, dst, maxHistory, maxItemBytes, sortBy, &report)
	}

	afterStats, _ := dst.Stats()
	report.AfterTotalBytes = afterStats.TotalBytes()
	return report, nil
}

func readMaccyItems(db *sql.DB) ([]maccyItem, error) {
	cols, err := tableColumns(db, "ZHISTORYITEM")
	if err != nil {
		return nil, fmt.Errorf("inspect ZHISTORYITEM: %w", err)
	}
	if !cols["Z_PK"] {
		return nil, errors.New("migrate: source database does not contain Maccy ZHISTORYITEM table")
	}

	selectCol := func(name, fallback string) string {
		if cols[name] {
			return name
		}
		return fallback
	}

	query := fmt.Sprintf(
		`SELECT Z_PK,
		        COALESCE(%s, ''),
		        COALESCE(%s, 0),
		        COALESCE(%s, 0),
		        COALESCE(%s, 1),
		        COALESCE(%s, '')
		 FROM ZHISTORYITEM
		 ORDER BY %s ASC`,
		selectCol("ZAPPLICATION", "''"),
		selectCol("ZFIRSTCOPIEDAT", "0"),
		selectCol("ZLASTCOPIEDAT", "0"),
		selectCol("ZNUMBEROFCOPIES", "1"),
		selectCol("ZPIN", "''"),
		selectCol("ZLASTCOPIEDAT", "Z_PK"),
	)

	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("query ZHISTORYITEM: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]maccyItem, 0, 128)
	byPK := make(map[int64]int, 128)
	for rows.Next() {
		var mi maccyItem
		var firstRaw, lastRaw float64
		if err := rows.Scan(&mi.pk, &mi.application, &firstRaw, &lastRaw, &mi.copyCount, &mi.pin); err != nil {
			return nil, fmt.Errorf("scan ZHISTORYITEM: %w", err)
		}
		mi.firstCopiedAt = coreDataTime(firstRaw)
		mi.lastCopiedAt = coreDataTime(lastRaw)
		if mi.copyCount <= 0 {
			mi.copyCount = 1
		}
		byPK[mi.pk] = len(items)
		items = append(items, mi)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	cCols, err := tableColumns(db, "ZHISTORYITEMCONTENT")
	if err != nil {
		return nil, fmt.Errorf("inspect ZHISTORYITEMCONTENT: %w", err)
	}
	itemFK := "ZITEM"
	if !cCols[itemFK] {
		for k := range cCols {
			if strings.HasSuffix(k, "_ITEM") || strings.Contains(k, "HISTORYITEM") {
				itemFK = k
				break
			}
		}
	}
	cQuery := fmt.Sprintf(
		`SELECT %s, COALESCE(ZTYPE, ''), ZVALUE FROM ZHISTORYITEMCONTENT WHERE %s IS NOT NULL`,
		itemFK, itemFK,
	)
	cRows, err := db.Query(cQuery)
	if err != nil {
		return nil, fmt.Errorf("query ZHISTORYITEMCONTENT: %w", err)
	}
	defer func() { _ = cRows.Close() }()

	for cRows.Next() {
		var fk int64
		var typ string
		var val []byte
		if err := cRows.Scan(&fk, &typ, &val); err != nil {
			return nil, fmt.Errorf("scan ZHISTORYITEMCONTENT: %w", err)
		}
		idx, ok := byPK[fk]
		if !ok {
			continue
		}
		items[idx].contents = append(items[idx].contents, maccyContent{typ: typ, value: val})
	}
	return items, cRows.Err()
}

func importOne(mi maccyItem, dst *store.Store, maxHistory int, maxItemBytes int64, sortBy string, report *MigrationReport) {
	if len(mi.contents) == 0 {
		report.SkippedEmpty++
		return
	}

	var filePaths []string
	var pngData, jpegData, heicData, tiffData []byte
	var plainText []byte
	hasRich := false

	for _, c := range mi.contents {
		switch c.typ {
		case utFileURL:
			if p := decodeFileURL(c.value); p != "" {
				filePaths = append(filePaths, p)
			}
		case utPNG:
			if len(c.value) > 0 && len(pngData) == 0 {
				pngData = c.value
			}
		case utJPEG:
			if len(c.value) > 0 && len(jpegData) == 0 {
				jpegData = c.value
			}
		case utHEIC:
			if len(c.value) > 0 && len(heicData) == 0 {
				heicData = c.value
			}
		case utTIFF:
			if len(c.value) > 0 && len(tiffData) == 0 {
				tiffData = c.value
			}
		case utString:
			if len(c.value) > 0 && len(plainText) == 0 {
				plainText = c.value
			}
		case utRTF, utHTML:
			hasRich = true
		}
	}

	appName := prettyAppName(mi.application)

	// Priority 1: File lists.
	if len(filePaths) > 0 {
		_, dedup, err := dst.UpsertFiles(store.FilesInput{
			Paths:         filePaths,
			SourceAppID:   mi.application,
			SourceAppName: appName,
			PinKey:        mi.pin,
			FirstCopiedAt: mi.firstCopiedAt,
			LastCopiedAt:  mi.lastCopiedAt,
			CopyCount:     mi.copyCount,
		}, maxHistory, sortBy)
		if err != nil {
			report.Errors++
			return
		}
		if dedup {
			report.SkippedDuplicate++
		} else {
			report.ImportedFiles++
		}
		return
	}

	// Priority 2: Images (prefer compressed formats; drop redundant TIFF).
	var imgBytes []byte
	var imgExt string
	switch {
	case len(pngData) > 0:
		imgBytes, imgExt = pngData, "png"
	case len(jpegData) > 0:
		imgBytes, imgExt = jpegData, "jpg"
	case len(heicData) > 0:
		imgBytes, imgExt = heicData, "heic"
	case len(tiffData) > 0:
		imgBytes, imgExt = tiffData, "tiff"
	}
	if len(imgBytes) > 0 {
		if int64(len(imgBytes)) > maxItemBytes {
			report.SkippedTooLarge++
			return
		}
		_, dedup, err := dst.UpsertImage(store.ImageInput{
			Data:          imgBytes,
			Ext:           imgExt,
			SourceAppID:   mi.application,
			SourceAppName: appName,
			PinKey:        mi.pin,
			FirstCopiedAt: mi.firstCopiedAt,
			LastCopiedAt:  mi.lastCopiedAt,
			CopyCount:     mi.copyCount,
			MaxBytes:      maxItemBytes,
		}, maxHistory, sortBy)
		if err != nil {
			if errors.Is(err, store.ErrTooLarge) {
				report.SkippedTooLarge++
			} else {
				report.Errors++
			}
			return
		}
		if dedup {
			report.SkippedDuplicate++
		} else {
			report.ImportedImages++
		}
		return
	}

	// Priority 3: Plain text.
	if len(plainText) > 0 {
		text := string(plainText)
		if strings.TrimSpace(text) == "" {
			report.SkippedEmpty++
			return
		}
		if int64(len(plainText)) > maxItemBytes {
			report.SkippedTooLarge++
			return
		}
		_, dedup, err := dst.UpsertText(store.TextInput{
			Text:          text,
			SourceAppID:   mi.application,
			SourceAppName: appName,
			PinKey:        mi.pin,
			FirstCopiedAt: mi.firstCopiedAt,
			LastCopiedAt:  mi.lastCopiedAt,
			CopyCount:     mi.copyCount,
			MaxBytes:      maxItemBytes,
		}, maxHistory, sortBy)
		if err != nil {
			if errors.Is(err, store.ErrTooLarge) {
				report.SkippedTooLarge++
			} else {
				report.Errors++
			}
			return
		}
		if dedup {
			report.SkippedDuplicate++
		} else {
			report.ImportedText++
		}
		return
	}

	// Pure RTF/HTML items are explicitly skipped per PRD v1.0.
	if hasRich {
		report.SkippedRichText++
		return
	}
	report.SkippedEmpty++
}

func tableColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[strings.ToUpper(name)] = true
	}
	return cols, rows.Err()
}

func coreDataTime(sec float64) time.Time {
	if sec == 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return time.Now()
	}
	unixSec := sec + coreDataEpochOffset
	whole := math.Floor(unixSec)
	nsec := int64((unixSec - whole) * 1e9)
	return time.Unix(int64(whole), nsec)
}

func decodeFileURL(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	return u.Path
}

func prettyAppName(bundleID string) string {
	if bundleID == "" {
		return ""
	}
	parts := strings.Split(bundleID, ".")
	return parts[len(parts)-1]
}
