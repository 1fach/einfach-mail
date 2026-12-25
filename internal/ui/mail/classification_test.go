package mail

import (
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	focusedRow   = "Alice <alice@example.test>. Budget review"
	unlabeledRow = "Bob <bob@example.test>. Plain note"
	otherRow     = "Carol <carol@example.test>. Weekly digest"
)

func classified(m domainmail.Message, c domainmail.InferenceClassification) domainmail.Message {
	return domainmail.NewMessage(m.Folder(), m.ID(), m.Metadata().WithInferenceClassification(domainshared.Some(c)))
}

type classificationHarness struct {
	*mailTestHarness
	tt *ui.Tester
}

func newClassificationHarness(t *testing.T, caps domainaccount.Capabilities) *classificationHarness {
	t.Helper()
	return newSizedClassificationHarness(t, caps, 1600, 800)
}

func newSizedClassificationHarness(t *testing.T, caps domainaccount.Capabilities, width, height int) *classificationHarness {
	t.Helper()
	h := newMailTestHarness(t, caps)
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	body := func(id string) domainshared.Option[domainmail.MessageBody] {
		return domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+id))
	}
	f := classified(makeTestMessage(h.inboxRef, "f1", "Alice", "alice@example.test", "Budget review", "Focused preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, none), domainmail.InferenceClassificationFocused)
	u := makeTestMessage(h.inboxRef, "u1", "Bob", "bob@example.test", "Plain note", "Unclassified preview", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, none)
	o := classified(makeTestMessage(h.inboxRef, "o1", "Carol", "carol@example.test", "Weekly digest", "Other preview", h.now.Add(-3*time.Hour), domainmail.ReadStateUnread, none), domainmail.InferenceClassificationOther)
	for _, m := range []domainmail.Message{f, u, o} {
		h.cache.SeedMessage(m, body(m.ID().Value()))
	}
	tt := newTester(t, h.renderShell, float32(width), float32(height))
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	return &classificationHarness{mailTestHarness: h, tt: tt}
}

func (h *classificationHarness) hasRow(label string) bool {
	_, ok := h.tt.AccessNamed(label)
	return ok
}

func (h *classificationHarness) tab(name string) (ui.AccessInfo, bool) {
	return h.tt.AccessByRole(ui.RoleTab, name)
}

func (h *classificationHarness) clickTab(t *testing.T, name string) {
	t.Helper()
	info, ok := h.tab(name)
	if !ok {
		t.Fatalf("tab %q not shown; texts=%q", name, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	h.tt.Frame()
}

func (h *classificationHarness) open(t *testing.T, row, bodyID string) {
	t.Helper()
	if err := h.tt.Click(row); err != nil {
		t.Fatalf("select %q: %v", row, err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Body for " + bodyID) }, "message opened")
}

func (h *classificationHarness) clickButton(t *testing.T, label string) {
	t.Helper()
	clickCommandBarAction(t, h.tt, label)
}

// viewCommand reads the view's own command list, which drives the capsules, the
// More menu and the row menu alike.
func viewCommand(v *View, label string) (components.Command, bool) {
	for _, cmd := range v.messageCommands(v.mainReader) {
		if cmd.Label == label {
			return cmd, true
		}
	}
	return components.Command{}, false
}

// requireCommandDisabled also finds a command that has folded into the More
// menu.
func requireCommandDisabled(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if info, ok := readerButton(tt, label); ok {
		if !info.Disabled {
			t.Errorf("%q is enabled, want disabled", label)
		}
		return
	}
	if err := tt.Click("More"); err != nil {
		t.Errorf("%q is not in the toolbar and there is no More menu: %v", label, err)
		return
	}
	defer closeMenu(tt)
	if err := chooseMenuItem(tt, label); err == nil || !strings.Contains(err.Error(), "is disabled") {
		t.Errorf("choosing %q in the More menu = %v, want a disabled item", label, err)
	}
}

func TestInboxTabsShowOnlyWhereTheServerClassifiesInboxMail(t *testing.T) {
	t.Run("inbox of a capable account with classified mail", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		for _, name := range []string{"Focused", "Other"} {
			if _, ok := h.tab(name); !ok {
				t.Errorf("tab %q missing; texts=%q", name, h.tt.Texts())
			}
		}
		if info, _ := h.tab("Focused"); !info.Selected {
			t.Error("Focused is not the selected tab by default")
		}
	})
	t.Run("account without the capability", func(t *testing.T) {
		h := newClassificationHarness(t, capsWithout(domainaccount.MailActionSetInferenceClassification))
		if _, ok := h.tab("Focused"); ok {
			t.Error("Focused tab shown without the capability")
		}
		for _, row := range []string{focusedRow, unlabeledRow, otherRow} {
			if !h.hasRow(row) {
				t.Errorf("row %q missing: an account without the capability lists every message", row)
			}
		}
	})
	t.Run("another folder", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		h.cache.SeedMessage(classified(makeTestMessage(h.archiveRef, "a1", "Dan", "dan@example.test", "Archived", "p", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()), domainmail.InferenceClassificationOther), domainshared.None[domainmail.MessageBody]())
		if err := h.tt.Click("Archive"); err != nil {
			t.Fatalf("select Archive: %v", err)
		}
		waitMailUntil(t, h.tt, func() bool { return h.hasRow("Dan <dan@example.test>. Archived") }, "archive listed")
		if _, ok := h.tab("Focused"); ok {
			t.Error("Focused tab shown outside the Inbox")
		}
	})
	t.Run("inbox without any classified message", func(t *testing.T) {
		h := newMailTestHarness(t, fullCaps())
		h.cache.SeedMessage(makeTestMessage(h.inboxRef, "u1", "Bob", "bob@example.test", "Plain note", "p", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()), domainshared.None[domainmail.MessageBody]())
		tt := newTester(t, h.renderShell, 1600, 800)
		defer h.view.Close()
		h.waitSynced(t, tt)
		if _, ok := tt.AccessByRole(ui.RoleTab, "Focused"); ok {
			t.Error("tabs shown while no message carries a classification")
		}
		if _, ok := tt.AccessNamed(unlabeledRow); !ok {
			t.Error("the unclassified message is hidden")
		}
	})
}

func TestFocusedTabListsFocusedAndUnclassifiedAndOtherTabListsOther(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	if !h.hasRow(focusedRow) || !h.hasRow(unlabeledRow) || h.hasRow(otherRow) {
		t.Fatalf("Focused tab rows wrong; texts=%q", h.tt.Texts())
	}
	h.clickTab(t, "Other")
	if h.hasRow(focusedRow) || h.hasRow(unlabeledRow) || !h.hasRow(otherRow) {
		t.Fatalf("Other tab rows wrong; texts=%q", h.tt.Texts())
	}
	if info, _ := h.tab("Other"); !info.Selected {
		t.Error("Other is not selected after clicking it")
	}
	if info, _ := h.tab("Focused"); info.Selected {
		t.Error("Focused is still selected after clicking Other")
	}
}

func TestOtherTabAnnouncesItsCountsAndUnreadMail(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	info, ok := h.tab("Other")
	if !ok {
		t.Fatal("Other tab missing")
	}
	if !strings.Contains(info.Description, "1 message") || !strings.Contains(info.Description, "1 unread") {
		t.Errorf("Other description = %q, want the total and unread counts", info.Description)
	}
	focused, _ := h.tab("Focused")
	if !strings.Contains(focused.Description, "2 messages") || !strings.Contains(focused.Description, "0 unread") {
		t.Errorf("Focused description = %q, want 2 messages and 0 unread", focused.Description)
	}
}

func TestSwitchingFolderReturnsToFocused(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.clickTab(t, "Other")
	if err := h.tt.Click("Archive"); err != nil {
		t.Fatalf("select Archive: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { _, ok := h.tab("Focused"); return !ok }, "archive selected")
	if err := h.tt.Click("Inbox"); err != nil {
		t.Fatalf("select Inbox: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { info, ok := h.tab("Focused"); return ok && info.Selected }, "Focused selected again")
}

func TestAnEmptyTabOffersTheOtherOne(t *testing.T) {
	t.Run("Focused is empty", func(t *testing.T) {
		h := newMailTestHarness(t, fullCaps())
		h.cache.SeedMessage(classified(makeTestMessage(h.inboxRef, "o1", "Carol", "carol@example.test", "Weekly digest", "p", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()), domainmail.InferenceClassificationOther), domainshared.None[domainmail.MessageBody]())
		tt := newTester(t, h.renderShell, 1600, 800)
		defer h.view.Close()
		h.waitSynced(t, tt)
		if !tt.HasText("No Focused messages.") {
			t.Fatalf("empty Focused tab shows no notice; texts=%q", tt.Texts())
		}
		if err := tt.Click("Show Other"); err != nil {
			t.Fatalf("click Show Other: %v", err)
		}
		waitMailUntil(t, tt, func() bool { _, ok := tt.AccessNamed(otherRow); return ok }, "Other listed")
		if info, _ := tt.AccessByRole(ui.RoleTab, "Other"); !info.Selected {
			t.Error("Other is not selected after Show Other")
		}
	})
	t.Run("Other is empty", func(t *testing.T) {
		h := newMailTestHarness(t, fullCaps())
		h.cache.SeedMessage(classified(makeTestMessage(h.inboxRef, "f1", "Alice", "alice@example.test", "Budget review", "p", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()), domainmail.InferenceClassificationFocused), domainshared.None[domainmail.MessageBody]())
		tt := newTester(t, h.renderShell, 1600, 800)
		defer h.view.Close()
		h.waitSynced(t, tt)
		info, ok := tt.AccessByRole(ui.RoleTab, "Other")
		if !ok {
			t.Fatal("Other tab missing")
		}
		tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
		tt.Frame()
		if !tt.HasText("No Other messages.") {
			t.Fatalf("empty Other tab shows no notice; texts=%q", tt.Texts())
		}
		if err := tt.Click("Show Focused"); err != nil {
			t.Fatalf("click Show Focused: %v", err)
		}
		waitMailUntil(t, tt, func() bool { _, ok := tt.AccessNamed(focusedRow); return ok }, "Focused listed")
	})
}

func TestInboxSearchListsBothTabsWithoutTheTabs(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	if err := h.tt.Click(searchField); err != nil {
		t.Fatalf("focus the search field: %v", err)
	}
	h.tt.Type("e")
	h.tt.Frame()
	waitMailUntil(t, h.tt, func() bool { return h.hasRow(focusedRow) && h.hasRow(otherRow) }, "results from both tabs")
	if _, ok := h.tab("Focused"); ok {
		t.Error("tabs are shown over search results")
	}
}

func TestOpenedMessageNamesItsInboxViewOnlyWhereTheTabsDoNot(t *testing.T) {
	t.Run("the tab already says it", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		h.open(t, focusedRow, "message-f1")
		if h.tt.HasText("In Focused") || h.tt.HasText("In Other") {
			t.Errorf("a badge repeats the Focused tab; texts=%q", h.tt.Texts())
		}
		h.clickTab(t, "Other")
		h.open(t, otherRow, "message-o1")
		if h.tt.HasText("In Focused") || h.tt.HasText("In Other") {
			t.Errorf("a badge repeats the Other tab; texts=%q", h.tt.Texts())
		}
	})
	t.Run("search results have no tabs", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		if err := h.tt.Click(searchField); err != nil {
			t.Fatalf("focus the search field: %v", err)
		}
		h.tt.Type("e")
		h.tt.Frame()
		waitMailUntil(t, h.tt, func() bool { return h.hasRow(focusedRow) && h.hasRow(otherRow) }, "results from both tabs")
		h.open(t, focusedRow, "message-f1")
		if !h.tt.HasText("In Focused") || h.tt.HasText("In Other") {
			t.Errorf("Focused result badge wrong; texts=%q", h.tt.Texts())
		}
		h.open(t, otherRow, "message-o1")
		if !h.tt.HasText("In Other") || h.tt.HasText("In Focused") {
			t.Errorf("Other result badge wrong; texts=%q", h.tt.Texts())
		}
	})
}

func TestBadgeNamesTheViewWhenASyncMovesTheOpenMessageOutOfItsTab(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.open(t, focusedRow, "message-f1")
	id, _ := h.view.mainReader.selectedMessageID()
	h.view.commit(func() { h.view.patchCachedInferenceClassification(id, domainmail.InferenceClassificationOther) })
	h.tt.Frame()
	if !h.tt.HasText("In Other") {
		t.Errorf("the Focused tab does not say the open message is now in Other; texts=%q", h.tt.Texts())
	}
}

func TestMoveToOtherWritesOnceAndOffersToShowOther(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.open(t, focusedRow, "message-f1")
	h.clickButton(t, "Move to Other")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Other.") }, "moved to Other")

	if got := h.provider.Count("SetMessageInferenceClassification"); got != 1 {
		t.Errorf("message writes = %d, want 1", got)
	}
	if got := len(h.provider.SenderOverrides()); got != 0 {
		t.Errorf("sender rules = %d, want 0 for a one-off move", got)
	}
	if h.hasRow(focusedRow) {
		t.Error("the moved message is still listed in Focused")
	}
	if err := h.tt.Click("Show Other"); err != nil {
		t.Fatalf("click Show Other: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.hasRow(focusedRow) }, "message listed under Other")
}

func TestAlwaysMoveToOtherSavesTheSenderRule(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.open(t, focusedRow, "message-f1")
	h.clickButton(t, "Always move to Other")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Other. Future messages from this sender go to Other.") }, "rule saved")

	rules := h.provider.SenderOverrides()
	if len(rules) != 1 || rules[0].ClassifyAs() != domainmail.InferenceClassificationOther {
		t.Fatalf("sender rules = %v, want one rule to Other", rules)
	}
	if got := h.provider.Count("SetMessageInferenceClassification"); got != 1 {
		t.Errorf("message writes = %d, want 1", got)
	}
}

func TestMoveToFocusedFromOther(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.clickTab(t, "Other")
	h.open(t, otherRow, "message-o1")
	h.clickButton(t, "Move to Focused")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Focused.") }, "moved to Focused")
	if err := h.tt.Click("Show Focused"); err != nil {
		t.Fatalf("click Show Focused: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.hasRow(otherRow) }, "message listed under Focused")
}

func TestAlwaysMoveReportsAMovedMessageWhenTheRuleFails(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"definite failure": {errors.New("rule rejected"), "Moved to Other, but the rule for future messages was not saved."},
		"unknown outcome":  {appmail.ErrSenderClassificationOutcomeUnknown, "Moved to Other, but the rule for future messages may not have been saved."},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newClassificationHarness(t, fullCaps())
			h.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
				return 0, tc.err
			}
			h.open(t, focusedRow, "message-f1")
			h.clickButton(t, "Always move to Other")
			waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(tc.want) }, tc.want)
			if got := h.provider.Count("SetSenderInferenceClassificationOverride"); got != 1 {
				t.Errorf("rule writes = %d, want exactly 1 and no retry", got)
			}
			for _, text := range h.tt.Texts() {
				if strings.Contains(text, "alice@example.test") && strings.Contains(text, "rule") {
					t.Errorf("failure text %q names an address", text)
				}
			}
		})
	}
}

func TestAFailedSenderRuleStaysInTheReaderThatMovedTheMessage(t *testing.T) {
	for _, mode := range []string{"Mail showing", "Mail hidden"} {
		t.Run(mode, func(t *testing.T) {
			h := newClassificationHarness(t, fullCaps())
			host := &fakePopoutHost{t: t}
			h.view.commit(func() { h.view.opts.PopoutHost = host })
			h.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
				return 0, appmail.ErrSenderClassificationOutcomeUnknown
			}
			h.open(t, focusedRow, "message-f1")
			click(t, h.tt, "Pop out")
			reader := host.only().tester()
			h.open(t, unlabeledRow, "message-u1")
			if mode == "Mail hidden" {
				h.view.Hide()
			}
			clickCommandBarAction(t, reader, "Always move to Other")
			const want = "Moved to Other, but the rule for future messages may not have been saved."
			waitMailUntil(t, reader, func() bool { return roleOf(reader, ui.RoleAlert, want) }, "the reader's rule outcome")
			if mode == "Mail hidden" {
				h.view.Show("")
			}
			waitMailUntil(t, h.tt, func() bool {
				return h.tt.HasText("Body for message-u1")
			}, "the main reader's message")
			if h.tt.HasText(want) {
				t.Fatal("the rule outcome also appeared in the main window")
			}
		})
	}
}

func TestAMessageWriteFailureShowsAPermissionReviewOnAccessDenied(t *testing.T) {
	h := newClassificationHarness(t, fullCaps().WithWritePermissionReview())
	h.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
		return 0, appshared.ErrAccessDenied
	}
	h.open(t, focusedRow, "message-f1")
	h.clickButton(t, "Move to Other")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Review mail permissions…") }, "permission review offered")
	if !h.hasRow(focusedRow) {
		t.Error("a failed move removed the message from Focused")
	}
}

func TestAnUncertainMoveBlocksFurtherWritesUntilSync(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
		return 0, appmail.ErrMessageUpdateOutcomeUnknown
	}
	h.open(t, focusedRow, "message-f1")
	h.clickButton(t, "Move to Other")
	waitMailUntil(t, h.tt, func() bool { return h.view.folderWriteSyncReq }, "folder write marker")
	for _, label := range []string{"Move to Other", "Always move to Other"} {
		requireCommandDisabled(t, h.tt, label)
	}
	if got := h.provider.Count("SetMessageInferenceClassification"); got != 1 {
		t.Errorf("message writes = %d, want 1 and no retry", got)
	}
}

