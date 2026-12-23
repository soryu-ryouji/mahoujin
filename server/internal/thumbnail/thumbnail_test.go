package thumbnail

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
)

func checkPreview(t *testing.T, thumb Image, kind string, w, h int) image.Image {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(thumb.Data))
	if err != nil {
		t.Fatal(err)
	}
	if format != kind || thumb.MediaType != "image/"+kind || img.Bounds() != image.Rect(0, 0, w, h) {
		t.Fatalf("got %s %s %v, want %s %dx%d", format, thumb.MediaType, img.Bounds(), kind, w, h)
	}
	return img
}

func TestEncodeFitsBothSizesAndPreservesAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 720, 1280))
	for y := range 1280 {
		for x := range 720 {
			src.SetNRGBA(x, y, color.NRGBA{R: 210, A: 128})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, src); err != nil {
		t.Fatal(err)
	}
	sizes := []int{128, 480, 128}
	result, err := Encode(bytes.NewReader(data.Bytes()), sizes)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 2 || sizes[1] != 480 {
		t.Fatal("duplicate size or mutated caller's slice")
	}
	checkPreview(t, result[480], "png", 270, 480)
	small := checkPreview(t, result[128], "png", 72, 128)
	c := color.NRGBAModel.Convert(small.At(32, 32)).(color.NRGBA)
	if c.A != 128 || c.R < 208 || c.R > 212 {
		t.Fatalf("unexpected transparent color: %v", c)
	}
}

func TestEncodeSmallAndNarrowImages(t *testing.T) {
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, 43, 28)), nil); err != nil {
		t.Fatal(err)
	}
	result, err := Encode(bytes.NewReader(data.Bytes()), []int{128, 480})
	if err != nil {
		t.Fatal(err)
	}
	checkPreview(t, result[128], "jpeg", 43, 28)
	checkPreview(t, result[480], "jpeg", 43, 28)
	data.Reset()
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 1024, 1))); err != nil {
		t.Fatal(err)
	}
	result, err = Encode(bytes.NewReader(data.Bytes()), []int{128})
	if err != nil {
		t.Fatal(err)
	}
	checkPreview(t, result[128], "jpeg", 128, 1)
}

func TestEncodeGIFUsesFirstFrame(t *testing.T) {
	palette := color.Palette{color.White, color.Black}
	frame := image.NewPaletted(image.Rect(1, 1, 3, 3), palette)
	var data bytes.Buffer
	err := gif.EncodeAll(&data, &gif.GIF{
		Config: image.Config{Width: 4, Height: 4, ColorModel: palette},
		Image:  []*image.Paletted{frame, image.NewPaletted(image.Rect(0, 0, 4, 4), palette)},
		Delay:  []int{5, 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := Encode(bytes.NewReader(data.Bytes()), []int{128})
	if err != nil {
		t.Fatal(err)
	}
	img := checkPreview(t, result[128], "png", 4, 4)
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatal("unexpected pixel outside first frame")
	}
}

func TestEncodeStaticWebP(t *testing.T) {
	// Synthetic red 4x2, with a half-transparent left column in the last two.
	for _, test := range []struct{ format, data string }{
		{"jpeg", "UklGRj4AAABXRUJQVlA4IDIAAABQAQCdASoEAAIAAUAmJaAABDOAAP7y63//+bA/+zf/j3vB///S4P/+lwf/9Lg/9FwAAA=="},
		{"png", "UklGRh4AAABXRUJQVlA4TBEAAAAvA0AAEA8Q8x//A4xBHSL6HwA="},
		{"png", "UklGRmIAAABXRUJQVlA4WAoAAAAQAAAAAwAAAQAAQUxQSAkAAAAAgP///4D///8AVlA4IDIAAABQAQCdASoEAAIAAUAmJaAABDOAAP7y63//+bA/+zf/j3vB///S4P/+lwf/9Lg/9FwAAA=="},
	} {
		data, err := base64.StdEncoding.DecodeString(test.data)
		if err != nil {
			t.Fatal(err)
		}
		result, err := Encode(bytes.NewReader(data), []int{128})
		if err != nil {
			t.Fatal(err)
		}
		checkPreview(t, result[128], test.format, 4, 2)
		if string(data[12:16]) == "VP8X" {
			data[24]-- // The declared canvas and frame width must agree.
			if _, err := Encode(bytes.NewReader(data), []int{128}); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("mismatched canvas: %v", err)
			}
		}
	}
}

func TestRejectUnsupportedInputs(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	big := bytes.Clone(data.Bytes())
	binary.BigEndian.PutUint32(big[16:], 5000)
	binary.BigEndian.PutUint32(big[20:], 5000)
	binary.BigEndian.PutUint32(big[29:], crc32.ChecksumIEEE(big[12:29]))
	for _, src := range [][]byte{nil, []byte("not an image"), data.Bytes()[:35], big} {
		if _, err := Encode(bytes.NewReader(src), []int{128}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	for _, sizes := range [][]int{nil, {0}, {-1}, {maxEdge + 1}} {
		if _, err := Encode(bytes.NewReader(data.Bytes()), sizes); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("invalid sizes %v: %v", sizes, err)
		}
	}
}

func BenchmarkEncodePNG(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	r := rand.New(rand.NewSource(42))
	for y := range 1024 {
		for x := range 1024 {
			v := r.Intn(70)
			src.SetRGBA(x, y, color.RGBA{R: byte(x*170/1024 + v), G: byte(y*170/1024 + v), B: byte((x+y)*85/1024 + v), A: 255})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, src); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, err := Encode(bytes.NewReader(data.Bytes()), []int{128, 480})
		if err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(data.Len()), "bytes/original")
		b.ReportMetric(float64(len(result[128].Data)), "bytes/list")
		b.ReportMetric(float64(len(result[480].Data)), "bytes/grid")
	}
}
