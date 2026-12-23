package mail

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

const rowLabel = "Alice <alice@example.test>. Quarterly report"

// renderAttachmentRow shows one synthetic message with the given attachment
// flag and returns the row's accessible description and its pixels.
func renderAttachmentRow(t *testing.T, flag domainshared.Option[bool]) (string, *image.RGBA) {
	t.Helper()
	return renderMessageRow(t, func(m domainmail.MessageMetadata) domainmail.MessageMetadata {
		return m.WithHasAttachments(flag)
	})
}

// renderMessageRow shows one synthetic message whose metadata is shaped by
// shape, and returns the row's accessible description and its pixels.
func renderMessageRow(t *testing.T, shape func(domainmail.MessageMetadata) domainmail.MessageMetadata) (string, *image.RGBA) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "report", "Alice", "alice@example.test", "Quarterly report", "Numbers inside",
		h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg = domainmail.NewMessage(msg.Folder(), msg.ID(), shape(msg.Metadata()))
	h.cache.SeedMessage(msg, domainshared.None[domainmail.MessageBody]())

	tt := newTester(t, h.renderShell, 1280, 800)
	h.waitSynced(t, tt)
	t.Cleanup(h.view.Close)

	info, ok := tt.AccessNamed(rowLabel)
	if !ok {
		t.Fatalf("message row %q not found in %q", rowLabel, tt.Texts())
	}
	full := tt.Image()
	b := info.Bounds
	crop := image.NewRGBA(image.Rect(0, 0, int(b.W), int(b.H)))
	for y := 0; y < crop.Bounds().Dy(); y++ {
		for x := 0; x < crop.Bounds().Dx(); x++ {
			crop.Set(x, y, full.At(int(b.X)+x, int(b.Y)+y))
		}
	}
	return info.Description, crop
}

func samePixels(a, b *image.RGBA) bool {
	return a.Bounds() == b.Bounds() && string(a.Pix) == string(b.Pix)
}

func TestMessageRowShowsPaperclipOnlyForKnownAttachments(t *testing.T) {
	withDesc, withPixels := renderAttachmentRow(t, domainshared.Some(true))
	withoutDesc, withoutPixels := renderAttachmentRow(t, domainshared.Some(false))
	unknownDesc, unknownPixels := renderAttachmentRow(t, domainshared.None[bool]())

	if !strings.Contains(withDesc, "Has attachments") {
		t.Errorf("row with attachments describes itself as %q, want it to include %q", withDesc, "Has attachments")
	}
	for name, desc := range map[string]string{"without": withoutDesc, "unknown": unknownDesc} {
		if strings.Contains(desc, "attachment") {
			t.Errorf("%s: row describes itself as %q, want no attachment text", name, desc)
		}
	}
	if samePixels(withPixels, withoutPixels) {
		t.Error("the row with attachments paints the same pixels as the row without, want a paperclip")
	}
	if !samePixels(withoutPixels, unknownPixels) {
		t.Error("a known-false row and an unknown row differ, want neither to show an icon")
	}
}

func TestMessageRowSummaryPlacesAttachmentsBeforeThePreview(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "report", "Alice", "alice@example.test", "Quarterly report", "Numbers inside",
		h.now.Add(-time.Hour), domainmail.ReadStateUnread, domainshared.Some(domainmail.FollowUpFlagged))
	msg = domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithHasAttachments(domainshared.Some(true)))
	summary := summarizeMessageRow(msg, components.ClockAt(time.UTC, h.now))

	if !summary.hasAttachments {
		t.Fatal("summary.hasAttachments = false, want true")
	}
	details := summary.accessibleDetails
	flagged, attached, preview := strings.Index(details, "Flagged"), strings.Index(details, "Has attachments"), strings.Index(details, "Numbers inside")
	if flagged < 0 || attached < flagged || preview < attached {
		t.Fatalf("details = %q, want Flagged, then Has attachments, then the preview", details)
	}
}
