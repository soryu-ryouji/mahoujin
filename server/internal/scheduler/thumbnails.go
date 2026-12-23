package scheduler

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mahoujin/server/internal/store"
	"mahoujin/server/internal/thumbnail"
)

const (
	ListThumbnail = 128
	GridThumbnail = 480
)

var thumbnailSizes = []int{ListThumbnail, GridThumbnail}

func (s *Scheduler) warmThumbnails(ctx context.Context) {
	defer s.workers.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case item := <-s.thumbnailQueue:
			// Either size fills both entries in one pass over the original.
			if _, err := s.Thumbnail(ctx, item, GridThumbnail); err != nil {
				s.logger.Debug("跳过图片预览", "id", item.Artifact.ID, "error", err)
			}
		}
	}
}

func thumbnailPath(original string, size int) string {
	return filepath.Join(filepath.Dir(original), ".thumb-v1-"+filepath.Base(original)+"-"+strconv.Itoa(size))
}

func removeThumbnails(original string) error {
	for _, size := range thumbnailSizes {
		if err := os.Remove(thumbnailPath(original, size)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Thumbnail is called after artifact authorization. Never accept an arbitrary
// cache path and never serve a preview once the original has disappeared.
func (s *Scheduler) Thumbnail(ctx context.Context, item store.StoredArtifact, size int) (thumbnail.Image, error) {
	if (size != ListThumbnail && size != GridThumbnail) || !strings.HasPrefix(item.Artifact.MediaType, "image/") {
		return thumbnail.Image{}, thumbnail.ErrUnsupported
	}
	if img, ok := s.cachedThumbnail(item, size); ok {
		return img, nil
	}

	// Coalesce misses for the same image (including a concurrent warm-up).
	// Queue outside historyMu, so cleanup waits only for active encoders.
	hash := sha256.Sum256([]byte(item.Artifact.ID))
	lock := &s.thumbnailLocks[int(hash[0])%len(s.thumbnailLocks)]
	lock.Lock()
	defer lock.Unlock()
	select {
	case s.thumbnailSlots <- struct{}{}:
		defer func() { <-s.thumbnailSlots }()
	case <-ctx.Done():
		return thumbnail.Image{}, ctx.Err()
	}
	s.historyMu.RLock()
	defer s.historyMu.RUnlock()
	if err := ctx.Err(); err != nil {
		return thumbnail.Image{}, err
	}
	info, err := os.Lstat(item.StoragePath)
	if err != nil {
		return thumbnail.Image{}, err
	}
	if !info.Mode().IsRegular() {
		return thumbnail.Image{}, thumbnail.ErrUnsupported
	}
	cacheable := s.validArtifactEntry(item.StoragePath, item.Artifact.ID)
	if cacheable {
		if img, ok := readThumbnail(thumbnailPath(item.StoragePath, size), info.ModTime()); ok {
			return img, nil
		}
	}
	file, err := os.Open(item.StoragePath)
	if err != nil {
		return thumbnail.Image{}, err
	}
	defer file.Close()
	images, err := thumbnail.Encode(file, thumbnailSizes)
	if err != nil {
		return thumbnail.Image{}, err
	}
	if cacheable {
		for edge, img := range images {
			if err := writeThumbnail(thumbnailPath(item.StoragePath, edge), img.Data); err != nil {
				s.logger.Warn("写入图片预览失败", "id", item.Artifact.ID, "error", err)
			}
		}
	}
	return images[size], nil
}

func (s *Scheduler) cachedThumbnail(item store.StoredArtifact, size int) (thumbnail.Image, bool) {
	s.historyMu.RLock()
	defer s.historyMu.RUnlock()
	info, err := os.Lstat(item.StoragePath)
	if err != nil || !info.Mode().IsRegular() || !s.validArtifactEntry(item.StoragePath, item.Artifact.ID) {
		return thumbnail.Image{}, false
	}
	return readThumbnail(thumbnailPath(item.StoragePath, size), info.ModTime())
}

func readThumbnail(path string, modified time.Time) (thumbnail.Image, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 || info.ModTime().Before(modified) {
		return thumbnail.Image{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return thumbnail.Image{}, false
	}
	switch kind := http.DetectContentType(data); kind {
	case "image/png", "image/jpeg", "image/webp":
		return thumbnail.Image{Data: data, MediaType: kind}, true
	}
	return thumbnail.Image{}, false
}

func writeThumbnail(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".thumb-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
