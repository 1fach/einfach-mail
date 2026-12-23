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
	MaxListedAttachments             = 100
	MaxAttachmentDownloadBytes int64 = 25 * 1024 * 1024
	MaxOutgoingAttachments           = 20
	MaxOutgoingAttachmentBytes int64 = 25 * 1024 * 1024
	// MaxOutgoingTotalAttachmentBytes counts the raw bytes of all attachments on
	// one message.
	MaxOutgoingTotalAttachmentBytes int64 = 25 * 1024 * 1024
	// GraphSimpleAttachmentLimitBytes is the size below which Graph takes one POST
	// to /v1.0/me/messages/{draftId}/attachments, as base64 stays under 4 MB.
	GraphSimpleAttachmentLimitBytes int64 = 3_000_000
	// GraphUploadChunkUnitBytes is Graph's upload-session chunk granularity.
	GraphUploadChunkUnitBytes int64 = 320 * 1024
	GraphUploadChunkBytes     int64 = 10 * GraphUploadChunkUnitBytes

	MaxAttachmentIDBytes         = 2048
	MaxAttachmentNameBytes       = 180
	MaxAttachmentExtensionBytes  = 32
	DefaultAttachmentName        = "attachment"
	DefaultAttachmentContentType = "application/octet-stream"

	redactedAttachmentID       = "AttachmentID(" + shared.Redacted + ")"
	redactedAttachment         = "Attachment(" + shared.Redacted + ")"
	redactedAttachmentData     = "AttachmentData(" + shared.Redacted + ")"
	redactedOutgoingAttachment = "OutgoingAttachment(" + shared.Redacted + ")"
)

var (
	ErrEmptyAttachment = errors.New("attachment must not be empty")
	// ErrAttachmentTooLarge also reports a total over the limit.
	ErrAttachmentTooLarge  = errors.New("attachment exceeds maximum allowed size")
	ErrTooManyAttachments  = errors.New("too many attachments")
	ErrInvalidAttachmentID = errors.New("invalid attachment identifier")
)

type AttachmentID struct {
	value string
}

// NewAttachmentID validates raw and does not normalize it.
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

func (id AttachmentID) Value() string { return id.value }

func (id AttachmentID) IsZero() bool { return id.value == "" }

func (AttachmentID) String() string   { return redactedAttachmentID }
func (AttachmentID) GoString() string { return redactedAttachmentID }
func (AttachmentID) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedAttachmentID)
}

type AttachmentKind int

const (
	AttachmentKindFile AttachmentKind = iota + 1
	// AttachmentKindItem is an embedded mail, calendar, or contact item.
	AttachmentKindItem
	// AttachmentKindReference is a cloud link.
	AttachmentKindReference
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
type Attachment struct {
	id          AttachmentID
	name        string
	contentType string
	size        shared.Option[int64]
	kind        AttachmentKind
	isInline    bool
}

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

func (a Attachment) ID() AttachmentID { return a.id }

func (a Attachment) Name() string { return a.name }

func (a Attachment) ContentType() string { return a.contentType }

func (a Attachment) Size() shared.Option[int64] { return a.size }

func (a Attachment) Kind() AttachmentKind { return a.kind }

func (a Attachment) IsInline() bool { return a.isInline }

func (a Attachment) IsTooLargeToDownload() bool {
	size, ok := a.size.Get()
	return ok && size > MaxAttachmentDownloadBytes
}

func (Attachment) String() string   { return redactedAttachment }
func (Attachment) GoString() string { return redactedAttachment }
func (Attachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedAttachment)
}

// AttachmentData holds downloaded attachment bytes, which are untrusted.
type AttachmentData struct {
	attachment Attachment
	data       []byte
}

// NewAttachmentData copies data and enforces MaxAttachmentDownloadBytes.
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

func (d AttachmentData) Attachment() Attachment { return d.attachment }

func (d AttachmentData) Bytes() []byte { return bytes.Clone(d.data) }

func (d AttachmentData) Size() int64 { return int64(len(d.data)) }

func (AttachmentData) String() string   { return redactedAttachmentData }
func (AttachmentData) GoString() string { return redactedAttachmentData }
func (AttachmentData) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedAttachmentData)
}

// OutgoingAttachment is a validated, non-empty file to send with a new message.
type OutgoingAttachment struct {
	name        string
	contentType string
	data        []byte
}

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

func (a OutgoingAttachment) Name() string { return a.name }

func (a OutgoingAttachment) ContentType() string { return a.contentType }

func (a OutgoingAttachment) Bytes() []byte { return bytes.Clone(a.data) }

func (a OutgoingAttachment) Size() int64 { return int64(len(a.data)) }

func (OutgoingAttachment) String() string   { return redactedOutgoingAttachment }
func (OutgoingAttachment) GoString() string { return redactedOutgoingAttachment }
func (OutgoingAttachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedOutgoingAttachment)
}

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

// SanitizeAttachmentName turns an untrusted filename into a single path
// component that is safe to display and save.
func SanitizeAttachmentName(raw string) string {
	if idx := strings.LastIndexAny(raw, "/\\"); idx >= 0 {
		raw = raw[idx+1:]
	}
	raw = strings.ToValidUTF8(raw, "")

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

	clean := strings.TrimFunc(b.String(), func(r rune) bool {
		return r == '.' || unicode.IsSpace(r)
	})
	if clean == "" {
		return DefaultAttachmentName
	}

	if isReservedWindowsDeviceName(clean) {
		clean = "_" + clean
	}

	if len(clean) > MaxAttachmentNameBytes {
		clean = capAttachmentNameBytes(clean, MaxAttachmentNameBytes, MaxAttachmentExtensionBytes)
	}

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

// SanitizeAttachmentContentType returns the bare media type of an untrusted
// value, or DefaultAttachmentContentType when it is missing or malformed.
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

type AttachmentOpenPolicy int

const (
	// OpenPolicyBlocked refuses direct open and leaves only Show in folder.
	OpenPolicyBlocked AttachmentOpenPolicy = iota
	// OpenPolicyConfirm allows direct open only after the user confirms it.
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

// EvaluateAttachmentOpenPolicy returns OpenPolicyConfirm only for a saved file
// with an allowlisted extension, no dangerous MIME type, and no executable,
// script, desktop-entry, markup, or mismatched archive content.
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
	return hasBinaryPayloadMagic(ext, data) || hasActiveContentPrefix(data)
}

// hasBinaryPayloadMagic finds executables, shortcuts and archives by their
// magic numbers. A ZIP header passes only for the OOXML and ODF extensions.
func hasBinaryPayloadMagic(ext string, data []byte) bool {
	// Executable, shortcut, and archive magic numbers.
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

	// POSIX tar header.
	if len(data) >= 262 && bytes.Equal(data[257:262], []byte("ustar")) {
		return true
	}

	// ZIP headers are expected only in OOXML and ODF documents.
	if bytes.HasPrefix(data, []byte{'P', 'K', 0x03, 0x04}) ||
		bytes.HasPrefix(data, []byte{'P', 'K', 0x05, 0x06}) ||
		bytes.HasPrefix(data, []byte{'P', 'K', 0x07, 0x08}) {
		if _, allowedZipDoc := zipDocumentExtensions[ext]; !allowedZipDoc {
			return true
		}
	}
	return false
}

// hasActiveContentPrefix finds scripts and markup a browser or a desktop
// would act on, in the first 512 bytes.
func hasActiveContentPrefix(data []byte) bool {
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
