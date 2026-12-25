package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	// ThumbMaxSide caps the longest edge of generated list thumbnails in pixels.
	ThumbMaxSide = 128
	blobsDirName = "blobs"
	thumbDirName = "thumbs"
)

// ErrTooLarge indicates a payload exceeded the configured byte limit.
var ErrTooLarge = errors.New("store: item exceeds maximum size limit")

// BlobStore manages content-addressed external blobs and lightweight PNG thumbnails.
type BlobStore struct {
	blobsDir  string
	thumbsDir string
}

// NewBlobStore ensures blob/thumb subdirectories exist under dataDir.
func NewBlobStore(dataDir string) (*BlobStore, error) {
	blobsDir := filepath.Join(dataDir, blobsDirName)
	thumbsDir := filepath.Join(dataDir, thumbDirName)
	if err := os.MkdirAll(blobsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create blobs dir: %w", err)
	}
	if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create thumbs dir: %w", err)
	}
	return &BlobStore{blobsDir: blobsDir, thumbsDir: thumbsDir}, nil
}

// BlobInfo describes an image or large-text blob persisted on disk.
type BlobInfo struct {
	Hash      string
	Ext       string
	SizeBytes int64
	Width     int
	Height    int
}

func (b *BlobStore) blobPath(hash, ext string) string {
	cleanExt := strings.TrimPrefix(strings.ToLower(ext), ".")
	if cleanExt == "" {
		cleanExt = "bin"
	}
	prefix := hash
	if len(prefix) > 2 {
		prefix = hash[:2]
	}
	return filepath.Join(b.blobsDir, prefix, hash+"."+cleanExt)
}

func (b *BlobStore) thumbPath(hash string) string {
	prefix := hash
	if len(prefix) > 2 {
		prefix = hash[:2]
	}
	return filepath.Join(b.thumbsDir, prefix, hash+".png")
}

// WriteImage normalizes an image payload (converting TIFF to lossless PNG),
// enforces maxBytes, stores it content-addressed in blobs/, and writes a <=128px
// PNG thumbnail in thumbs/.
func (b *BlobStore) WriteImage(raw []byte, ext string, maxBytes int64) (BlobInfo, error) {
	if len(raw) == 0 {
		return BlobInfo{}, errors.New("store: empty image data")
	}
	if maxBytes > 0 && int64(len(raw)) > maxBytes {
		return BlobInfo{}, ErrTooLarge
	}

	normExt := normalizeImageExt(ext)
	finalBytes := raw
	var decoded image.Image
	var err error

	if normExt == "tiff" || normExt == "tif" {
		decoded, err = tiff.Decode(bytes.NewReader(raw))
		if err != nil {
			return BlobInfo{}, fmt.Errorf("decode tiff: %w", err)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, decoded); err != nil {
			return BlobInfo{}, fmt.Errorf("transcode tiff to png: %w", err)
		}
		finalBytes = buf.Bytes()
		normExt = "png"
		if maxBytes > 0 && int64(len(finalBytes)) > maxBytes {
			return BlobInfo{}, ErrTooLarge
		}
	}

	hash := sha256Hex(finalBytes)
	bounds := image.Rectangle{}
	if decoded != nil {
		bounds = decoded.Bounds()
	} else {
		cfg, format, cfgErr := image.DecodeConfig(bytes.NewReader(finalBytes))
		if cfgErr == nil {
			bounds = image.Rect(0, 0, cfg.Width, cfg.Height)
			if normExt == "" {
				normExt = normalizeImageExt(format)
			}
		} else if normExt == "" {
			normExt = "png"
		}
	}
	if normExt == "" {
		normExt = "png"
	}

	target := b.blobPath(hash, normExt)
	if !fileExists(target) {
		if err := writeFileAtomic(target, finalBytes); err != nil {
			return BlobInfo{}, fmt.Errorf("write image blob: %w", err)
		}
	}

	tPath := b.thumbPath(hash)
	if !fileExists(tPath) {
		if decoded == nil {
			decoded, _, err = image.Decode(bytes.NewReader(finalBytes))
			if err != nil {
				// Leave blob valid even if thumbnail decoding fails for exotic formats.
				decoded = nil
			}
		}
		if decoded != nil {
			if bounds.Empty() {
				bounds = decoded.Bounds()
			}
			thumbBytes, encErr := encodeThumbnail(decoded, ThumbMaxSide)
			if encErr == nil {
				_ = writeFileAtomic(tPath, thumbBytes)
			}
			// Release reference promptly for GC.
			decoded = nil
		}
	}

	return BlobInfo{
		Hash:      hash,
		Ext:       normExt,
		SizeBytes: int64(len(finalBytes)),
		Width:     bounds.Dx(),
		Height:    bounds.Dy(),
	}, nil
}

