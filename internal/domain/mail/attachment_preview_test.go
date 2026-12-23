package mail_test

import (
	"bytes"
	"errors"
	"testing"

	"einfach-mail/internal/domain/mail"
)

func TestPreviewKindFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		contentType string
		want        mail.AttachmentPreviewKind
	}{
		{"chart.png", "image/png", mail.PreviewImage},
		{"PHOTO.JPG", "", mail.PreviewImage},
		{"photo.jpeg", "image/jpeg", mail.PreviewImage},
		{"anim.gif", "image/gif", mail.PreviewImage},
		{"pic.webp", "image/webp", mail.PreviewImage},
		{"pic.bmp", "image/bmp", mail.PreviewImage},
		{"notes.txt", "text/plain", mail.PreviewText},
		{"config.yaml", "application/octet-stream", mail.PreviewText},
		{"main.go", "", mail.PreviewText},
		{"invite.ics", "text/calendar", mail.PreviewText},
		{"README.md", "text/markdown", mail.PreviewMarkdown},
		{"notes.markdown", "", mail.PreviewMarkdown},
		{"budget.csv", "text/csv", mail.PreviewTable},
		{"export.tsv", "text/tab-separated-values", mail.PreviewTable},

		{"plan.pdf", "application/pdf", mail.PreviewNone},
		{"logo.svg", "image/svg+xml", mail.PreviewNone},
		{"page.html", "text/html", mail.PreviewNone},
		{"page.htm", "", mail.PreviewNone},
		{"archive.mht", "", mail.PreviewNone},
		{"archive.mhtml", "", mail.PreviewNone},
		{"report.docx", "", mail.PreviewNone},
		{"bundle.zip", "application/zip", mail.PreviewNone},
		{"setup.exe", "", mail.PreviewNone},
		{"song.mp3", "audio/mpeg", mail.PreviewNone},
		{"clip.mp4", "video/mp4", mail.PreviewNone},
		{"noextension", "text/plain", mail.PreviewNone},

		// A dangerous declared type wins over a previewable name.
		{"chart.png", "text/html", mail.PreviewNone},
		{"notes.txt", "application/x-msdownload", mail.PreviewNone},
		{"data.csv", "application/javascript", mail.PreviewNone},
		{"README.md", "image/svg+xml", mail.PreviewNone},
		{"feed.xml", "application/atom+xml", mail.PreviewNone},
		{"chart.png", "application/xml", mail.PreviewNone},
		{"README.md", "text/xml", mail.PreviewNone},

		// Plain XML is inert text in the editor, whatever its declared type.
		{"feed.xml", "", mail.PreviewText},
		{"feed.xml", "application/xml", mail.PreviewText},
		{"feed.xml", "text/xml; charset=utf-8", mail.PreviewText},

		// The name is sanitized first, so a trailing dot or space cannot hide
		// the real extension, and a path is reduced to its last part.
		{"../../etc/chart.png", "", mail.PreviewImage},
		{"report.pdf.", "", mail.PreviewNone},
	}
	for _, tt := range tests {
		t.Run(tt.name+"|"+tt.contentType, func(t *testing.T) {
			t.Parallel()
			if got := mail.PreviewKindFor(tt.name, tt.contentType); got != tt.want {
				t.Fatalf("PreviewKindFor(%q, %q) = %v, want %v", tt.name, tt.contentType, got, tt.want)
			}
		})
	}
}

