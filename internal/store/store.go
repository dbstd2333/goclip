package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"goclip/internal/config"
	"goclip/internal/model"
)

const dbFileName = "history.sqlite"

// Store persists clipboard metadata in SQLite (WAL) and large/binary content in BlobStore.
type Store struct {
	mu      sync.Mutex
	db      *sql.DB
	dbPath  string
	dataDir string
	blobs   *BlobStore
}

// TextInput describes a plain-text clipboard entry to upsert.
type TextInput struct {
	Text          string
	SourceAppID   string
	SourceAppName string
	SourceAppPath string
	PinKey        string
	FirstCopiedAt time.Time
	LastCopiedAt  time.Time
	CopyCount     int
	MaxBytes      int64
}

// ImageInput describes an image clipboard entry to upsert.
type ImageInput struct {
	Data          []byte
	Ext           string // "png", "jpg", "tiff", "gif", "webp"
	SourceAppID   string
	SourceAppName string
	SourceAppPath string
	PinKey        string
	FirstCopiedAt time.Time
	LastCopiedAt  time.Time
	CopyCount     int
	MaxBytes      int64
}

// FilesInput describes a file-list clipboard entry to upsert.
type FilesInput struct {
	Paths         []string
	SourceAppID   string
	SourceAppName string
	SourceAppPath string
	PinKey        string
	FirstCopiedAt time.Time
	LastCopiedAt  time.Time
	CopyCount     int
}

// StorageStats summarizes persisted item counts and disk footprint.
type StorageStats struct {
	ItemCount   int
	PinnedCount int
	SQLiteBytes int64
	BlobsBytes  int64
	ThumbsBytes int64
}

// TotalBytes returns the combined footprint across SQLite, blobs, and thumbnails.
func (s StorageStats) TotalBytes() int64 {
	return s.SQLiteBytes + s.BlobsBytes + s.ThumbsBytes
}

// Open initializes the SQLite database and blob directories under dataDir.
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir %s: %w", dataDir, err)
	}
	blobs, err := NewBlobStore(dataDir)
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dataDir, dbFileName)
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	// Single writer avoids SQLITE_BUSY contention inside the desktop app.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}
	return &Store{
		db:      db,
		dbPath:  dbPath,
		dataDir: dataDir,
		blobs:   blobs,
	}, nil
}

// Close closes the underlying SQLite database.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// UpsertText inserts or deduplicates a plain-text item.
func (s *Store) UpsertText(in TextInput, maxHistory int, sortBy string) (*model.Item, bool, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, false, errors.New("store: empty text")
	}
	maxBytes := in.MaxBytes
	if maxBytes <= 0 {
		maxBytes = config.MaxItemBytes
	}
	raw := []byte(in.Text)
	if int64(len(raw)) > maxBytes {
		return nil, false, ErrTooLarge
	}

	contentHash := "text:" + sha256Hex(raw)
	title := model.MakeTitle(model.KindText, in.Text, nil, 0, 0, "")
	hexColor, _, _, _, ok := model.ParseHexColor(in.Text)
	if !ok {
		hexColor = ""
	}

	var inlineText sql.NullString
	var blobInfo *BlobInfo
	if len(raw) <= model.InlineTextLimit {
		inlineText = sql.NullString{String: in.Text, Valid: true}
	} else {
		bi, err := s.blobs.WriteLargeText(raw, maxBytes)
		if err != nil {
			return nil, false, err
		}
		blobInfo = &bi
	}

	return s.upsertItem(upsertParams{
		contentHash:   contentHash,
		kind:          model.KindText,
		title:         title,
		inlineText:    inlineText,
		blob:          blobInfo,
		blobKind:      "text",
		hexColor:      hexColor,
		sourceAppID:   in.SourceAppID,
		sourceAppName: in.SourceAppName,
		sourceAppPath: in.SourceAppPath,
		pinKey:        in.PinKey,
		firstCopiedAt: in.FirstCopiedAt,
		lastCopiedAt:  in.LastCopiedAt,
		copyCount:     in.CopyCount,
	}, maxHistory, sortBy)
}

