package mail

import (
	"bytes"
	"errors"
	"fmt"
	"mime"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const (
	// MaxListedAttachments caps the number of attachments listed for one message.
	MaxListedAttachments = 100
	// MaxAttachmentDownloadBytes caps a single downloaded attachment (25 MiB).
	MaxAttachmentDownloadBytes int64 = 25 * 1024 * 1024
	// MaxOutgoingAttachments caps the number of files attached to one outgoing message.
	MaxOutgoingAttachments = 20
	// MaxOutgoingAttachmentBytes caps one outgoing attachment (25 MiB).
	MaxOutgoingAttachmentBytes int64 = 25 * 1024 * 1024
	// MaxOutgoingTotalAttachmentBytes caps cumulative raw bytes across all attachments
	// on one outgoing message (25 MiB).
	MaxOutgoingTotalAttachmentBytes int64 = 25 * 1024 * 1024
	// GraphSimpleAttachmentLimitBytes is the threshold below which Graph uses
	// POST /v1.0/me/messages/{draftId}/attachments (base64 stays under 4 MB).
	GraphSimpleAttachmentLimitBytes int64 = 3_000_000
	// GraphUploadChunkUnitBytes is Graph's required 320 KiB upload-session chunk granularity.
	GraphUploadChunkUnitBytes int64 = 320 * 1024
	// GraphUploadChunkBytes is the chunk size sent per upload-session PUT (10 * 320 KiB).
	GraphUploadChunkBytes int64 = 10 * GraphUploadChunkUnitBytes

	// MaxAttachmentIDBytes caps a provider attachment identifier.
	MaxAttachmentIDBytes = 2048
	// MaxAttachmentNameBytes caps a sanitized attachment filename in UTF-8 bytes.
	MaxAttachmentNameBytes = 180
	// MaxAttachmentExtensionBytes caps the preserved extension length when truncating.
	MaxAttachmentExtensionBytes = 32
	// DefaultAttachmentName is used when a filename sanitizes to empty.
	DefaultAttachmentName = "attachment"
	// DefaultAttachmentContentType is used when a MIME type is missing or malformed.
	DefaultAttachmentContentType = "application/octet-stream"

	redactedAttachmentID       = "AttachmentID(" + shared.Redacted + ")"
	redactedAttachment         = "Attachment(" + shared.Redacted + ")"
	redactedAttachmentData     = "AttachmentData(" + shared.Redacted + ")"
	redactedOutgoingAttachment = "OutgoingAttachment(" + shared.Redacted + ")"
)

var (
	// ErrEmptyAttachment reports a zero-byte outgoing attachment.
	ErrEmptyAttachment = errors.New("attachment must not be empty")
	// ErrAttachmentTooLarge reports an attachment or total payload exceeding size limits.
	ErrAttachmentTooLarge = errors.New("attachment exceeds maximum allowed size")
	// ErrTooManyAttachments reports more outgoing attachments than MaxOutgoingAttachments.
	ErrTooManyAttachments = errors.New("too many attachments")
	// ErrInvalidAttachmentID reports an empty, oversized, or malformed attachment identifier.
	ErrInvalidAttachmentID = errors.New("invalid attachment identifier")
)

// AttachmentID is a validated provider-issued attachment identifier.
// Every fmt verb prints a redacted placeholder.
type AttachmentID struct {
	value string
}

// NewAttachmentID validates a provider-issued attachment identifier without normalizing it.
func NewAttachmentID(raw string) (AttachmentID, error) {
	if strings.TrimSpace(raw) == "" || len(raw) > MaxAttachmentIDBytes || !utf8.ValidString(raw) {
		return AttachmentID{}, ErrInvalidAttachmentID
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return AttachmentID{}, ErrInvalidAttachmentID
		}
	}
	return AttachmentID{value: raw}, nil
}

// Value returns the exact provider-issued identifier.
func (id AttachmentID) Value() string { return id.value }

// IsZero reports whether id is unset.
func (id AttachmentID) IsZero() bool { return id.value == "" }

