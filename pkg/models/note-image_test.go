package models

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"testing"
)

func pngOf(t *testing.T, width int, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// webpOf is the beginning of a WebP file with that first chunk (the size is all Polo reads)
func webpOf(chunk string, body []byte) []byte {
	data := append([]byte("RIFF\x00\x00\x00\x00WEBP"+chunk+"\x00\x00\x00\x00"), body...)
	return append(data, make([]byte, 16)...)
}

func TestReadNoteImage(t *testing.T) {
	lossless := make([]byte, 5)
	lossless[0] = 0x2f
	binary.LittleEndian.PutUint32(lossless[1:], uint32(1279)|uint32(719)<<14)
	lossy := []byte{0, 0, 0, 0x9d, 0x01, 0x2a, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(lossy[6:], 1600)
	binary.LittleEndian.PutUint16(lossy[8:], 900)
	extended := []byte{0, 0, 0, 0, 0xff, 0x09, 0, 0x37, 0x05, 0}
	for _, c := range []struct {
		name          string
		data          []byte
		kind          string
		width, height int
	}{
		{"png", pngOf(t, 40, 20), "image/png", 40, 20},
		{"lossless webp", webpOf("VP8L", lossless), "image/webp", 1280, 720},
		{"lossy webp", webpOf("VP8 ", lossy), "image/webp", 1600, 900},
		{"extended webp", webpOf("VP8X", extended), "image/webp", 2560, 1336},
	} {
		image, err := ReadNoteImage(c.data)
		if err != nil || image.Type != c.kind || image.Width != c.width || image.Height != c.height || image.Size != len(c.data) {
			t.Errorf("%s: %+v, %v", c.name, image, err)
		}
	}
	for name, data := range map[string][]byte{
		"svg":        []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`),
		"html":       []byte(`<html><script>alert(1)</script></html>`),
		"gif":        []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"empty":      nil,
		"broken png": pngOf(t, 4, 4)[:20],
		"bad webp":   webpOf("VP8L", []byte{0x00, 1, 2, 3, 4}),
	} {
		if _, err := ReadNoteImage(data); !errors.Is(err, ErrNoteImage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ReadNoteImage(append(pngOf(t, 4, 4), make([]byte, NoteImageLimit)...)); !errors.Is(err, ErrNoteImageSize) {
		t.Errorf("too large: %v", err)
	}
}