func TestAlwaysMoveNeedsASenderAddress(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	meta := domainmail.NewMessageMetadata(domainmail.NewMessageOrigin(domainshared.None[domainmail.Mailbox](), domainshared.None[domainmail.Mailbox]()), h.now.Add(-time.Hour), domainmail.ReadStateRead).
		WithSubject(domainshared.Some("Anonymous note")).
		WithInferenceClassification(domainshared.Some(domainmail.InferenceClassificationFocused))
	m := domainmail.NewMessage(h.inboxRef, applicationtest.MessageID("anon"), meta)
	h.cache.SeedMessage(m, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for anon")))
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	if err := tt.Click("Anonymous note"); err != nil {
		t.Fatalf("select the message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for anon") }, "message opened")

	if cmd, ok := viewCommand(h.view, "Move to Other"); !ok || cmd.Disabled {
		t.Errorf("Move to Other = %+v, ok=%v, want enabled without a sender address", cmd, ok)
	}
	requireCommandDisabled(t, tt, "Always move to Other")
}

func TestClassificationCommandsAreAbsentWithoutTheCapability(t *testing.T) {
	h := newClassificationHarness(t, capsWithout(domainaccount.MailActionSetInferenceClassification))
	h.open(t, focusedRow, "message-f1")
	for _, label := range []string{"Move to Other", "Always move to Other", "Move to Focused"} {
		if _, ok := readerButton(h.tt, label); ok {
			t.Errorf("%q is offered without the capability", label)
		}
	}
}