func (AttachmentID) String() string   { return redactedAttachmentID }
func (AttachmentID) GoString() string { return redactedAttachmentID }
func (AttachmentID) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedAttachmentID)
}

// AttachmentKind classifies the kind of attachment reported by a mail provider.
type AttachmentKind int

const (
	// AttachmentKindFile is a downloadable file attachment.
	AttachmentKindFile AttachmentKind = iota + 1
	// AttachmentKindItem is an embedded mail/calendar/contact item attachment.
	AttachmentKindItem
	// AttachmentKindReference is a cloud/link reference attachment.
	AttachmentKindReference
	// AttachmentKindOther is an unrecognized attachment type.
	AttachmentKindOther
)

func (k AttachmentKind) String() string {
	switch k {
	case AttachmentKindFile:
		return "File"
	case AttachmentKindItem:
		return "Item"
	case AttachmentKindReference:
		return "Reference"
	case AttachmentKindOther:
		return "Other"
	default:
		return fmt.Sprintf("AttachmentKind(%d)", int(k))
	}
}

func normalizeAttachmentKind(k AttachmentKind) AttachmentKind {
	switch k {
	case AttachmentKindFile, AttachmentKindItem, AttachmentKindReference, AttachmentKindOther:
		return k
	default:
		return AttachmentKindOther
	}
}

// Attachment is the sanitized metadata of one attachment on a server message.
// Every fmt verb prints a redacted placeholder.
type Attachment struct {
	id          AttachmentID
	name        string
	contentType string
	size        shared.Option[int64]
	kind        AttachmentKind
	isInline    bool
}

// NewAttachment constructs sanitized attachment metadata.
func NewAttachment(
	id AttachmentID,
	rawName string,
	rawContentType string,
	size shared.Option[int64],
	kind AttachmentKind,
	isInline bool,
) (Attachment, error) {
	if id.IsZero() {
		return Attachment{}, ErrInvalidAttachmentID
	}
	return Attachment{
		id:          id,
		name:        SanitizeAttachmentName(rawName),
		contentType: SanitizeAttachmentContentType(rawContentType),
		size:        size,
		kind:        normalizeAttachmentKind(kind),
		isInline:    isInline,
	}, nil
}

// ID returns the provider-issued attachment identifier.
func (a Attachment) ID() AttachmentID { return a.id }

// Name returns the sanitized attachment filename.
func (a Attachment) Name() string { return a.name }

// ContentType returns the sanitized attachment MIME type.
func (a Attachment) ContentType() string { return a.contentType }

// Size returns the reported attachment size in bytes when known.
func (a Attachment) Size() shared.Option[int64] { return a.size }

// Kind returns the attachment kind.
func (a Attachment) Kind() AttachmentKind { return a.kind }

// IsInline reports whether the sender marked the attachment inline.
func (a Attachment) IsInline() bool { return a.isInline }

// IsTooLargeToDownload reports whether the attachment's reported size exceeds MaxAttachmentDownloadBytes.
func (a Attachment) IsTooLargeToDownload() bool {
	size, ok := a.size.Get()
	return ok && size > MaxAttachmentDownloadBytes
}

func (Attachment) String() string   { return redactedAttachment }
func (Attachment) GoString() string { return redactedAttachment }
func (Attachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedAttachment)
}

// AttachmentData holds downloaded untrusted attachment bytes alongside its metadata.
// Every fmt verb prints a redacted placeholder.
type AttachmentData struct {
	attachment Attachment
	data       []byte
}

// NewAttachmentData wraps downloaded attachment bytes, enforcing MaxAttachmentDownloadBytes
// and storing a defensive copy.
func NewAttachmentData(attachment Attachment, data []byte) (AttachmentData, error) {
	if attachment.id.IsZero() {
		return AttachmentData{}, ErrInvalidAttachmentID
	}
	if int64(len(data)) > MaxAttachmentDownloadBytes {
		return AttachmentData{}, ErrAttachmentTooLarge
	}
	return AttachmentData{
		attachment: attachment,
		data:       bytes.Clone(data),
	}, nil
}

