package detect

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"apis.iuqt/internal/modules/media/model"
)

const (
	// SniffSize is enough header bytes for common image/audio/video containers.
	SniffSize = 64 * 1024
)

var (
	// ErrUnsupportedType is returned when content cannot be reliably identified
	// as an allowed image, video, audio, or document format.
	ErrUnsupportedType = errors.New("unsupported media type")
)

// Result is a reliably identified media payload.
type Result struct {
	Category string
	MIMEType string
	Ext      string
}

// Detect identifies media category and MIME type from file content.
// filename is used only as a secondary hint for document formats that share
// containers (ZIP/OLE) or plain text — never trusted alone over magic bytes.
func Detect(header []byte, filename string) (*Result, error) {
	if len(header) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrUnsupportedType)
	}

	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))

	switch {
	case hasPrefix(header, []byte{0xFF, 0xD8, 0xFF}):
		return &Result{Category: model.CategoryImage, MIMEType: "image/jpeg", Ext: ".jpg"}, nil
	case hasPrefix(header, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		return &Result{Category: model.CategoryImage, MIMEType: "image/png", Ext: ".png"}, nil
	case hasPrefix(header, []byte("GIF87a")), hasPrefix(header, []byte("GIF89a")):
		return &Result{Category: model.CategoryImage, MIMEType: "image/gif", Ext: ".gif"}, nil
	case isWebP(header):
		return &Result{Category: model.CategoryImage, MIMEType: "image/webp", Ext: ".webp"}, nil
	case isWAV(header):
		return &Result{Category: model.CategoryAudio, MIMEType: "audio/wav", Ext: ".wav"}, nil
	case isMP3(header):
		return &Result{Category: model.CategoryAudio, MIMEType: "audio/mpeg", Ext: ".mp3"}, nil
	case hasPrefix(header, []byte("OggS")):
		return &Result{Category: model.CategoryAudio, MIMEType: "audio/ogg", Ext: ".ogg"}, nil
	case hasPrefix(header, []byte{0x1A, 0x45, 0xDF, 0xA3}):
		return detectWebM(header)
	case isISOBMFF(header):
		return detectISOBMFF(header)
	case hasPrefix(header, []byte("%PDF")):
		return &Result{Category: model.CategoryDocument, MIMEType: "application/pdf", Ext: ".pdf"}, nil
	case hasPrefix(header, []byte{0xD0, 0xCF, 0x11, 0xE0}):
		return detectOLEDocument(ext)
	case hasPrefix(header, []byte("PK\x03\x04")), hasPrefix(header, []byte("PK\x05\x06")), hasPrefix(header, []byte("PK\x07\x08")):
		return detectZIPDocument(ext)
	case hasPrefix(header, []byte("{\\rtf")):
		return &Result{Category: model.CategoryDocument, MIMEType: "application/rtf", Ext: ".rtf"}, nil
	case isAllowedTextDocument(header, ext):
		return textDocumentResult(ext)
	default:
		return nil, ErrUnsupportedType
	}
}

func detectOLEDocument(ext string) (*Result, error) {
	switch ext {
	case ".doc":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/msword", Ext: ".doc"}, nil
	case ".xls":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/vnd.ms-excel", Ext: ".xls"}, nil
	case ".ppt":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/vnd.ms-powerpoint", Ext: ".ppt"}, nil
	default:
		// Legacy Office compound file without a known allowlisted extension.
		return nil, fmt.Errorf("%w: unrecognized office document", ErrUnsupportedType)
	}
}

func detectZIPDocument(ext string) (*Result, error) {
	switch ext {
	case ".docx":
		return &Result{
			Category: model.CategoryDocument,
			MIMEType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			Ext:      ".docx",
		}, nil
	case ".xlsx":
		return &Result{
			Category: model.CategoryDocument,
			MIMEType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			Ext:      ".xlsx",
		}, nil
	case ".pptx":
		return &Result{
			Category: model.CategoryDocument,
			MIMEType: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
			Ext:      ".pptx",
		}, nil
	case ".odt":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/vnd.oasis.opendocument.text", Ext: ".odt"}, nil
	case ".ods":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/vnd.oasis.opendocument.spreadsheet", Ext: ".ods"}, nil
	case ".odp":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/vnd.oasis.opendocument.presentation", Ext: ".odp"}, nil
	default:
		return nil, fmt.Errorf("%w: unrecognized zip-based document", ErrUnsupportedType)
	}
}

func isAllowedTextDocument(header []byte, ext string) bool {
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".json", ".log", ".rtf":
		return looksLikeText(header)
	default:
		return false
	}
}

func textDocumentResult(ext string) (*Result, error) {
	switch ext {
	case ".md", ".markdown":
		return &Result{Category: model.CategoryDocument, MIMEType: "text/markdown", Ext: ".md"}, nil
	case ".csv":
		return &Result{Category: model.CategoryDocument, MIMEType: "text/csv", Ext: ".csv"}, nil
	case ".json":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/json", Ext: ".json"}, nil
	case ".rtf":
		return &Result{Category: model.CategoryDocument, MIMEType: "application/rtf", Ext: ".rtf"}, nil
	case ".log":
		return &Result{Category: model.CategoryDocument, MIMEType: "text/plain", Ext: ".log"}, nil
	default:
		return &Result{Category: model.CategoryDocument, MIMEType: "text/plain", Ext: ".txt"}, nil
	}
}

