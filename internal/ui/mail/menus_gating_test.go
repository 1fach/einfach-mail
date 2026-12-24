package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
)

func TestAttachmentMenuSaveIsDisabledWithoutAFileService(t *testing.T) {
	h, tt, _, _, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	h.view.opts.AttachmentFiles = nil
	tt.Frame()
	rect, ok := attachmentRect(tt, "report.txt")
	if !ok {
		t.Fatalf("the attachment row is not shown; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	err := chooseMenuItem(tt, "Save as…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("Save as… with no file service = %v, want a disabled item", err)
	}
	closeMenu(tt)
}

func TestAnAttachmentTooLargeToDownloadHasNoMenu(t *testing.T) {
	_, tt, _, _, _ := attachmentReaderHarness(t, "huge.bin", "application/octet-stream",
		make([]byte, domainmail.MaxAttachmentDownloadBytes+1))
	rect, ok := attachmentRect(tt, "huge.bin")
	if !ok {
		t.Fatalf("the attachment row is not shown; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	if got := shownMenu(tt); got != nil {
		t.Errorf("a too-large attachment offers the menu %q", got)
	}
	closeMenu(tt)
}

func TestAFlaggedMessageLightsItsCompleteFlagCapsule(t *testing.T) {
	_, tt := openedHarness(t, allMailCapabilities())
	flag, ok := capsuleButton(tt, "Flag")
	if !ok || flag.Checked {
		t.Fatalf("Flag before flagging = %+v, ok=%v, want an unlit toggle", flag, ok)
	}
	clickCommandBarAction(t, tt, "Flag")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Flagged for follow-up") }, "the flag to be set")
	complete, ok := capsuleButton(tt, "Complete flag")
	if !ok || !complete.Checked {
		t.Errorf("Complete flag = %+v, ok=%v, want a lit toggle for a flagged message", complete, ok)
	}
	if info, ok := tt.AccessByRole(ui.RoleToggleButton, "Complete flag"); !ok || !info.Checked {
		t.Errorf("Complete flag is not exposed as a pressed toggle: %+v, ok=%v", info, ok)
	}
}
