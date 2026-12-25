package uiapp

import (
	"container/list"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	maxThumbEntries = 48
	maxAppIcons     = 64
	thumbDecodeSide = 128
	previewDecode   = 1024
)

type lruEntry struct {
	key    string
	bitmap *ui.Bitmap
}

// ImageCache enforces strict memory bounds for decoded thumbnails, the single
// preview bitmap slot, and cached source app icons.
type ImageCache struct {
	mu sync.Mutex

	thumbOrder *list.List
	thumbs     map[string]*list.Element

	previewHash   string
	previewBitmap *ui.Bitmap

	appIcons map[string]*ui.Bitmap
	iconOf   func(appPath string) *ui.Bitmap
}

// NewImageCache constructs a bounded ImageCache.
func NewImageCache(iconLoader func(appPath string) *ui.Bitmap) *ImageCache {
	if iconLoader == nil {
		iconLoader = defaultAppIconLoader
	}
	return &ImageCache{
		thumbOrder: list.New(),
		thumbs:     make(map[string]*list.Element, maxThumbEntries),
		appIcons:   make(map[string]*ui.Bitmap, 16),
		iconOf:     iconLoader,
	}
}

func defaultAppIconLoader(appPath string) *ui.Bitmap {
	if appPath == "" {
		return nil
	}
	data, err := mygo.Shell.FileIcon(appPath, 36)
	if err != nil || len(data) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(data, 36)
	if err != nil {
		return nil
	}
	return bmp
}

// Thumbnail returns a cached <=128px bitmap for blobHash, or decodes thumbBytes into the LRU.
func (c *ImageCache) Thumbnail(blobHash string, loadThumb func() ([]byte, error)) *ui.Bitmap {
	if blobHash == "" {
		return nil
	}
	c.mu.Lock()
	if el, ok := c.thumbs[blobHash]; ok {
		c.thumbOrder.MoveToFront(el)
		bmp := el.Value.(*lruEntry).bitmap
		c.mu.Unlock()
		return bmp
	}
	c.mu.Unlock()

	if loadThumb == nil {
		return nil
	}
	raw, err := loadThumb()
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, thumbDecodeSide)
	if err != nil {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.thumbs[blobHash]; ok {
		c.thumbOrder.MoveToFront(el)
		return el.Value.(*lruEntry).bitmap
	}
	el := c.thumbOrder.PushFront(&lruEntry{key: blobHash, bitmap: bmp})
	c.thumbs[blobHash] = el
	for c.thumbOrder.Len() > maxThumbEntries {
		oldest := c.thumbOrder.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*lruEntry)
		delete(c.thumbs, entry.key)
		entry.bitmap = nil
		c.thumbOrder.Remove(oldest)
	}
	return bmp
}

// PreviewBitmap decodes at most one high-resolution preview image at a time,
// dropping the previous bitmap immediately on hash change.
func (c *ImageCache) PreviewBitmap(blobHash string, loadBlob func() ([]byte, error)) *ui.Bitmap {
	if blobHash == "" {
		c.ClearPreview()
		return nil
	}
	c.mu.Lock()
	if c.previewHash == blobHash && c.previewBitmap != nil {
		bmp := c.previewBitmap
		c.mu.Unlock()
		return bmp
	}
	// Release previous slot eagerly before decoding the new one.
	c.previewHash = ""
	c.previewBitmap = nil
	c.mu.Unlock()

	if loadBlob == nil {
		return nil
	}
	raw, err := loadBlob()
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, previewDecode)
	if err != nil {
		return nil
	}

	c.mu.Lock()
	c.previewHash = blobHash
	c.previewBitmap = bmp
	c.mu.Unlock()
	return bmp
}

// ClearPreview drops the single preview bitmap slot.
func (c *ImageCache) ClearPreview() {
	c.mu.Lock()
	c.previewHash = ""
	c.previewBitmap = nil
	c.mu.Unlock()
}

// AppIcon returns a bounded cached small icon for an application bundle path.
func (c *ImageCache) AppIcon(appPath string) *ui.Bitmap {
	if appPath == "" {
		return nil
	}
	c.mu.Lock()
	if bmp, ok := c.appIcons[appPath]; ok {
		c.mu.Unlock()
		return bmp
	}
	c.mu.Unlock()

	bmp := c.iconOf(appPath)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.appIcons) >= maxAppIcons {
		// Simple bounded reset prevents unbounded growth across many apps.
		clear(c.appIcons)
	}
	c.appIcons[appPath] = bmp
	return bmp
}

// EvictTransient clears thumbnail LRU and preview bitmap slot (invoked 5s after panel hide).
func (c *ImageCache) EvictTransient() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for el := c.thumbOrder.Front(); el != nil; el = el.Next() {
		el.Value.(*lruEntry).bitmap = nil
	}
	c.thumbOrder.Init()
	clear(c.thumbs)
	c.previewHash = ""
	c.previewBitmap = nil
}

// ThumbCount reports how many thumbnails are currently cached.
func (c *ImageCache) ThumbCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.thumbs)
}

// HasPreview reports whether a preview bitmap is currently held.
func (c *ImageCache) HasPreview() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.previewBitmap != nil
}
