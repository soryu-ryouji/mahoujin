// Package thumbnail creates small, self-contained previews of image artifacts.
package thumbnail

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"slices"

	"golang.org/x/image/draw"
	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	_ "golang.org/x/image/webp"
)

// ErrUnsupported covers unsupported, corrupt or oversized images. The original
// artifact remains available even when a preview cannot be produced.
var ErrUnsupported = errors.New("unsupported thumbnail source or size")

type Image struct {
	Data      []byte
	MediaType string
}

const (
	maxBytes  = 64 << 20
	maxPixels = 4096 * 4096
	maxSide   = 8192
	maxEdge   = 512
)

// Encode decodes the original once. Generate the largest preview first, then
// downsample its uncompressed pixels instead of rescanning the full image.
func Encode(src io.ReadSeeker, sizes []int) (map[int]Image, error) {
	if len(sizes) == 0 || len(sizes) > 8 || slices.Min(sizes) < 1 || slices.Max(sizes) > maxEdge {
		return nil, ErrUnsupported
	}
	current, err := decode(src)
	if err != nil {
		return nil, err
	}
	edges := slices.Clone(sizes)
	slices.Sort(edges)
	result := make(map[int]Image, len(edges))
	w, h := current.Bounds().Dx(), current.Bounds().Dy()
	longest := max(w, h)
	var previous Image
	for _, edge := range slices.Backward(edges) {
		limit := min(longest, edge)
		width := max(1, (w*limit+longest/2)/longest)
		height := max(1, (h*limit+longest/2)/longest)
		rect := image.Rect(0, 0, width, height)
		if previous.Data == nil || current.Bounds() != rect {
			dst := image.NewRGBA(rect)
			draw.CatmullRom.Scale(dst, rect, current, current.Bounds(), draw.Src, nil)
			previous, err = compress(dst)
			if err != nil {
				return nil, err
			}
			current = dst
		}
		result[edge] = previous
	}
	return result, nil
}

func compress(img *image.RGBA) (Image, error) {
	var buf bytes.Buffer
	if img.Opaque() {
		err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
		return Image{Data: buf.Bytes(), MediaType: "image/jpeg"}, err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err := enc.Encode(&buf, img)
	return Image{Data: buf.Bytes(), MediaType: "image/png"}, err
}

func decode(src io.ReadSeeker) (image.Image, error) {
	length, err := src.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if length < 1 || length > maxBytes {
		return nil, ErrUnsupported
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(src)
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, ErrUnsupported
	}
	switch format {
	case "png", "jpeg", "gif":
	case "webp":
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		if !validWebP(src, length, cfg) {
			return nil, ErrUnsupported
		}
	default:
		return nil, ErrUnsupported
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, decodedFormat, err := image.Decode(src)
	if err != nil || decodedFormat != format || img.Bounds().Empty() {
		return nil, ErrUnsupported
	}
	canvas := image.Rect(0, 0, cfg.Width, cfg.Height)
	if img.Bounds() != canvas {
		// GIF's first frame may cover only part of its logical screen.
		if format != "gif" || !img.Bounds().In(canvas) {
			return nil, ErrUnsupported
		}
		frame := image.NewRGBA(canvas)
		draw.Draw(frame, img.Bounds(), img, img.Bounds().Min, draw.Src)
		return frame, nil
	}
	return img, nil
}

// Extended WebP stores its canvas and frame sizes separately. Check the actual
// VP8/VP8L frame before allocating pixels, even if DecodeConfig saw a tiny canvas.
func validWebP(r io.Reader, length int64, cfg image.Config) bool {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || int64(binary.LittleEndian.Uint32(header[4:]))+8 != length {
		return false
	}
	_, chunks, err := riff.NewReader(io.MultiReader(bytes.NewReader(header[:]), r))
	if err != nil {
		return false
	}
	for range 64 {
		id, n, data, err := chunks.Next()
		if err != nil {
			return false
		}
		switch string(id[:]) {
		case "ANIM", "ANMF":
			return false
		case "VP8 ":
			decoder := vp8.NewDecoder()
			decoder.Init(data, int(n))
			frame, err := decoder.DecodeFrameHeader()
			return err == nil && frame.Width == cfg.Width && frame.Height == cfg.Height
		case "VP8L":
			frame, err := vp8l.DecodeConfig(data)
			return err == nil && frame.Width == cfg.Width && frame.Height == cfg.Height
		}
	}
	return false
}
