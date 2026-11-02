package models

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
)

// NoteImage is an image pasted in a note or a reply (the helper compresses it first): what the
// note keeps of it, the bytes being kept apart (storage.Notes)
type NoteImage struct {
	ID string `json:"id"`
	// Type is image/webp, image/jpeg or image/png, as read from the bytes
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Size is the number of bytes
	Size int `json:"size"`
}

// The limits of the images of a note or a reply
const (
	NoteImagesLimit   = 6
	NoteImageLimit    = 1536 << 10
	noteImageMaxPixel = 10000
)

var (
	ErrNoteImage       = errors.New("an image is a WebP, JPEG or PNG file")
	ErrNoteImageSize   = fmt.Errorf("an image weighs %d KB at most", NoteImageLimit>>10)
	ErrNoteImagesCount = fmt.Errorf("a note or a reply has %d images at most", NoteImagesLimit)
)

// ReadNoteImage checks an image as sent (its type read from its bytes, never from the sender:
// no SVG, nothing a browser would run) and describes it, without its ID
func ReadNoteImage(data []byte) (NoteImage, error) {
	if len(data) > NoteImageLimit {
		return NoteImage{}, ErrNoteImageSize
	}
	if len(data) == 0 {
		return NoteImage{}, ErrNoteImage
	}
	kind := http.DetectContentType(data)
	var width, height int
	switch kind {
	case "image/png", "image/jpeg":
		config, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return NoteImage{}, ErrNoteImage
		}
		width, height = config.Width, config.Height
	case "image/webp":
		var ok bool
		if width, height, ok = webpSize(data); !ok {
			return NoteImage{}, ErrNoteImage
		}
	default:
		return NoteImage{}, ErrNoteImage
	}
	if width < 1 || height < 1 || width > noteImageMaxPixel || height > noteImageMaxPixel {
		return NoteImage{}, ErrNoteImage
	}
	return NoteImage{Type: kind, Width: width, Height: height, Size: len(data)}, nil
}

// webpSize reads the size of a WebP image from its first chunk: VP8X (extended), VP8L
// (lossless) or VP8 (lossy), as the WebP container specification lays them out
func webpSize(data []byte) (int, int, bool) {
	if len(data) < 30 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, false
	}
	switch string(data[12:16]) {
	case "VP8X":
		width := int(data[24]) | int(data[25])<<8 | int(data[26])<<16
		height := int(data[27]) | int(data[28])<<8 | int(data[29])<<16
		return width + 1, height + 1, true
	case "VP8L":
		if data[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, true
	case "VP8 ":
		if data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, false
		}
		return int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff), int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff), true
	}
	return 0, 0, false
}