// UpsertImage stores or deduplicates an image item, transcoding TIFF to PNG.
func (s *Store) UpsertImage(in ImageInput, maxHistory int, sortBy string) (*model.Item, bool, error) {
	maxBytes := in.MaxBytes
	if maxBytes <= 0 {
		maxBytes = config.MaxItemBytes
	}
	bi, err := s.blobs.WriteImage(in.Data, in.Ext, maxBytes)
	if err != nil {
		return nil, false, err
	}
	contentHash := "image:" + bi.Hash
	title := model.MakeTitle(model.KindImage, "", nil, bi.Width, bi.Height, bi.Ext)
	return s.upsertItem(upsertParams{
		contentHash:   contentHash,
		kind:          model.KindImage,
		title:         title,
		blob:          &bi,
		blobKind:      "image",
		sourceAppID:   in.SourceAppID,
		sourceAppName: in.SourceAppName,
		sourceAppPath: in.SourceAppPath,
		pinKey:        in.PinKey,
		firstCopiedAt: in.FirstCopiedAt,
		lastCopiedAt:  in.LastCopiedAt,
		copyCount:     in.CopyCount,
	}, maxHistory, sortBy)
}

// UpsertFiles inserts or deduplicates an ordered list of local file paths.
func (s *Store) UpsertFiles(in FilesInput, maxHistory int, sortBy string) (*model.Item, bool, error) {
	clean := make([]string, 0, len(in.Paths))
	for _, p := range in.Paths {
		p = strings.TrimSpace(p)
		if p != "" {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return nil, false, errors.New("store: empty file list")
	}
	pathsJSON, err := json.Marshal(clean)
	if err != nil {
		return nil, false, fmt.Errorf("marshal file paths: %w", err)
	}
	contentHash := "files:" + sha256Hex(pathsJSON)
	title := model.MakeTitle(model.KindFiles, "", clean, 0, 0, "")
	return s.upsertItem(upsertParams{
		contentHash:   contentHash,
		kind:          model.KindFiles,
		title:         title,
		filePathsJSON: sql.NullString{String: string(pathsJSON), Valid: true},
		sourceAppID:   in.SourceAppID,
		sourceAppName: in.SourceAppName,
		sourceAppPath: in.SourceAppPath,
		pinKey:        in.PinKey,
		firstCopiedAt: in.FirstCopiedAt,
		lastCopiedAt:  in.LastCopiedAt,
		copyCount:     in.CopyCount,
	}, maxHistory, sortBy)
}

type upsertParams struct {
	contentHash   string
	kind          model.ItemKind
	title         string
	inlineText    sql.NullString
	filePathsJSON sql.NullString
	blob          *BlobInfo
	blobKind      string
	hexColor      string
	sourceAppID   string
	sourceAppName string
	sourceAppPath string
	pinKey        string
	firstCopiedAt time.Time
	lastCopiedAt  time.Time
	copyCount     int
}

func (s *Store) upsertItem(p upsertParams, maxHistory int, sortBy string) (*model.Item, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	firstAt := p.firstCopiedAt
	if firstAt.IsZero() {
		firstAt = now
	}
	lastAt := p.lastCopiedAt
	if lastAt.IsZero() {
		lastAt = firstAt
	}
	copyCount := p.copyCount
	if copyCount <= 0 {
		copyCount = 1
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, fmt.Errorf("begin upsert tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var existingID int64
	var existingCount int
	var existingPin sql.NullString
	err = tx.QueryRow(
		`SELECT id, copy_count, pin_key FROM items WHERE content_hash = ?`,
		p.contentHash,
	).Scan(&existingID, &existingCount, &existingPin)

	var itemID int64
	deduped := false
	var removedBlobs []blobRef

	if err == nil {
		deduped = true
		itemID = existingID
		newCount := existingCount + 1
		if p.copyCount > 1 && lastAt.UnixNano() > 0 {
			// Preserve explicit historical count if larger (e.g. migration).
			newCount = max(existingCount, p.copyCount)
		}
		_, err = tx.Exec(
			`UPDATE items
			 SET last_copied_at = MAX(last_copied_at, ?),
			     copy_count = ?,
			     source_app_id = CASE WHEN ? != '' THEN ? ELSE source_app_id END,
			     source_app_name = CASE WHEN ? != '' THEN ? ELSE source_app_name END,
			     source_app_path = CASE WHEN ? != '' THEN ? ELSE source_app_path END
			 WHERE id = ?`,
			lastAt.UnixNano(), newCount,
			p.sourceAppID, p.sourceAppID,
			p.sourceAppName, p.sourceAppName,
			p.sourceAppPath, p.sourceAppPath,
			itemID,
		)
		if err != nil {
			return nil, false, fmt.Errorf("update duplicate item: %w", err)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		var blobHash sql.NullString
		if p.blob != nil {
			blobHash = sql.NullString{String: p.blob.Hash, Valid: true}
			var curRef int
			bErr := tx.QueryRow(`SELECT ref_count FROM blobs WHERE hash = ?`, p.blob.Hash).Scan(&curRef)
			if errors.Is(bErr, sql.ErrNoRows) {
				_, err = tx.Exec(
					`INSERT INTO blobs (hash, kind, ext, size_bytes, width, height, ref_count, created_at)
					 VALUES (?, ?, ?, ?, ?, ?, 1, ?)`,
					p.blob.Hash, p.blobKind, p.blob.Ext, p.blob.SizeBytes, p.blob.Width, p.blob.Height, now.UnixNano(),
				)
			} else if bErr == nil {
				_, err = tx.Exec(`UPDATE blobs SET ref_count = ref_count + 1 WHERE hash = ?`, p.blob.Hash)
			} else {
				err = bErr
			}
			if err != nil {
				return nil, false, fmt.Errorf("upsert blob row: %w", err)
			}
		}

		pinVal := sql.NullString{}
		if p.pinKey != "" && model.IsSupportedPinKey(p.pinKey) {
			var taken int
			if qErr := tx.QueryRow(`SELECT COUNT(1) FROM items WHERE pin_key = ?`, p.pinKey).Scan(&taken); qErr == nil && taken == 0 {
				pinVal = sql.NullString{String: p.pinKey, Valid: true}
			}
		}

		var hexVal sql.NullString
		if p.hexColor != "" {
			hexVal = sql.NullString{String: p.hexColor, Valid: true}
		}

		res, insErr := tx.Exec(
			`INSERT INTO items (
				content_hash, kind, title, inline_text, file_paths_json, blob_hash, hex_color,
				source_app_id, source_app_name, source_app_path, pin_key,
				first_copied_at, last_copied_at, copy_count
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.contentHash, string(p.kind), p.title, p.inlineText, p.filePathsJSON, blobHash, hexVal,
			p.sourceAppID, p.sourceAppName, p.sourceAppPath, pinVal,
			firstAt.UnixNano(), lastAt.UnixNano(), copyCount,
		)
		if insErr != nil {
			return nil, false, fmt.Errorf("insert item: %w", insErr)
		}
		itemID, err = res.LastInsertId()
		if err != nil {
			return nil, false, fmt.Errorf("get last insert id: %w", err)
		}

		if maxHistory > 0 {
			removedBlobs, err = trimTx(tx, maxHistory, sortBy)
			if err != nil {
				return nil, false, err
			}
		}
	} else {
		return nil, false, fmt.Errorf("lookup content hash: %w", err)
	}

	item, err := getItemTx(tx, itemID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit upsert tx: %w", err)
	}
	for _, ref := range removedBlobs {
		s.blobs.DeleteFiles(ref.hash, ref.ext)
	}
	return item, deduped, nil
}

type blobRef struct {
	hash string
	ext  string
}

func decrementBlobTx(tx *sql.Tx, hash string) (removed *blobRef, err error) {
	if hash == "" {
		return nil, nil
	}
	var ext string
	var refCount int
	if err := tx.QueryRow(`SELECT ext, ref_count FROM blobs WHERE hash = ?`, hash).Scan(&ext, &refCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if refCount <= 1 {
		if _, err := tx.Exec(`DELETE FROM blobs WHERE hash = ?`, hash); err != nil {
			return nil, err
		}
		return &blobRef{hash: hash, ext: ext}, nil
	}
	_, err = tx.Exec(`UPDATE blobs SET ref_count = ref_count - 1 WHERE hash = ?`, hash)
	return nil, err
}

func trimTx(tx *sql.Tx, maxHistory int, sortBy string) ([]blobRef, error) {
	orderClause := orderBySQL(sortBy)
	query := fmt.Sprintf(
		`SELECT id, COALESCE(blob_hash, '') FROM items
		 WHERE pin_key IS NULL
		 ORDER BY %s
		 LIMIT -1 OFFSET ?`,
		orderClause,
	)
	rows, err := tx.Query(query, maxHistory)
	if err != nil {
		return nil, fmt.Errorf("query trim candidates: %w", err)
	}
	type victim struct {
		id       int64
		blobHash string
	}
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.blobHash); err != nil {
			_ = rows.Close()
			return nil, err
		}
		victims = append(victims, v)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var removed []blobRef
	for _, v := range victims {
		if _, err := tx.Exec(`DELETE FROM items WHERE id = ?`, v.id); err != nil {
			return nil, err
		}
		if ref, err := decrementBlobTx(tx, v.blobHash); err != nil {
			return nil, err
		} else if ref != nil {
			removed = append(removed, *ref)
		}
	}
	return removed, nil
}

func orderBySQL(sortBy string) string {
	switch sortBy {
	case config.SortFirstCopied:
		return "first_copied_at DESC, id DESC"
	case config.SortCopyCount:
		return "copy_count DESC, last_copied_at DESC, id DESC"
	default:
		return "last_copied_at DESC, id DESC"
	}
}

// List loads lightweight metadata for all history items without reading external blobs.
func (s *Store) List(sortBy string) ([]model.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	query := fmt.Sprintf(
		`SELECT i.id, i.content_hash, i.kind, i.title,
		        COALESCE(i.inline_text, ''), COALESCE(i.file_paths_json, ''),
		        COALESCE(i.blob_hash, ''), COALESCE(b.ext, ''), COALESCE(b.size_bytes, 0),
		        COALESCE(b.width, 0), COALESCE(b.height, 0),
		        COALESCE(i.hex_color, ''),
		        i.source_app_id, i.source_app_name, i.source_app_path,
		        COALESCE(i.pin_key, ''),
		        i.first_copied_at, i.last_copied_at, i.copy_count
		 FROM items i
		 LEFT JOIN blobs b ON b.hash = i.blob_hash
		 ORDER BY %s`,
		orderBySQL(sortBy),
	)
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var items []model.Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func getItemTx(tx *sql.Tx, id int64) (*model.Item, error) {
	row := tx.QueryRow(
		`SELECT i.id, i.content_hash, i.kind, i.title,
		        COALESCE(i.inline_text, ''), COALESCE(i.file_paths_json, ''),
		        COALESCE(i.blob_hash, ''), COALESCE(b.ext, ''), COALESCE(b.size_bytes, 0),
		        COALESCE(b.width, 0), COALESCE(b.height, 0),
		        COALESCE(i.hex_color, ''),
		        i.source_app_id, i.source_app_name, i.source_app_path,
		        COALESCE(i.pin_key, ''),
		        i.first_copied_at, i.last_copied_at, i.copy_count
		 FROM items i
		 LEFT JOIN blobs b ON b.hash = i.blob_hash
		 WHERE i.id = ?`,
		id,
	)
	it, err := scanItem(row)
	if err != nil {
		return nil, err
	}
	return &it, nil
}

func scanItem(r rowScanner) (model.Item, error) {
	var it model.Item
	var kind, pathsJSON string
	var firstNano, lastNano int64
	if err := r.Scan(
		&it.ID, &it.ContentHash, &kind, &it.Title,
		&it.InlineText, &pathsJSON,
		&it.BlobHash, &it.BlobExt, &it.BlobSize,
		&it.Width, &it.Height,
		&it.HexColor,
		&it.SourceAppID, &it.SourceAppName, &it.SourceAppPath,
		&it.PinKey,
		&firstNano, &lastNano, &it.CopyCount,
	); err != nil {
		return model.Item{}, err
	}
	it.Kind = model.ItemKind(kind)
	it.FirstCopiedAt = time.Unix(0, firstNano)
	it.LastCopiedAt = time.Unix(0, lastNano)
	if pathsJSON != "" {
		_ = json.Unmarshal([]byte(pathsJSON), &it.FilePaths)
	}
	return it, nil
}

// LoadFullText returns the full text body for a text item, reading the external blob if >64 KiB.
func (s *Store) LoadFullText(it model.Item) (string, error) {
	if it.InlineText != "" || it.BlobHash == "" {
		return it.InlineText, nil
	}
	data, err := s.blobs.ReadBlob(it.BlobHash, it.BlobExt)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ReadImageBlob reads the full compressed image bytes from blobs/.
func (s *Store) ReadImageBlob(it model.Item) ([]byte, error) {
	if it.BlobHash == "" {
		return nil, errors.New("store: item has no image blob")
	}
	return s.blobs.ReadBlob(it.BlobHash, it.BlobExt)
}

// ReadThumb reads the <=128px PNG thumbnail bytes from thumbs/.
func (s *Store) ReadThumb(it model.Item) ([]byte, error) {
	if it.BlobHash == "" {
		return nil, errors.New("store: item has no thumbnail")
	}
	return s.blobs.ReadThumb(it.BlobHash)
}

// TogglePin pins an unpinned item with the next available key, or unpins a pinned item.
func (s *Store) TogglePin(id int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var curPin sql.NullString
	if err := tx.QueryRow(`SELECT pin_key FROM items WHERE id = ?`, id).Scan(&curPin); err != nil {
		return "", err
	}
	if curPin.Valid && curPin.String != "" {
		if _, err := tx.Exec(`UPDATE items SET pin_key = NULL WHERE id = ?`, id); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "", nil
	}

	rows, err := tx.Query(`SELECT pin_key FROM items WHERE pin_key IS NOT NULL`)
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err == nil {
			used[k] = true
		}
	}
	_ = rows.Close()

	key := model.NextAvailablePin(used)
	if key == "" {
		return "", errors.New("store: no available pin shortcut keys left")
	}
	if _, err := tx.Exec(`UPDATE items SET pin_key = ? WHERE id = ?`, key, id); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return key, nil
}

// TouchCopied updates last_copied_at and increments copy_count when the user reuses an item.
func (s *Store) TouchCopied(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`UPDATE items SET last_copied_at = ?, copy_count = copy_count + 1 WHERE id = ?`,
		time.Now().UnixNano(), id,
	)
	return err
}

// Delete removes a single history item and deletes its blob/thumbnail if unreferenced.
func (s *Store) Delete(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var blobHash sql.NullString
	if err := tx.QueryRow(`SELECT blob_hash FROM items WHERE id = ?`, id).Scan(&blobHash); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM items WHERE id = ?`, id); err != nil {
		return err
	}
	var removed *blobRef
	if blobHash.Valid && blobHash.String != "" {
		removed, err = decrementBlobTx(tx, blobHash.String)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if removed != nil {
		s.blobs.DeleteFiles(removed.hash, removed.ext)
	}
	return nil
}

// Clear deletes unpinned items (or all items if includePinned is true) and collects zero-ref blobs.
func (s *Store) Clear(includePinned bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	where := "WHERE pin_key IS NULL"
	if includePinned {
		where = ""
	}
	rows, err := tx.Query(`SELECT id, COALESCE(blob_hash, '') FROM items ` + where)
	if err != nil {
		return 0, err
	}
	type victim struct {
		id       int64
		blobHash string
	}
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.blobHash); err != nil {
			_ = rows.Close()
			return 0, err
		}
		victims = append(victims, v)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var removed []blobRef
	for _, v := range victims {
		if _, err := tx.Exec(`DELETE FROM items WHERE id = ?`, v.id); err != nil {
			return 0, err
		}
		if ref, err := decrementBlobTx(tx, v.blobHash); err != nil {
			return 0, err
		} else if ref != nil {
			removed = append(removed, *ref)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for _, ref := range removed {
		s.blobs.DeleteFiles(ref.hash, ref.ext)
	}
	return len(victims), nil
}

// Trim enforces maxHistory on unpinned items and removes unreferenced blobs/thumbnails.
func (s *Store) Trim(maxHistory int, sortBy string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	removed, err := trimTx(tx, maxHistory, sortBy)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for _, ref := range removed {
		s.blobs.DeleteFiles(ref.hash, ref.ext)
	}
	return len(removed), nil
}

// CleanupOrphans deletes disk files in blobs/ and thumbs/ not referenced in SQLite.
func (s *Store) CleanupOrphans() (int, int64, error) {
	s.mu.Lock()
	rows, err := s.db.Query(`SELECT hash FROM blobs WHERE ref_count > 0`)
	if err != nil {
		s.mu.Unlock()
		return 0, 0, err
	}
	active := map[string]struct{}{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err == nil {
			active[h] = struct{}{}
		}
	}
	_ = rows.Close()
	s.mu.Unlock()

	return s.blobs.CleanupOrphans(active)
}

// Stats returns counts and disk usage across SQLite, blobs/, and thumbs/.
func (s *Store) Stats() (StorageStats, error) {
	s.mu.Lock()
	var st StorageStats
	err := s.db.QueryRow(
		`SELECT COUNT(1), COALESCE(SUM(CASE WHEN pin_key IS NOT NULL THEN 1 ELSE 0 END), 0) FROM items`,
	).Scan(&st.ItemCount, &st.PinnedCount)
	s.mu.Unlock()
	if err != nil {
		return StorageStats{}, err
	}

	for _, p := range []string{s.dbPath, s.dbPath + "-wal", s.dbPath + "-shm"} {
		if info, sErr := os.Stat(p); sErr == nil {
			st.SQLiteBytes += info.Size()
		}
	}
	st.BlobsBytes, st.ThumbsBytes = s.blobs.DirSizes()
	return st, nil
}
