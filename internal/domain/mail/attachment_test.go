package mail_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestAttachmentIDValidationAndRedaction(t *testing.T) {
	t.Parallel()

	if _, err := mail.NewAttachmentID(""); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("empty id err = %v, want ErrInvalidAttachmentID", err)
	}
	if _, err := mail.NewAttachmentID("   \t "); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("blank id err = %v, want ErrInvalidAttachmentID", err)
	}
	if _, err := mail.NewAttachmentID("att\x00id"); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("control char id err = %v, want ErrInvalidAttachmentID", err)
	}
	if _, err := mail.NewAttachmentID("att\nid"); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("newline id err = %v, want ErrInvalidAttachmentID", err)
	}
	if _, err := mail.NewAttachmentID(string([]byte{0xff, 0xfe})); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("invalid utf8 id err = %v, want ErrInvalidAttachmentID", err)
	}
	maxID := strings.Repeat("a", mail.MaxAttachmentIDBytes)
	if id, err := mail.NewAttachmentID(maxID); err != nil || id.Value() != maxID {
		t.Fatalf("exact max id = %v, %v", id, err)
	}
	if _, err := mail.NewAttachmentID(maxID + "x"); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("oversized id err = %v, want ErrInvalidAttachmentID", err)
	}

	secretID := "secret-attachment-id-42"
	id, err := mail.NewAttachmentID(secretID)
	if err != nil {
		t.Fatalf("NewAttachmentID: %v", err)
	}
	for _, formatted := range []string{
		id.String(),
		id.GoString(),
		fmt.Sprintf("%s", id),
		fmt.Sprintf("%v", id),
		fmt.Sprintf("%+v", id),
		fmt.Sprintf("%#v", id),
	} {
		if strings.Contains(formatted, secretID) {
			t.Errorf("AttachmentID leaked raw value in %q", formatted)
		}
	}
}

func TestSanitizeAttachmentName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", "report.pdf", "report.pdf"},
		{"unix path", "../../etc/passwd", "passwd"},
		{"windows path", `C:\Users\alice\invoice.pdf`, "invoice.pdf"},
		{"mixed separators", `a/b\c/notes.txt`, "notes.txt"},
		{"trailing slash", "dir/", "attachment"},
		{"nul and controls", "a\x00b\rc\nd\te.txt", "abcde.txt"},
		{"bidi overrides and isolates", "inv\u202Efdp\u2066\u2069\u061C\u200E\u200F.exe", "invfdp.exe"},
		{"format char Cf", "re\u200Bport.pdf", "report.pdf"},
		{"unsafe path chars", `a:b*c?d"e<f>g|h.txt`, "a_b_c_d_e_f_g_h.txt"},
		{"leading and trailing dots/spaces", "  ..report.pdf..  ", "report.pdf"},
		{"only dots", "...", "attachment"},
		{"empty", "", "attachment"},
		{"invalid utf8", "ok\xff\xfename.txt", "okname.txt"},
		{"windows CON", "CON", "_CON"},
		{"windows con.txt", "con.txt", "_con.txt"},
		{"windows NUL.pdf", "NUL.pdf", "_NUL.pdf"},
		{"windows COM9.csv", "COM9.csv", "_COM9.csv"},
		{"windows LPT1", "lpt1", "_lpt1"},
		{"windows COM0 not reserved", "COM0.txt", "COM0.txt"},
		{"windows CON1 not reserved", "CON1.txt", "CON1.txt"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mail.SanitizeAttachmentName(tc.raw); got != tc.want {
				t.Errorf("SanitizeAttachmentName(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	t.Run("every reserved Windows device name is prefixed", func(t *testing.T) {
		names := []string{"CON", "PRN", "AUX", "NUL"}
		for i := 1; i <= 9; i++ {
			names = append(names, fmt.Sprintf("COM%d", i), fmt.Sprintf("LPT%d", i))
		}
		for _, base := range names {
			for _, raw := range []string{base, base + ".txt", strings.ToLower(base) + ".pdf"} {
				if got := mail.SanitizeAttachmentName(raw); got != "_"+raw {
					t.Errorf("SanitizeAttachmentName(%q) = %q, want %q", raw, got, "_"+raw)
				}
			}
		}
	})

	t.Run("exact 180 byte name is kept and 181 byte name is truncated", func(t *testing.T) {
		exact := strings.Repeat("a", mail.MaxAttachmentNameBytes-len(".pdf")) + ".pdf"
		if len(exact) != mail.MaxAttachmentNameBytes {
			t.Fatalf("test setup: len = %d", len(exact))
		}
		if got := mail.SanitizeAttachmentName(exact); got != exact {
			t.Fatalf("180 byte name changed: len %d", len(got))
		}
		over := strings.Repeat("a", mail.MaxAttachmentNameBytes-len(".pdf")+1) + ".pdf"
		got := mail.SanitizeAttachmentName(over)
		if len(got) != mail.MaxAttachmentNameBytes || !strings.HasSuffix(got, ".pdf") {
			t.Fatalf("181 byte name = len %d %q, want 180 bytes ending .pdf", len(got), got[len(got)-8:])
		}
		// Multi-byte rune straddling the 180 byte boundary is dropped whole.
		multi := strings.Repeat("a", 179) + "é"
		if got := mail.SanitizeAttachmentName(multi); !utf8.ValidString(got) || len(got) > mail.MaxAttachmentNameBytes {
			t.Fatalf("multi-byte boundary name invalid: len %d", len(got))
		}
	})

	t.Run("cap 180 bytes preserving extension", func(t *testing.T) {
		longStem := strings.Repeat("é", 120) // 240 UTF-8 bytes
		got := mail.SanitizeAttachmentName(longStem + ".pdf")
		if len(got) > mail.MaxAttachmentNameBytes {
			t.Fatalf("len = %d > %d", len(got), mail.MaxAttachmentNameBytes)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("truncated name is not valid UTF-8: %q", got)
		}
		if !strings.HasSuffix(got, ".pdf") {
			t.Fatalf("extension lost: %q", got)
		}
	})

	t.Run("long extension over 32 bytes not preserved", func(t *testing.T) {
		longExt := "." + strings.Repeat("x", 40)
		raw := strings.Repeat("a", 160) + longExt
		got := mail.SanitizeAttachmentName(raw)
		if len(got) > mail.MaxAttachmentNameBytes {
			t.Fatalf("len = %d > %d", len(got), mail.MaxAttachmentNameBytes)
		}
	})
}