func TestClassifyAttachmentPreview(t *testing.T) {
	t.Parallel()

	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}
	elf := []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}
	zip := []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00}
	html := []byte("<!DOCTYPE html><html><body>hi</body></html>")

	tests := []struct {
		name string
		kind mail.AttachmentPreviewKind
		data []byte
		want error
	}{
		{"png", mail.PreviewImage, png, nil},
		{"jpeg", mail.PreviewImage, []byte{0xff, 0xd8, 0xff, 0xe0}, nil},
		{"gif87a", mail.PreviewImage, []byte("GIF87a.."), nil},
		{"gif89a", mail.PreviewImage, []byte("GIF89a.."), nil},
		{"webp", mail.PreviewImage, []byte("RIFF\x10\x00\x00\x00WEBPVP8 "), nil},
		{"bmp", mail.PreviewImage, []byte("BM\x00\x00\x00\x00"), nil},
		{"html named png", mail.PreviewImage, html, mail.ErrAttachmentPreviewMismatch},
		{"elf named png", mail.PreviewImage, elf, mail.ErrAttachmentPreviewMismatch},
		{"zip named png", mail.PreviewImage, zip, mail.ErrAttachmentPreviewMismatch},
		{"riff without webp", mail.PreviewImage, []byte("RIFF\x10\x00\x00\x00WAVEfmt "), mail.ErrAttachmentPreviewMismatch},
		{"empty image", mail.PreviewImage, nil, mail.ErrAttachmentPreviewMismatch},

		{"plain text", mail.PreviewText, []byte("hello, world\n"), nil},
		{"empty text", mail.PreviewText, nil, nil},
		{"utf8 bom text", mail.PreviewText, []byte("\xef\xbb\xbfkey: value\n"), nil},
		{"markdown", mail.PreviewMarkdown, []byte("# Title\n\n- item\n"), nil},
		{"csv", mail.PreviewTable, []byte("a,b\n1,2\n"), nil},
		{"invalid utf8", mail.PreviewText, []byte{'o', 'k', 0xff, 0xfe}, mail.ErrAttachmentPreviewMismatch},
		{"nul byte", mail.PreviewTable, []byte("a,b\x00\n1,2\n"), mail.ErrAttachmentPreviewMismatch},
		{"elf named txt", mail.PreviewText, elf, mail.ErrAttachmentPreviewMismatch},
		{"zip named csv", mail.PreviewTable, zip, mail.ErrAttachmentPreviewMismatch},
		{"pe stub named txt", mail.PreviewText, []byte("MZ This program cannot be run in DOS mode.\n"), mail.ErrAttachmentPreviewMismatch},
		{"ar archive named txt", mail.PreviewText, []byte("!<arch>\ndebian-binary   "), mail.ErrAttachmentPreviewMismatch},

		// Markup and scripts are text the viewer draws inertly.
		{"xml declaration", mail.PreviewText, []byte("<?xml version=\"1.0\"?>\n<feed/>\n"), nil},
		{"shell script", mail.PreviewText, []byte("#!/bin/sh\necho hi\n"), nil},
		{"php script", mail.PreviewText, []byte("<?php echo 1;\n"), nil},
		{"markdown with a script fence", mail.PreviewMarkdown, []byte("# Embed\n\n```html\n<script>alert(1)</script>\n```\n"), nil},
		{"html named md", mail.PreviewMarkdown, html, nil},

		{"none kind", mail.PreviewNone, []byte("x"), mail.ErrAttachmentPreviewMismatch},
		{"unknown kind", mail.AttachmentPreviewKind(99), []byte("x"), mail.ErrAttachmentPreviewMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := mail.ClassifyAttachmentPreview(tt.kind, tt.data); !errors.Is(err, tt.want) {
				t.Fatalf("ClassifyAttachmentPreview = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestClassifyAttachmentPreviewCapsEachKind(t *testing.T) {
	t.Parallel()

	tests := []struct {
		kind mail.AttachmentPreviewKind
		fill []byte
		max  int64
	}{
		{mail.PreviewImage, []byte("GIF89a"), 10 << 20},
		{mail.PreviewText, []byte("a"), 2 << 20},
		{mail.PreviewMarkdown, []byte("a"), 2 << 20},
		{mail.PreviewTable, []byte("a"), 2 << 20},
	}
	for _, tt := range tests {
		atCap := bytes.Repeat([]byte("a"), int(tt.max))
		copy(atCap, tt.fill)
		if err := mail.ClassifyAttachmentPreview(tt.kind, atCap); err != nil {
			t.Fatalf("%v at its cap = %v, want nil", tt.kind, err)
		}
		if err := mail.ClassifyAttachmentPreview(tt.kind, append(atCap, 'a')); !errors.Is(err, mail.ErrAttachmentPreviewTooLarge) {
			t.Fatalf("%v over its cap = %v, want ErrAttachmentPreviewTooLarge", tt.kind, err)
		}
	}
}

func TestCheckPreviewImageSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		width, height int
		want          error
	}{
		{"chart", 1600, 900, nil},
		{"widest side", mail.MaxPreviewImageSide, 1000, nil},
		{"at the pixel cap", 8000, 4000, nil},
		{"too wide", mail.MaxPreviewImageSide + 1, 10, mail.ErrAttachmentPreviewTooLarge},
		{"too tall", 10, mail.MaxPreviewImageSide + 1, mail.ErrAttachmentPreviewTooLarge},
		{"over the pixel cap", 8000, 4001, mail.ErrAttachmentPreviewTooLarge},
		{"no width", 0, 10, mail.ErrAttachmentPreviewMismatch},
		{"negative", 10, -1, mail.ErrAttachmentPreviewMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := mail.CheckPreviewImageSize(tt.width, tt.height); !errors.Is(err, tt.want) {
				t.Fatalf("CheckPreviewImageSize(%d, %d) = %v, want %v", tt.width, tt.height, err, tt.want)
			}
		})
	}
}
