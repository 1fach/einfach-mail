package mail

import (
	"bytes"
	"errors"
	"path"
	"strings"
	"unicode/utf8"
)

// AttachmentPreviewKind is how the app draws an attachment in its own viewer.
// PreviewNone means it only offers the file for saving.
type AttachmentPreviewKind int

const (
	PreviewNone AttachmentPreviewKind = iota
	PreviewImage
	PreviewText
	PreviewMarkdown
	PreviewTable
)

const (
	// MaxPreviewImageSide and MaxPreviewImagePixels bound the decoded bitmap,
	// so a small file cannot expand into a huge one.
	MaxPreviewImageSide   = 8192
	MaxPreviewImagePixels = 32_000_000
)

var (
	// ErrAttachmentPreviewMismatch means the bytes are not what the name
	// claims, so they must be dropped unseen.
	ErrAttachmentPreviewMismatch = errors.New("attachment content does not match its type")
	ErrAttachmentPreviewTooLarge = errors.New("attachment is too large to preview")
)

type previewFormat struct {
	maxBytes   int64
	extensions []string
	// accepts reports whether fetched bytes may be drawn as this kind.
	accepts func(data []byte) bool
}

var previewFormats = map[AttachmentPreviewKind]previewFormat{
	PreviewImage: {
		maxBytes:   10 << 20,
		extensions: []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp"},
		accepts:    hasRasterImageMagic,
	},
	PreviewText: {
		maxBytes: 2 << 20,
		extensions: []string{
			".txt", ".log", ".json", ".yaml", ".yml", ".xml", ".toml", ".ini", ".conf",
			".diff", ".patch", ".ics", ".vcf",
			".go", ".rs", ".py", ".rb", ".php", ".pl", ".lua", ".r", ".sh", ".bash", ".zsh",
			".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".css", ".scss", ".less",
			".c", ".h", ".cc", ".cpp", ".hpp", ".cs", ".java", ".kt", ".kts", ".scala",
			".swift", ".dart", ".sql", ".proto", ".graphql",
		},
		accepts: isPreviewableText,
	},
	PreviewMarkdown: {
		maxBytes:   2 << 20,
		extensions: []string{".md", ".markdown"},
		accepts:    isPreviewableText,
	},
	PreviewTable: {
		maxBytes:   2 << 20,
		extensions: []string{".csv", ".tsv"},
		accepts:    isPreviewableText,
	},
}

var previewKindByExtension = func() map[string]AttachmentPreviewKind {
	byExt := make(map[string]AttachmentPreviewKind)
	for kind, format := range previewFormats {
		for _, ext := range format.extensions {
			byExt[ext] = kind
		}
	}
	return byExt
}()

// MaxBytes is the largest attachment of this kind the viewer fetches. It is 0
// for PreviewNone.
func (k AttachmentPreviewKind) MaxBytes() int64 {
	return previewFormats[k].maxBytes
}

// PreviewKindFor decides before any fetch whether an attachment may be
// previewed, from its sanitized name and its declared type. A dangerous
// declared type means PreviewNone, except plain XML for a text file: the
// editor shows it as inert text.
func PreviewKindFor(name, contentType string) AttachmentPreviewKind {
	ext := strings.ToLower(path.Ext(SanitizeAttachmentName(name)))
	kind, ok := previewKindByExtension[ext]
	if !ok {
		return PreviewNone
	}
	if strings.TrimSpace(contentType) == "" {
		return kind
	}
	declared := strings.ToLower(SanitizeAttachmentContentType(contentType))
	if isDangerousOpenMIME(declared) && (kind != PreviewText || !xmlTextMIMEs[declared]) {
		return PreviewNone
	}
	return kind
}

// xmlTextMIMEs are the declared types of plain XML. Opening such a file could
// run a stylesheet, so they stay blocked for Open…, but previewing it doesn't.
var xmlTextMIMEs = map[string]bool{"application/xml": true, "text/xml": true}

// ClassifyAttachmentPreview checks fetched bytes against the kind chosen
// before the fetch and fails closed.
func ClassifyAttachmentPreview(kind AttachmentPreviewKind, data []byte) error {
	format, ok := previewFormats[kind]
	if !ok {
		return ErrAttachmentPreviewMismatch
	}
	if int64(len(data)) > format.maxBytes {
		return ErrAttachmentPreviewTooLarge
	}
	if !format.accepts(data) {
		return ErrAttachmentPreviewMismatch
	}
	return nil
}

// CheckPreviewImageSize runs on an image's declared dimensions, before its
// pixels are decoded.
func CheckPreviewImageSize(width, height int) error {
	if width <= 0 || height <= 0 {
		return ErrAttachmentPreviewMismatch
	}
	if width > MaxPreviewImageSide || height > MaxPreviewImageSide ||
		int64(width)*int64(height) > MaxPreviewImagePixels {
		return ErrAttachmentPreviewTooLarge
	}
	return nil
}

var rasterImageMagics = [][]byte{
	{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
	{0xff, 0xd8, 0xff},
	[]byte("GIF87a"),
	[]byte("GIF89a"),
	[]byte("BM"),
}

func hasRasterImageMagic(data []byte) bool {
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return true
	}
	for _, magic := range rasterImageMagics {
		if bytes.HasPrefix(data, magic) {
			return true
		}
	}
	return false
}

// isPreviewableText passes UTF-8 text with no NUL byte that does not start like
// an executable or an archive. Markup and scripts pass: the viewer draws them
// as inert text, and opening a saved file still runs the full open policy.
func isPreviewableText(data []byte) bool {
	return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 &&
		!hasBinaryPayloadMagic("", data)
}