func TestSanitizeAttachmentContentType(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw  string
		want string
	}{
		{"application/pdf", "application/pdf"},
		{"TEXT/PLAIN; charset=utf-8", "text/plain"},
		{"image/PNG; name=photo.png", "image/png"},
		{"", "application/octet-stream"},
		{"not-a-mime-type", "application/octet-stream"},
		{"text/plain\r\nX-Injected: 1", "application/octet-stream"},
		{strings.Repeat("a", 200) + "/b", "application/octet-stream"},
	}
	for _, tc := range cases {
		if got := mail.SanitizeAttachmentContentType(tc.raw); got != tc.want {
			t.Errorf("SanitizeAttachmentContentType(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestAttachmentTypesLimitsAndRedaction(t *testing.T) {
	t.Parallel()

	id, err := mail.NewAttachmentID("att-1")
	if err != nil {
		t.Fatalf("NewAttachmentID: %v", err)
	}
	if _, err := mail.NewAttachment(mail.AttachmentID{}, "a.txt", "text/plain", shared.None[int64](), mail.AttachmentKindFile, false); !errors.Is(err, mail.ErrInvalidAttachmentID) {
		t.Fatalf("zero id err = %v, want ErrInvalidAttachmentID", err)
	}

	att, err := mail.NewAttachment(id, "../secret-plan.pdf", "APPLICATION/PDF; name=x", shared.Some(int64(1024)), mail.AttachmentKindFile, false)
	if err != nil {
		t.Fatalf("NewAttachment: %v", err)
	}
	if att.Name() != "secret-plan.pdf" || att.ContentType() != "application/pdf" || att.IsTooLargeToDownload() {
		t.Fatalf("unexpected attachment: name=%q ct=%q large=%v", att.Name(), att.ContentType(), att.IsTooLargeToDownload())
	}

	tooLargeAtt, err := mail.NewAttachment(id, "big.pdf", "application/pdf", shared.Some(mail.MaxAttachmentDownloadBytes+1), mail.AttachmentKindFile, false)
	if err != nil {
		t.Fatalf("NewAttachment large: %v", err)
	}
	if !tooLargeAtt.IsTooLargeToDownload() {
		t.Fatal("expected IsTooLargeToDownload() == true")
	}

	rawBytes := []byte("secret-file-payload")
	data, err := mail.NewAttachmentData(att, rawBytes)
	if err != nil {
		t.Fatalf("NewAttachmentData: %v", err)
	}
	rawBytes[0] = 'X'
	if !bytes.Equal(data.Bytes(), []byte("secret-file-payload")) {
		t.Fatal("NewAttachmentData did not copy input slice")
	}
	gotBytes := data.Bytes()
	gotBytes[0] = 'Y'
	if !bytes.Equal(data.Bytes(), []byte("secret-file-payload")) {
		t.Fatal("AttachmentData.Bytes did not return defensive copy")
	}

	oversized := make([]byte, mail.MaxAttachmentDownloadBytes+1)
	if _, err := mail.NewAttachmentData(att, oversized); !errors.Is(err, mail.ErrAttachmentTooLarge) {
		t.Fatalf("oversized AttachmentData err = %v, want ErrAttachmentTooLarge", err)
	}

	// OutgoingAttachment limits and Draft.WithAttachments
	if _, err := mail.NewOutgoingAttachment("empty.txt", "text/plain", nil); !errors.Is(err, mail.ErrEmptyAttachment) {
		t.Fatalf("empty outgoing err = %v, want ErrEmptyAttachment", err)
	}
	if _, err := mail.NewOutgoingAttachment("huge.pdf", "application/pdf", oversized); !errors.Is(err, mail.ErrAttachmentTooLarge) {
		t.Fatalf("oversized outgoing err = %v, want ErrAttachmentTooLarge", err)
	}

	src := []byte("hello-outgoing")
	out, err := mail.NewOutgoingAttachment("dir/secret-outgoing.txt", "text/plain", src)
	if err != nil {
		t.Fatalf("NewOutgoingAttachment: %v", err)
	}
	src[0] = 'Z'
	if !bytes.Equal(out.Bytes(), []byte("hello-outgoing")) {
		t.Fatal("NewOutgoingAttachment did not defensively copy bytes")
	}
	if out.Name() != "secret-outgoing.txt" {
		t.Fatalf("out.Name() = %q", out.Name())
	}

	// Count limit
	tooMany := make([]mail.OutgoingAttachment, mail.MaxOutgoingAttachments+1)
	for i := range tooMany {
		tooMany[i] = out
	}
	if err := mail.ValidateOutgoingAttachments(tooMany); !errors.Is(err, mail.ErrTooManyAttachments) {
		t.Fatalf("too many err = %v, want ErrTooManyAttachments", err)
	}

	// Cumulative size limit
	chunk13MiB, err := mail.NewOutgoingAttachment("a.bin", "application/octet-stream", bytes.Repeat([]byte("a"), 13*1024*1024))
	if err != nil {
		t.Fatalf("chunk13MiB: %v", err)
	}
	if err := mail.ValidateOutgoingAttachments([]mail.OutgoingAttachment{chunk13MiB, chunk13MiB}); !errors.Is(err, mail.ErrAttachmentTooLarge) {
		t.Fatalf("total over 25MiB err = %v, want ErrAttachmentTooLarge", err)
	}

	// Draft.WithAttachments
	rec, _ := mail.ParseRecipient("alice@example.test")
	subj, _ := mail.ParseSubject("Budget")
	draft, err := mail.NewDraft(rec, subj, "body").WithAttachments([]mail.OutgoingAttachment{out})
	if err != nil {
		t.Fatalf("WithAttachments: %v", err)
	}
	gotList := draft.Attachments()
	if len(gotList) != 1 || gotList[0].Name() != "secret-outgoing.txt" {
		t.Fatalf("draft.Attachments() = %d items", len(gotList))
	}
	gotList[0] = mail.OutgoingAttachment{}
	if draft.Attachments()[0].Name() != "secret-outgoing.txt" {
		t.Fatal("Draft.Attachments() was not defensively copied")
	}
	if _, err := mail.NewDraft(rec, subj, "body").WithAttachments(tooMany); !errors.Is(err, mail.ErrTooManyAttachments) {
		t.Fatalf("Draft.WithAttachments(tooMany) err = %v", err)
	}

	// Attachment redaction is asserted directly, not only through fmt.Sprintf.
	wantRedacted := "Attachment(" + shared.Redacted + ")"
	if att.String() != wantRedacted || att.GoString() != wantRedacted {
		t.Fatalf("Attachment String/GoString = %q / %q, want %q", att.String(), att.GoString(), wantRedacted)
	}
	for _, verb := range []string{"%v", "%s", "%+v", "%#v", "%d", "%q"} {
		if got := fmt.Sprintf(verb, att); got != wantRedacted {
			t.Errorf("Sprintf(%s, att) = %q, want %q", verb, got, wantRedacted)
		}
	}
	combined := fmt.Sprintf("%v/%#v/%s", att, att, att)
	for _, secret := range []string{att.ID().Value(), att.Name(), att.ContentType()} {
		if strings.Contains(att.String(), secret) || strings.Contains(att.GoString(), secret) || strings.Contains(combined, secret) {
			t.Errorf("Attachment rendering leaked %q", secret)
		}
	}

	// Redaction checks
	secrets := []string{"att-1", "secret-plan.pdf", "secret-file-payload", "secret-outgoing.txt", "hello-outgoing", "alice@example.test", "Budget"}
	values := []any{att, data, out, draft}
	for _, val := range values {
		for _, verb := range []string{"%s", "%v", "%+v", "%#v"} {
			rendered := fmt.Sprintf(verb, val)
			for _, secret := range secrets {
				if strings.Contains(rendered, secret) {
					t.Errorf("%T with %s leaked %q in %q", val, verb, secret, rendered)
				}
			}
		}
	}
}

func TestEvaluateAttachmentOpenPolicy(t *testing.T) {
	t.Parallel()

	safeExts := []struct {
		name string
		ct   string
		data []byte
	}{
		{"notes.txt", "text/plain", []byte("plain notes")},
		{"data.csv", "text/csv", []byte("a,b\n1,2\n")},
		{"doc.pdf", "application/pdf", []byte("%PDF-1.7\n")},
		{"pic.png", "image/png", []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}},
		{"pic.jpg", "image/jpeg", []byte{0xff, 0xd8, 0xff}},
		{"pic.jpeg", "image/jpeg", []byte{0xff, 0xd8, 0xff}},
		{"pic.gif", "image/gif", []byte("GIF89a")},
		{"pic.webp", "image/webp", []byte("RIFF\x00\x00\x00\x00WEBP")},
		{"pic.bmp", "image/bmp", []byte("BM\x00\x00")},
		{"pic.tif", "image/tiff", []byte("II*\x00")},
		{"pic.tiff", "image/tiff", []byte("MM\x00*")},
		{"doc.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00}},
		{"sheet.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", []byte{'P', 'K', 0x03, 0x04}},
		{"slides.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", []byte{'P', 'K', 0x03, 0x04}},
		{"doc.odt", "application/vnd.oasis.opendocument.text", []byte{'P', 'K', 0x03, 0x04}},
		{"sheet.ods", "application/vnd.oasis.opendocument.spreadsheet", []byte{'P', 'K', 0x03, 0x04}},
		{"slides.odp", "application/vnd.oasis.opendocument.presentation", []byte{'P', 'K', 0x03, 0x04}},
		{"doc.rtf", "application/rtf", []byte(`{\rtf1 hello}`)},
		{"event.ics", "text/calendar", []byte("BEGIN:VCALENDAR\r\n")},
		{"card.vcf", "text/vcard", []byte("BEGIN:VCARD\r\n")},
		{"song.mp3", "audio/mpeg", []byte("ID3")},
		{"sound.wav", "audio/wav", []byte("RIFF")},
		{"sound.ogg", "audio/ogg", []byte("OggS")},
		{"sound.flac", "audio/flac", []byte("fLaC")},
		{"clip.mp4", "video/mp4", []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p'}},
		{"clip.webm", "video/webm", []byte{0x1a, 0x45, 0xdf, 0xa3}},
		{"clip.mov", "video/quicktime", []byte{0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p'}},
		{"UPPER.PDF", "application/pdf", []byte("%PDF-1.7")},
		{"report.pdf", "application/octet-stream", []byte("%PDF-1.7 clean")},
		{"report.pdf", "", []byte("%PDF-1.7 clean")},
		{"report.pdf", "binary/octet-stream", []byte("%PDF-1.7 clean")},
		{"notes.txt", "application/octet-stream", []byte("plain notes")},
	}
	for _, tc := range safeExts {
		if got := mail.EvaluateAttachmentOpenPolicy(tc.name, tc.ct, tc.data); got != mail.OpenPolicyConfirm {
			t.Errorf("EvaluateAttachmentOpenPolicy(%q, %q) = %v, want OpenPolicyConfirm", tc.name, tc.ct, got)
		}
	}

	blocked := []struct {
		label string
		name  string
		ct    string
		data  []byte
	}{
		{"exe ext", "tool.exe", "application/pdf", []byte("plain")},
		{"sh ext", "run.sh", "text/plain", []byte("echo hi")},
		{"desktop ext", "app.desktop", "text/plain", []byte("hello")},
		{"html ext", "page.html", "text/plain", []byte("hello")},
		{"svg ext", "img.svg", "image/png", []byte("hello")},
		{"docm ext", "macro.docm", "application/pdf", []byte("hello")},
		{"zip ext", "bundle.zip", "application/pdf", []byte{'P', 'K', 0x03, 0x04}},
		{"extensionless", "README", "text/plain", []byte("hello")},
		{"unknown ext", "file.xyz", "text/plain", []byte("hello")},
		{"octet-stream with ELF bytes", "report.pdf", "application/octet-stream", []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}},
		{"omitted type with ELF bytes", "report.pdf", "", []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}},
		{"octet-stream non-allowlisted ext", "payload.bin", "application/octet-stream", []byte("clean bytes")},
		{"binary octet-stream non-allowlisted ext", "payload.bin", "binary/octet-stream", []byte("clean bytes")},
		{"html mime", "notes.txt", "text/html", []byte("plain")},
		{"svg mime", "pic.png", "image/svg+xml", []byte{0x89, 'P', 'N', 'G'}},
		{"xml mime", "notes.txt", "application/xml", []byte("plain")},
		{"executable mime", "notes.txt", "application/x-executable", []byte("plain")},
		{"desktop mime", "notes.txt", "application/x-desktop", []byte("plain")},
		{"zip mime", "notes.txt", "application/zip", []byte("plain")},
		{"macro mime", "doc.docx", "application/vnd.ms-word.document.macroEnabled.12", []byte{'P', 'K', 0x03, 0x04}},
		{"shebang magic", "notes.txt", "text/plain", []byte("#!/bin/sh\nrm -rf /")},
		{"shebang with bom", "notes.txt", "text/plain", append([]byte{0xef, 0xbb, 0xbf}, []byte("#!/usr/bin/env bash")...)},
		{"ELF magic", "doc.pdf", "application/pdf", []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}},
		{"MZ magic", "doc.pdf", "application/pdf", []byte("MZ\x90\x00")},
		{"Mach-O magic", "doc.pdf", "application/pdf", []byte{0xcf, 0xfa, 0xed, 0xfe}},
		{"Desktop Entry magic", "notes.txt", "text/plain", []byte("\n[Desktop Entry]\nExec=sh")},
		{"HTML sniffing", "notes.txt", "text/plain", []byte("  <!DOCTYPE html><html></html>")},
		{"SVG sniffing", "pic.png", "image/png", []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>")},
		{"script sniffing", "notes.txt", "text/plain", []byte("hello <script>alert(1)</script>")},
		{"zip disguised as pdf", "doc.pdf", "application/pdf", []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00}},
		{"gzip disguised as txt", "notes.txt", "text/plain", []byte{0x1f, 0x8b, 0x08, 0x00}},
	}
	for _, tc := range blocked {
		t.Run(tc.label, func(t *testing.T) {
			if got := mail.EvaluateAttachmentOpenPolicy(tc.name, tc.ct, tc.data); got != mail.OpenPolicyBlocked {
				t.Errorf("EvaluateAttachmentOpenPolicy(%q, %q) = %v, want OpenPolicyBlocked", tc.name, tc.ct, got)
			}
		})
	}
}
