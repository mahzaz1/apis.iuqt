package detect

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"apis.iuqt/internal/modules/media/model"
)

func TestDetectImages(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		header   []byte
		mime     string
		ext      string
		category string
	}{
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0}, "image/jpeg", ".jpg", model.CategoryImage},
		{"png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, 0x00), "image/png", ".png", model.CategoryImage},
		{"gif", []byte("GIF89a.............."), "image/gif", ".gif", model.CategoryImage},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "image/webp", ".webp", model.CategoryImage},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Detect(tc.header, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.MIMEType != tc.mime || got.Ext != tc.ext || got.Category != tc.category {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestDetectAudio(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		header []byte
		mime   string
		ext    string
	}{
		{"wav", []byte("RIFF\x00\x00\x00\x00WAVE"), "audio/wav", ".wav"},
		{"mp3-id3", []byte("ID3............"), "audio/mpeg", ".mp3"},
		{"mp3-frame", []byte{0xFF, 0xFB, 0x90, 0x00}, "audio/mpeg", ".mp3"},
		{"ogg", []byte("OggS............"), "audio/ogg", ".ogg"},
		{"m4a", buildFtyp("M4A ", nil), "audio/mp4", ".m4a"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Detect(tc.header, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Category != model.CategoryAudio || got.MIMEType != tc.mime || got.Ext != tc.ext {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestDetectVideo(t *testing.T) {
	t.Parallel()

	mp4 := buildFtyp("isom", []string{"iso2", "mp41"})
	mov := buildFtyp("qt  ", nil)
	webm := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte("....V_VP9....")...)

	cases := []struct {
		name   string
		header []byte
		mime   string
		ext    string
	}{
		{"mp4", mp4, "video/mp4", ".mp4"},
		{"mov", mov, "video/quicktime", ".mov"},
		{"webm", webm, "video/webm", ".webm"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Detect(tc.header, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Category != model.CategoryVideo || got.MIMEType != tc.mime || got.Ext != tc.ext {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestDetectRejectsUnknownAndMisleading(t *testing.T) {
	t.Parallel()

	cases := [][]byte{
		[]byte("not a media file"),
		[]byte{0x00, 0x01, 0x02, 0x03},
		{},
		[]byte{0x1A, 0x45, 0xDF, 0xA3, 'x', 'y'}, // EBML without codec markers
	}

	for i, header := range cases {
		_, err := Detect(header, "")
		if !errors.Is(err, ErrUnsupportedType) {
			t.Fatalf("case %d: expected ErrUnsupportedType, got %v", i, err)
		}
	}
}

func TestDetectPDFDocument(t *testing.T) {
	t.Parallel()
	got, err := Detect([]byte("%PDF-1.7\n%âãÏÓ"), "report.pdf")
	if err != nil {
		t.Fatalf("Detect PDF: %v", err)
	}
	if got.Category != model.CategoryDocument || got.MIMEType != "application/pdf" || got.Ext != ".pdf" {
		t.Fatalf("got=%+v", got)
	}
}

func TestDetectDocumentsByMagicAndExt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		header []byte
		file   string
		mime   string
		ext    string
	}{
		{"txt", []byte("# hello notes"), "readme.md", "text/markdown", ".md"},
		{"csv", []byte("a,b,c\n1,2,3\n"), "data.csv", "text/csv", ".csv"},
		{"docx", []byte("PK\x03\x04............"), "cv.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx"},
		{"xlsx", []byte("PK\x03\x04............"), "sheet.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx"},
		{"pptx", []byte("PK\x03\x04............"), "deck.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx"},
		{"doc", []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, "old.doc", "application/msword", ".doc"},
		{"xls", []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, "old.xls", "application/vnd.ms-excel", ".xls"},
		{"ppt", []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, "old.ppt", "application/vnd.ms-powerpoint", ".ppt"},
		{"rtf", []byte(`{\rtf1\ansi hello}`), "note.rtf", "application/rtf", ".rtf"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Detect(tc.header, tc.file)
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			if got.Category != model.CategoryDocument || got.MIMEType != tc.mime || got.Ext != tc.ext {
				t.Fatalf("got=%+v want mime=%s ext=%s", got, tc.mime, tc.ext)
			}
		})
	}
}

func TestDetectRejectsZipWithoutDocumentExt(t *testing.T) {
	t.Parallel()
	_, err := Detect([]byte("PK\x03\x04............"), "archive.zip")
	if !errors.Is(err, ErrUnsupportedType) {
		t.Fatalf("expected ErrUnsupportedType, got %v", err)
	}
}

func TestDetectMP4AudioViaHandler(t *testing.T) {
	t.Parallel()

	header := buildFtyp("isom", []string{"mp41"})
	header = append(header, make([]byte, 32)...)
	header = append(header, []byte{
		0x00, 0x00, 0x00, 0x20, // size
		'h', 'd', 'l', 'r',
		0x00, 0x00, 0x00, 0x00, // version/flags
		0x00, 0x00, 0x00, 0x00, // pre_defined
		's', 'o', 'u', 'n',
	}...)

	got, err := Detect(header, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Category != model.CategoryAudio || got.MIMEType != "audio/mp4" {
		t.Fatalf("got %+v", got)
	}
}

func buildFtyp(major string, compatible []string) []byte {
	size := 16 + 4*len(compatible)
	buf := make([]byte, size)
	binary.BigEndian.PutUint32(buf[0:4], uint32(size))
	copy(buf[4:8], "ftyp")
	copy(buf[8:12], major)
	binary.BigEndian.PutUint32(buf[12:16], 0)
	offset := 16
	for _, brand := range compatible {
		copy(buf[offset:offset+4], brand)
		offset += 4
	}
	// Pad a little so callers can append more boxes.
	return append(buf, bytes.Repeat([]byte{0x00}, 8)...)
}