func tabPixels(t *testing.T, h *classificationHarness, name string) *image.RGBA {
	t.Helper()
	info, ok := h.tab(name)
	if !ok {
		t.Fatalf("tab %q not shown", name)
	}
	b := info.Bounds
	rect := image.Rect(int(b.X), int(b.Y), int(b.X+b.W)+1, int(b.Y+b.H)+1)
	src := h.tt.Image()
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		for x := 0; x < rect.Dx(); x++ {
			out.Set(x, y, src.At(rect.Min.X+x, rect.Min.Y+y))
		}
	}
	return out
}

func (h *classificationHarness) setReadState(state domainmail.ReadState) {
	h.view.commit(func() { h.view.patchCachedReadState(applicationtest.MessageID("o1"), state) })
	h.tt.Frame()
}

// The selected tab already shows its mail, so a dot on it would say nothing.
func TestOnlyAnUnselectedOtherTabWithUnreadMailShowsTheUnreadDot(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	withUnread := tabPixels(t, h, "Other")
	h.setReadState(domainmail.ReadStateRead)
	if samePixels(withUnread, tabPixels(t, h, "Other")) {
		t.Error("the unselected Other tab paints the same with and without unread mail, want a dot for unread mail")
	}

	h.clickTab(t, "Other")
	// The underline slides to the tab, so wait for it to rest.
	h.tt.Advance(theme.MotionMove.Duration)
	selectedRead := tabPixels(t, h, "Other")
	h.setReadState(domainmail.ReadStateUnread)
	if !samePixels(selectedRead, tabPixels(t, h, "Other")) {
		t.Error("the selected Other tab paints a dot for unread mail")
	}
}