// Attachment returns the attachment metadata.
func (d AttachmentData) Attachment() Attachment { return d.attachment }

// Bytes returns a defensive copy of the attachment bytes.
func (d AttachmentData) Bytes() []byte { return bytes.Clone(d.data) }

// Size returns the exact downloaded byte count.
func (d AttachmentData) Size() int64 { return int64(len(d.data)) }

func (AttachmentData) String() string   { return redactedAttachmentData }
func (AttachmentData) GoString() string { return redactedAttachmentData }
func (AttachmentData) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedAttachmentData)
}

// OutgoingAttachment is a validated, non-empty file attachment ready to send with a new message.
// Every fmt verb prints a redacted placeholder.
type OutgoingAttachment struct {
	name        string
	contentType string
	data        []byte
}

// NewOutgoingAttachment validates an outgoing file attachment and stores a defensive copy.
func NewOutgoingAttachment(rawName, rawContentType string, data []byte) (OutgoingAttachment, error) {
	if len(data) == 0 {
		return OutgoingAttachment{}, ErrEmptyAttachment
	}
	if int64(len(data)) > MaxOutgoingAttachmentBytes {
		return OutgoingAttachment{}, ErrAttachmentTooLarge
	}
	return OutgoingAttachment{
		name:        SanitizeAttachmentName(rawName),
		contentType: SanitizeAttachmentContentType(rawContentType),
		data:        bytes.Clone(data),
	}, nil
}

// Name returns the sanitized filename.
func (a OutgoingAttachment) Name() string { return a.name }

// ContentType returns the sanitized MIME type.
func (a OutgoingAttachment) ContentType() string { return a.contentType }

// Bytes returns a defensive copy of the raw file bytes.
func (a OutgoingAttachment) Bytes() []byte { return bytes.Clone(a.data) }

// Size returns the raw byte length.
func (a OutgoingAttachment) Size() int64 { return int64(len(a.data)) }

func (OutgoingAttachment) String() string   { return redactedOutgoingAttachment }
func (OutgoingAttachment) GoString() string { return redactedOutgoingAttachment }
func (OutgoingAttachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedOutgoingAttachment)
}

// ValidateOutgoingAttachments enforces per-file, count, and cumulative size limits on outgoing attachments.
func ValidateOutgoingAttachments(list []OutgoingAttachment) error {
	if len(list) > MaxOutgoingAttachments {
		return ErrTooManyAttachments
	}
	var total int64
	for _, item := range list {
		size := int64(len(item.data))
		if size == 0 {
			return ErrEmptyAttachment
		}
		if size > MaxOutgoingAttachmentBytes {
			return ErrAttachmentTooLarge
		}
		if total > MaxOutgoingTotalAttachmentBytes-size {
			return ErrAttachmentTooLarge
		}
		total += size
	}
	return nil
}

// SanitizeAttachmentName normalizes an untrusted attachment filename into a safe
// single path component suitable for display and saving.
func SanitizeAttachmentName(raw string) string {
	// 1. Strip directory/path prefixes on both / and \.
	if idx := strings.LastIndexAny(raw, "/\\"); idx >= 0 {
		raw = raw[idx+1:]
	}
	// 2. Ensure valid UTF-8.
	raw = strings.ToValidUTF8(raw, "")

	// 3 & 4. Strip NUL, control chars, bidi overrides/isolates/Cf, and replace unsafe path chars.
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == 0 || unicode.IsControl(r) || isBidiOrFormatRune(r) {
			continue
		}
		if isUnsafePathChar(r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}

	// 5. Strip leading/trailing dots and whitespace.
	clean := strings.TrimFunc(b.String(), func(r rune) bool {
		return r == '.' || unicode.IsSpace(r)
	})
	if clean == "" {
		return DefaultAttachmentName
	}

	// 6. Prefix reserved Windows device names (matching base name case-insensitively).
	if isReservedWindowsDeviceName(clean) {
		clean = "_" + clean
	}

	// 7. Cap UTF-8 byte length at 180 bytes while preserving a safe extension up to 32 bytes.
	if len(clean) > MaxAttachmentNameBytes {
		clean = capAttachmentNameBytes(clean, MaxAttachmentNameBytes, MaxAttachmentExtensionBytes)
	}

	// 8. Final safety trim & fallback.
	clean = strings.TrimFunc(clean, func(r rune) bool {
		return r == '.' || unicode.IsSpace(r)
	})
	if clean == "" {
		return DefaultAttachmentName
	}
	if isReservedWindowsDeviceName(clean) {
		clean = "_" + clean
		if len(clean) > MaxAttachmentNameBytes {
			clean = capAttachmentNameBytes(clean, MaxAttachmentNameBytes, MaxAttachmentExtensionBytes)
		}
	}
	return clean
}