func looksLikeText(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	// Reject obvious binary: NUL bytes or invalid UTF-8 with high control density.
	if bytes.IndexByte(b, 0x00) >= 0 {
		return false
	}
	if !utf8.Valid(b) {
		return false
	}
	nonPrintable := 0
	for _, r := range string(b) {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7F {
			nonPrintable++
		}
	}
	// Allow mostly printable text (WhatsApp-style notes / markdown / csv).
	return nonPrintable*10 <= len(b)
}

func isWebP(b []byte) bool {
	return len(b) >= 12 &&
		hasPrefix(b, []byte("RIFF")) &&
		string(b[8:12]) == "WEBP"
}

func isWAV(b []byte) bool {
	return len(b) >= 12 &&
		hasPrefix(b, []byte("RIFF")) &&
		string(b[8:12]) == "WAVE"
}

func isMP3(b []byte) bool {
	if hasPrefix(b, []byte("ID3")) {
		return true
	}
	// MPEG audio frame sync: 11 set bits.
	if len(b) < 2 {
		return false
	}
	return b[0] == 0xFF && (b[1]&0xE0) == 0xE0
}

func isISOBMFF(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	size := binary.BigEndian.Uint32(b[0:4])
	if size < 8 || int(size) > len(b) {
		// Still accept when only a prefix of the first box is available,
		// as long as the type is ftyp.
		return string(b[4:8]) == "ftyp"
	}
	return string(b[4:8]) == "ftyp"
}

func detectISOBMFF(b []byte) (*Result, error) {
	major, compatible := parseFtyp(b)
	brands := append([]string{major}, compatible...)

	if containsBrand(brands, "M4A ", "M4B ", "M4P ") {
		return &Result{Category: model.CategoryAudio, MIMEType: "audio/mp4", Ext: ".m4a"}, nil
	}
	if containsBrand(brands, "qt  ") {
		return &Result{Category: model.CategoryVideo, MIMEType: "video/quicktime", Ext: ".mov"}, nil
	}

	hasVideo, hasAudio := scanISOBMFFHandlers(b)
	switch {
	case hasVideo:
		return &Result{Category: model.CategoryVideo, MIMEType: "video/mp4", Ext: ".mp4"}, nil
	case hasAudio:
		return &Result{Category: model.CategoryAudio, MIMEType: "audio/mp4", Ext: ".m4a"}, nil
	case containsBrand(brands, "isom", "iso2", "mp41", "mp42", "avc1", "dash", "MSNV", "ndas", "ndsc", "ndsh", "ndsm", "ndsp", "ndss", "ndxc", "ndxh", "ndxm", "ndxp", "ndxs"):
		// Common video MP4 brands without an hdlr box in the sniffed window.
		return &Result{Category: model.CategoryVideo, MIMEType: "video/mp4", Ext: ".mp4"}, nil
	default:
		return nil, fmt.Errorf("%w: unrecognized mp4/mov brand", ErrUnsupportedType)
	}
}

func parseFtyp(b []byte) (major string, compatible []string) {
	if len(b) < 16 || string(b[4:8]) != "ftyp" {
		return "", nil
	}
	size := int(binary.BigEndian.Uint32(b[0:4]))
	if size < 16 {
		return "", nil
	}
	if size > len(b) {
		size = len(b)
	}
	major = string(b[8:12])
	for i := 16; i+4 <= size; i += 4 {
		compatible = append(compatible, string(b[i:i+4]))
	}
	return major, compatible
}

func scanISOBMFFHandlers(b []byte) (hasVideo, hasAudio bool) {
	for i := 0; i+16 <= len(b); i++ {
		if string(b[i:i+4]) != "hdlr" {
			continue
		}
		// i points at box type 'hdlr': version/flags(4) + pre_defined(4) + handler_type(4)
		handler := string(b[i+12 : i+16])
		switch handler {
		case "vide":
			hasVideo = true
		case "soun":
			hasAudio = true
		}
	}
	return hasVideo, hasAudio
}

func detectWebM(b []byte) (*Result, error) {
	lower := bytes.ToLower(b)
	hasVideo := bytes.Contains(lower, []byte("v_vp8")) ||
		bytes.Contains(lower, []byte("v_vp9")) ||
		bytes.Contains(lower, []byte("v_av1"))
	hasAudio := bytes.Contains(lower, []byte("a_opus")) ||
		bytes.Contains(lower, []byte("a_vorbis"))

	switch {
	case hasVideo:
		return &Result{Category: model.CategoryVideo, MIMEType: "video/webm", Ext: ".webm"}, nil
	case hasAudio:
		return &Result{Category: model.CategoryAudio, MIMEType: "audio/webm", Ext: ".webm"}, nil
	default:
		// EBML signature alone is not enough to classify safely.
		return nil, fmt.Errorf("%w: unrecognized webm content", ErrUnsupportedType)
	}
}

func containsBrand(brands []string, want ...string) bool {
	for _, brand := range brands {
		for _, w := range want {
			if brand == w {
				return true
			}
		}
	}
	return false
}

func hasPrefix(b, prefix []byte) bool {
	return len(b) >= len(prefix) && bytes.Equal(b[:len(prefix)], prefix)
}