func TestChoosingATabIsRefusedWhileAWriteIsPending(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.view.commit(func() { h.view.messageUpdateActive = true })
	h.view.commit(func() { h.view.selectInboxTab(inboxTabOther) })
	if h.view.inboxTab != inboxTabFocused {
		t.Error("the tab changed while a message write was in flight")
	}
	h.view.commit(func() { h.view.messageUpdateActive = false })
	h.view.commit(func() { h.view.selectInboxTab(inboxTabOther) })
	if h.view.inboxTab != inboxTabOther {
		t.Error("the tab did not change once the write finished")
	}
}

// The disabled buttons are not the only guard: the handler refuses on its own.
func TestClassificationHandlerRefusesWhatTheButtonsRefuse(t *testing.T) {
	t.Run("folder needs a sync", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		h.open(t, focusedRow, "message-f1")
		h.view.commit(func() { h.view.folderWriteSyncReq = true })
		h.view.commit(func() {
			h.view.updateSelectedInferenceClassification(h.view.mainReader, domainmail.InferenceClassificationOther, false)
		})
		h.view.commit(func() {
			h.view.updateSelectedInferenceClassification(h.view.mainReader, domainmail.InferenceClassificationOther, true)
		})
		if h.view.messageUpdateActive || h.provider.Count("SetMessageInferenceClassification") != 0 {
			t.Error("a write started while the folder needed a sync")
		}
	})
	t.Run("message is not cached", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		h.open(t, focusedRow, "message-f1")
		h.view.commit(func() { h.view.messages = nil })
		h.view.commit(func() {
			h.view.updateSelectedInferenceClassification(h.view.mainReader, domainmail.InferenceClassificationOther, false)
		})
		if h.view.messageUpdateActive || h.provider.Count("SetMessageInferenceClassification") != 0 {
			t.Error("a write started for a message the cache lacks")
		}
	})
	t.Run("no sender address", func(t *testing.T) {
		h := newMailTestHarness(t, fullCaps())
		meta := domainmail.NewMessageMetadata(domainmail.NewMessageOrigin(domainshared.None[domainmail.Mailbox](), domainshared.None[domainmail.Mailbox]()), h.now.Add(-time.Hour), domainmail.ReadStateRead).
			WithSubject(domainshared.Some("Anonymous note")).
			WithInferenceClassification(domainshared.Some(domainmail.InferenceClassificationFocused))
		h.cache.SeedMessage(domainmail.NewMessage(h.inboxRef, applicationtest.MessageID("anon"), meta),
			domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for anon")))
		tt := newTester(t, h.renderShell, 1600, 800)
		defer h.view.Close()
		h.waitSynced(t, tt)
		if err := tt.Click("Anonymous note"); err != nil {
			t.Fatalf("select the message: %v", err)
		}
		waitMailUntil(t, tt, func() bool { return tt.HasText("Body for anon") }, "message opened")
		h.view.commit(func() {
			h.view.updateSelectedInferenceClassification(h.view.mainReader, domainmail.InferenceClassificationOther, true)
		})
		if h.view.messageUpdateActive || h.provider.Count("SetMessageInferenceClassification") != 0 {
			t.Error("a rule write started for a message with no sender address")
		}
	})
}