func isBidiOrFormatRune(r rune) bool {
	if r == 0x061C || r == 0x200E || r == 0x200F {
		return true
	}
	if r >= 0x202A && r <= 0x202E {
		return true
	}
	if r >= 0x2066 && r <= 0x2069 {
		return true
	}
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

func isUnsafePathChar(r rune) bool {
	switch r {
	case ':', '*', '?', '"', '<', '>', '|':
		return true
	default:
		return false
	}
}

func isReservedWindowsDeviceName(name string) bool {
	base := name
	if dot := strings.IndexByte(name, '.'); dot >= 0 {
		base = name[:dot]
	}
	base = strings.ToUpper(strings.TrimSpace(base))
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func capAttachmentNameBytes(name string, maxBytes, maxExtBytes int) string {
	dot := strings.LastIndexByte(name, '.')
	if dot > 0 && dot < len(name)-1 {
		ext := name[dot:]
		if len(ext) <= maxExtBytes && !strings.ContainsFunc(ext, unicode.IsSpace) {
			stemBudget := maxBytes - len(ext)
			if stemBudget > 0 {
				stem := truncateUTF8Bytes(name[:dot], stemBudget)
				stem = strings.TrimRightFunc(stem, func(r rune) bool {
					return r == '.' || unicode.IsSpace(r)
				})
				if stem != "" {
					return stem + ext
				}
			}
		}
	}
	return truncateUTF8Bytes(name, maxBytes)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	return s[:cut]
}

// SanitizeAttachmentContentType validates and normalizes an untrusted MIME content type,
// falling back to application/octet-stream when missing or malformed.
func SanitizeAttachmentContentType(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 256 || !utf8.ValidString(trimmed) {
		return DefaultAttachmentContentType
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return DefaultAttachmentContentType
		}
	}
	mediaType, _, err := mime.ParseMediaType(trimmed)
	if err != nil || mediaType == "" || len(mediaType) > 128 || strings.Count(mediaType, "/") != 1 {
		return DefaultAttachmentContentType
	}
	return mediaType
}

// AttachmentOpenPolicy classifies whether an explicitly saved attachment may be opened
// after user confirmation or must remain blocked from direct launch.
type AttachmentOpenPolicy int

const (
	// OpenPolicyBlocked refuses direct open and leaves only Show in folder.
	OpenPolicyBlocked AttachmentOpenPolicy = iota
	// OpenPolicyConfirm allows direct open only after an explicit user confirmation modal.
	OpenPolicyConfirm
)

func (p AttachmentOpenPolicy) String() string {
	switch p {
	case OpenPolicyConfirm:
		return "Confirm"
	case OpenPolicyBlocked:
		return "Blocked"
	default:
		return fmt.Sprintf("AttachmentOpenPolicy(%d)", int(p))
	}
}

var safeOpenExtensions = map[string]struct{}{
	".txt":  {},
	".csv":  {},
	".pdf":  {},
	".png":  {},
	".jpg":  {},
	".jpeg": {},
	".gif":  {},
	".webp": {},
	".bmp":  {},
	".tif":  {},
	".tiff": {},
	".docx": {},
	".xlsx": {},
	".pptx": {},
	".odt":  {},
	".ods":  {},
	".odp":  {},
	".rtf":  {},
	".ics":  {},
	".vcf":  {},
	".mp3":  {},
	".wav":  {},
	".ogg":  {},
	".flac": {},
	".mp4":  {},
	".webm": {},
	".mov":  {},
}

var zipDocumentExtensions = map[string]struct{}{
	".docx": {},
	".xlsx": {},
	".pptx": {},
	".odt":  {},
	".ods":  {},
	".odp":  {},
}

var dangerousOpenMIMEs = map[string]struct{}{
	"text/html":                                     {},
	"application/xhtml+xml":                         {},
	"image/svg+xml":                                 {},
	"text/xml":                                      {},
	"application/xml":                               {},
	"text/javascript":                               {},
	"application/javascript":                        {},
	"application/x-javascript":                      {},
	"text/ecmascript":                               {},
	"application/ecmascript":                        {},
	"application/x-sh":                              {},
	"application/x-shellscript":                     {},
	"text/x-shellscript":                            {},
	"text/x-sh":                                     {},
	"text/x-script":                                 {},
	"text/x-python":                                 {},
	"application/x-python-code":                     {},
	"text/x-perl":                                   {},
	"application/x-perl":                            {},
	"text/x-ruby":                                   {},
	"application/x-ruby":                            {},
	"text/x-php":                                    {},
	"application/x-php":                             {},
	"application/x-httpd-php":                       {},
	"application/x-powershell":                      {},
	"application/x-executable":                      {},
	"application/x-elf":                             {},
	"application/x-sharedlib":                       {},
	"application/x-pie-executable":                  {},
	"application/x-msdownload":                      {},
	"application/x-msdos-program":                   {},
	"application/x-dosexec":                         {},
	"application/vnd.microsoft.portable-executable": {},
	"application/x-mach-binary":                     {},
	"application/x-msi":                             {},
	"application/x-ms-shortcut":                     {},
	"application/x-desktop":                         {},
	"application/x-appimage":                        {},
	"application/x-debian-package":                  {},
	"application/x-rpm":                             {},
	"application/java-archive":                      {},
	"application/x-java-archive":                    {},
	"application/x-bat":                             {},
	"application/x-csh":                             {},
	"application/hta":                               {},
	"application/x-ms-application":                  {},
	"application/vnd.ms-htmlhelp":                   {},
	"application/x-internet-signup":                 {},
	"application/zip":                               {},
	"application/x-zip-compressed":                  {},
	"application/x-tar":                             {},
	"application/gzip":                              {},
	"application/x-gzip":                            {},
	"application/x-bzip2":                           {},
	"application/x-xz":                              {},
	"application/x-7z-compressed":                   {},
	"application/x-rar-compressed":                  {},
	"application/vnd.rar":                           {},
	"application/x-iso9660-image":                   {},
	"application/x-apple-diskimage":                 {},
	"application/x-cab":                             {},
	"application/vnd.ms-cab-compressed":             {},
}

// EvaluateAttachmentOpenPolicy determines whether a saved attachment may be opened
// after user confirmation or must remain blocked (Show in folder only).
//
// It requires:
//  1. A strict safe filename extension from the allowlist.
//  2. A non-dangerous MIME type (when provided).
//  3. No executable, script, desktop-entry, markup, or mismatched archive magic bytes.
func EvaluateAttachmentOpenPolicy(name, contentType string, data []byte) AttachmentOpenPolicy {
	cleanName := SanitizeAttachmentName(name)
	ext := strings.ToLower(path.Ext(cleanName))
	if _, ok := safeOpenExtensions[ext]; !ok {
		return OpenPolicyBlocked
	}

	if strings.TrimSpace(contentType) != "" {
		ct := SanitizeAttachmentContentType(contentType)
		if isDangerousOpenMIME(ct) {
			return OpenPolicyBlocked
		}
	}

	if hasDangerousAttachmentContent(ext, data) {
		return OpenPolicyBlocked
	}

	return OpenPolicyConfirm
}

func isDangerousOpenMIME(ct string) bool {
	lower := strings.ToLower(ct)
	if _, blocked := dangerousOpenMIMEs[lower]; blocked {
		return true
	}
	if strings.HasSuffix(lower, "+xml") ||
		strings.Contains(lower, "macroenabled") ||
		strings.Contains(lower, "executable") ||
		strings.Contains(lower, "script") {
		return true
	}
	return false
}

func hasDangerousAttachmentContent(ext string, data []byte) bool {
	if len(data) == 0 {
		return false
	}

	// Raw binary magic signatures (executables, Mach-O, shortcuts, archives).
	if bytes.HasPrefix(data, []byte{0x7f, 'E', 'L', 'F'}) ||
		bytes.HasPrefix(data, []byte{'M', 'Z'}) ||
		bytes.HasPrefix(data, []byte{0xfe, 0xed, 0xfa, 0xce}) ||
		bytes.HasPrefix(data, []byte{0xfe, 0xed, 0xfa, 0xcf}) ||
		bytes.HasPrefix(data, []byte{0xce, 0xfa, 0xed, 0xfe}) ||
		bytes.HasPrefix(data, []byte{0xcf, 0xfa, 0xed, 0xfe}) ||
		bytes.HasPrefix(data, []byte{0xca, 0xfe, 0xba, 0xbe}) ||
		bytes.HasPrefix(data, []byte{0x4c, 0x00, 0x00, 0x00, 0x01, 0x14, 0x02, 0x00}) ||
		bytes.HasPrefix(data, []byte{0x1f, 0x8b}) ||
		bytes.HasPrefix(data, []byte{'B', 'Z', 'h'}) ||
		bytes.HasPrefix(data, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}) ||
		bytes.HasPrefix(data, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}) ||
		bytes.HasPrefix(data, []byte{'R', 'a', 'r', '!', 0x1a, 0x07}) ||
		bytes.HasPrefix(data, []byte("!<arch>\n")) ||
		bytes.HasPrefix(data, []byte{0xed, 0xab, 0xee, 0xdb}) ||
		bytes.HasPrefix(data, []byte{'M', 'S', 'C', 'F'}) {
		return true
	}

	// POSIX tar header ("ustar" at offset 257).
	if len(data) >= 262 && bytes.Equal(data[257:262], []byte("ustar")) {
		return true
	}

	// ZIP headers are only expected for OOXML/ODF document extensions.
	if bytes.HasPrefix(data, []byte{'P', 'K', 0x03, 0x04}) ||
		bytes.HasPrefix(data, []byte{'P', 'K', 0x05, 0x06}) ||
		bytes.HasPrefix(data, []byte{'P', 'K', 0x07, 0x08}) {
		if _, allowedZipDoc := zipDocumentExtensions[ext]; !allowedZipDoc {
			return true
		}
	}

	// Text/markup/shebang/desktop-entry sniffing after stripping UTF-8 BOM and leading whitespace.
	sample := data
	if len(sample) > 512 {
		sample = sample[:512]
	}
	sample = bytes.TrimPrefix(sample, []byte{0xef, 0xbb, 0xbf})
	trimmed := bytes.TrimLeft(sample, " \t\r\n\f\v")
	if bytes.HasPrefix(trimmed, []byte("#!")) {
		return true
	}

	lower := bytes.ToLower(trimmed)
	for _, prefix := range [][]byte{
		[]byte("[desktop entry]"),
		[]byte("<!doctype html"),
		[]byte("<html"),
		[]byte("<head"),
		[]byte("<body"),
		[]byte("<script"),
		[]byte("<svg"),
		[]byte("<iframe"),
		[]byte("<object"),
		[]byte("<embed"),
		[]byte("<meta"),
		[]byte("<link"),
		[]byte("<?xml"),
		[]byte("<?php"),
		[]byte("<%"),
		[]byte("javascript:"),
	} {
		if bytes.HasPrefix(lower, prefix) {
			return true
		}
	}

	if bytes.Contains(lower, []byte("<script")) || bytes.Contains(lower, []byte("<svg")) {
		return true
	}

	return false
}
