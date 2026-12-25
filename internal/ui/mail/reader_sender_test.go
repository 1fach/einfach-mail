package mail

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

type senderRowHarness struct {
	tt *ui.Tester
}

func openSender(t *testing.T, name, address string) senderRowHarness {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	m := makeTestMessage(h.inboxRef, "x1", name, address, "Quarterly plan", "p", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(m, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for x1")))
	tt := newTester(t, h.renderShell, 1440, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Quarterly plan"); err != nil {
		t.Fatalf("select the message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for x1") }, "message opened")
	return senderRowHarness{tt: tt}
}

func (h senderRowHarness) text(t *testing.T, s string) ui.Rect {
	t.Helper()
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleText && info.Name == s && info.Bounds.X > 640 {
			return info.Bounds
		}
	}
	t.Fatalf("no reader text %q; texts %q", s, h.tt.Texts())
	return ui.Rect{}
}

func TestReaderPutsTheAddressBesideTheSenderName(t *testing.T) {
	h := openSender(t, "Ada Lin", "ada@example.test")
	name, address := h.text(t, "Ada Lin"), h.text(t, "ada@example.test")
	if address.X < name.X+name.W {
		t.Errorf("the address starts at x %v, inside the name that ends at %v", address.X, name.X+name.W)
	}
	if math.Abs(float64(address.Y+address.H-name.Y-name.H)) > 4 {
		t.Errorf("the address bottom %v and the name bottom %v are on different lines", address.Y+address.H, name.Y+name.H)
	}
}

func TestReaderKeepsTheAddressWhenTheNameIsTooLong(t *testing.T) {
	long := strings.Repeat("Extraordinarily Long Name ", 8)
	h := openSender(t, long, "ada@example.test")
	name, address := h.text(t, strings.TrimSpace(long)), h.text(t, "ada@example.test")
	if address.W == 0 || address.X+address.W > 1440 || address.Y < name.Y+name.H-1 {
		t.Errorf("the address at %v is not shown under the name at %v", address, name)
	}
}

func TestReaderShowsBothWhenTheNameLooksLikeAnAddress(t *testing.T) {
	h := openSender(t, "boss@corp.example.test", "other@example.test")
	h.text(t, "boss@corp.example.test")
	h.text(t, "other@example.test")
}

func TestReaderSeparatesTheSubjectFromTheSenderBy16(t *testing.T) {
	h := openSender(t, "Ada Lin", "ada@example.test")
	var subject ui.Rect
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleHeading && info.Name == "Quarterly plan" && info.Bounds.X > 640 {
			subject = info.Bounds
		}
	}
	avatar, ok := h.tt.AccessByRole(ui.RoleImage, "Ada Lin")
	if !ok {
		t.Fatalf("no sender avatar; texts %q", h.tt.Texts())
	}
	if got := avatar.Bounds.Y - (subject.Y + subject.H); math.Abs(float64(got-theme.SpaceL)) > 1 {
		t.Errorf("gap between the subject and the sender = %v, want %v", got, theme.SpaceL)
	}
}