// In a compact window the reader replaces the list. Showing the tab a message
// moved to must bring the list back, or the user lands on an empty reader.
func TestShowOtherAfterAMoveReturnsToTheListInACompactWindow(t *testing.T) {
	h := newSizedClassificationHarness(t, fullCaps(), 640, 720)
	if err := h.tt.Click(focusedRow); err != nil {
		t.Fatalf("select the message: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Body for message-f1") }, "message opened")
	h.clickButton(t, "Move to Other")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Other.") }, "moved to Other")
	if err := h.tt.Click("Show Other"); err != nil {
		t.Fatalf("click Show Other: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.hasRow(focusedRow) }, "moved message listed under Other")
	if h.tt.HasText("Select a message to read it") {
		t.Error("the compact window stays on the empty reader after Show Other")
	}
	if info, _ := h.tab("Other"); !info.Selected {
		t.Error("Other is not the selected tab")
	}
}

func TestAlwaysMoveReportsTheRuleOutcomeBesideAnUnsavedCache(t *testing.T) {
	const sync = " Sync this folder to update the list."
	cases := map[string]struct {
		ruleErr error
		want    string
		alert   bool
	}{
		"rule saved":       {nil, "Moved to Other. Future messages from this sender go to Other." + sync, false},
		"rule denied":      {appshared.ErrAccessDenied, "Moved to Other, but the rule for future messages was not saved." + sync, true},
		"rule unknown":     {appmail.ErrSenderClassificationOutcomeUnknown, "Moved to Other, but the rule for future messages may not have been saved." + sync, true},
		"rule unreachable": {appshared.ErrServiceUnavailable, "Moved to Other, but the rule for future messages was not saved." + sync, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newClassificationHarness(t, fullCaps())
			h.cache.Fail("SetMessageInferenceClassification", errors.New("cache unavailable"))
			if tc.ruleErr != nil {
				h.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
					return 0, tc.ruleErr
				}
			}
			h.open(t, focusedRow, "message-f1")
			h.clickButton(t, "Always move to Other")
			waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(tc.want) }, tc.want)
			if got := h.view.mainReader.detail.completionAlert; got != tc.alert {
				t.Errorf("completion alert = %v, want %v", got, tc.alert)
			}
		})
	}
}