// WriteLargeText writes UTF-8 text payloads (> 64 KiB) content-addressed to blobs/.
func (b *BlobStore) WriteLargeText(text []byte, maxBytes int64) (BlobInfo, error) {
	if maxBytes > 0 && int64(len(text)) > maxBytes {
		return BlobInfo{}, ErrTooLarge
	}
	hash := sha256Hex(text)
	target := b.blobPath(hash, "txt")
	if !fileExists(target) {
		if err := writeFileAtomic(target, text); err != nil {
			return BlobInfo{}, fmt.Errorf("write text blob: %w", err)
		}
	}
	return BlobInfo{
		Hash:      hash,
		Ext:       "txt",
		SizeBytes: int64(len(text)),
	}, nil
}

// ReadBlob reads a stored blob file by hash and extension.
func (b *BlobStore) ReadBlob(hash, ext string) ([]byte, error) {
	p := b.blobPath(hash, ext)
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", hash, err)
	}
	return data, nil
}

// ReadThumb reads a stored thumbnail PNG by blob hash.
func (b *BlobStore) ReadThumb(hash string) ([]byte, error) {
	p := b.thumbPath(hash)
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read thumb %s: %w", hash, err)
	}
	return data, nil
}

// DeleteFiles deletes the blob and its thumbnail file if present (best-effort).
func (b *BlobStore) DeleteFiles(hash, ext string) {
	_ = os.Remove(b.blobPath(hash, ext))
	_ = os.Remove(b.thumbPath(hash))
}

// CleanupOrphans removes any files in blobs/ and thumbs/ whose hash is not in activeHashes.
func (b *BlobStore) CleanupOrphans(activeHashes map[string]struct{}) (removed int, reclaimedBytes int64, err error) {
	for _, root := range []string{b.blobsDir, b.thumbsDir} {
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil || d.IsDir() {
				return nil
			}
			base := d.Name()
			hash := strings.TrimSuffix(base, filepath.Ext(base))
			if _, ok := activeHashes[hash]; ok {
				return nil
			}
			if info, sErr := d.Info(); sErr == nil {
				reclaimedBytes += info.Size()
			}
			if rmErr := os.Remove(path); rmErr == nil {
				removed++
			}
			return nil
		})
		if walkErr != nil {
			err = walkErr
		}
	}
	return removed, reclaimedBytes, err
}

// DirSizes returns total bytes currently occupied by blobs/ and thumbs/.
func (b *BlobStore) DirSizes() (blobsBytes, thumbsBytes int64) {
	return dirSize(b.blobsDir), dirSize(b.thumbsDir)
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, iErr := d.Info(); iErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func encodeThumbnail(src image.Image, maxSide int) ([]byte, error) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, errors.New("empty image bounds")
	}

	tw, th := sw, sh
	if sw > maxSide || sh > maxSide {
		if sw >= sh {
			tw = maxSide
			th = max(1, (sh*maxSide)/sw)
		} else {
			th = maxSide
			tw = max(1, (sw*maxSide)/sh)
		}
	}

	// Convert to RGBA once for fast box-average downsampling.
	rgba := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(rgba, rgba.Bounds(), src, sb.Min, draw.Src)

	var dst *image.RGBA
	if tw == sw && th == sh {
		dst = rgba
	} else {
		dst = boxShrinkRGBA(rgba, tw, th)
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func boxShrinkRGBA(src *image.RGBA, dw, dh int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		y0 := y * sh / dh
		y1 := max((y+1)*sh/dh, y0+1)
		for x := range dw {
			x0 := x * sw / dw
			x1 := max((x+1)*sw/dw, x0+1)
			var sr, sg, sbSum, sa uint64
			var count uint64
			for sy := y0; sy < y1; sy++ {
				rowOff := sy * src.Stride
				for sx := x0; sx < x1; sx++ {
					i := rowOff + sx*4
					sr += uint64(src.Pix[i])
					sg += uint64(src.Pix[i+1])
					sbSum += uint64(src.Pix[i+2])
					sa += uint64(src.Pix[i+3])
					count++
				}
			}
			di := y*dst.Stride + x*4
			half := count / 2
			dst.Pix[di] = uint8((sr + half) / count)
			dst.Pix[di+1] = uint8((sg + half) / count)
			dst.Pix[di+2] = uint8((sbSum + half) / count)
			dst.Pix[di+3] = uint8((sa + half) / count)
		}
	}
	return dst
}

func normalizeImageExt(ext string) string {
	e := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	switch e {
	case "jpeg":
		return "jpg"
	case "tif":
		return "tiff"
	default:
		return e
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func writeFileAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