func TestAnUnclassifiedMessageNeverShowsAFocusedBadge(t *testing.T) {
	t.Run("inbox with no classified message", func(t *testing.T) {
		h := newMailTestHarness(t, fullCaps())
		h.cache.SeedMessage(makeTestMessage(h.inboxRef, "u1", "Bob", "bob@example.test", "Plain note", "p", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()),
			domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for message-u1")))
		tt := newTester(t, h.renderShell, 1600, 800)
		defer h.view.Close()
		h.waitSynced(t, tt)
		if err := tt.Click(unlabeledRow); err != nil {
			t.Fatalf("select the message: %v", err)
		}
		waitMailUntil(t, tt, func() bool { return tt.HasText("Body for message-u1") }, "message opened")
		if tt.HasText("In Focused") || tt.HasText("In Other") {
			t.Errorf("an unclassified message shows a view badge; texts=%q", tt.Texts())
		}
		for _, label := range []string{"Move to Other", "Always move to Other", "Move to Focused"} {
			if _, ok := readerButton(tt, label); ok {
				t.Errorf("%q is offered while the server has classified nothing", label)
			}
		}
	})
	t.Run("inbox with classified mail", func(t *testing.T) {
		h := newClassificationHarness(t, fullCaps())
		h.open(t, unlabeledRow, "message-u1")
		if h.tt.HasText("In Focused") || h.tt.HasText("In Other") {
			t.Errorf("an unclassified message shows a view badge; texts=%q", h.tt.Texts())
		}
	})
}

func TestInboxTabsSitOnAHairlineThatRunsPastThem(t *testing.T) {
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			h := newClassificationHarness(t, fullCaps())
			h.tt.SetDark(dark)
			h.tt.Frame()
			focused, ok := h.tab("Focused")
			if !ok {
				t.Fatal("no Focused tab")
			}
			other, _ := h.tab("Other")
			img := h.tt.Image()
			// A point to the right of the tabs shows only the list and the line.
			x := int(other.Bounds.X+other.Bounds.W) + 40
			bg := img.RGBAAt(x, int(focused.Bounds.Y)-1)
			var lines []int
			for y := int(focused.Bounds.Y); y < int(focused.Bounds.Y+focused.Bounds.H)+4; y++ {
				if img.RGBAAt(x, y) != bg {
					lines = append(lines, y)
				}
			}
			bottom := int(focused.Bounds.Y + focused.Bounds.H)
			if len(lines) != 1 || lines[0] < bottom-2 || lines[0] > bottom {
				t.Errorf("rows drawn right of the tabs = %v, want one hairline at the foot of the tabs (y %d)", lines, bottom)
			}
		})
	}
}
