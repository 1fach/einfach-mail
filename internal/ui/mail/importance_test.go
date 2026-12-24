package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

func importanceOf(level domainmail.Importance) domainshared.Option[domainmail.Importance] {
	return domainshared.Some(level)
}

func TestMessageRowDescribesHighImportanceAndDrawsNoMarkForIt(t *testing.T) {
	shaped := func(level domainshared.Option[domainmail.Importance]) func(domainmail.MessageMetadata) domainmail.MessageMetadata {
		return func(m domainmail.MessageMetadata) domainmail.MessageMetadata { return m.WithImportance(level) }
	}
	highDesc, highPixels := renderMessageRow(t, shaped(importanceOf(domainmail.ImportanceHigh)))
	normalDesc, normalPixels := renderMessageRow(t, shaped(importanceOf(domainmail.ImportanceNormal)))
	lowDesc, lowPixels := renderMessageRow(t, shaped(importanceOf(domainmail.ImportanceLow)))
	unknownDesc, unknownPixels := renderMessageRow(t, shaped(domainshared.None[domainmail.Importance]()))

	if !strings.Contains(highDesc, "High importance") {
		t.Errorf("high importance row describes itself as %q, want it to include %q", highDesc, "High importance")
	}
	for name, desc := range map[string]string{"normal": normalDesc, "low": lowDesc, "unknown": unknownDesc} {
		if strings.Contains(strings.ToLower(desc), "importance") {
			t.Errorf("%s: row describes itself as %q, want no importance text", name, desc)
		}
	}
	// The design has no mark for high importance, so only the description says it.
	if !samePixels(highPixels, normalPixels) || !samePixels(normalPixels, lowPixels) || !samePixels(normalPixels, unknownPixels) {
		t.Error("rows of different importance paint differently, want none of them to draw a mark")
	}
}

func TestMessageRowSummaryPlacesImportanceBeforeFlagAndAttachments(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "report", "Alice", "alice@example.test", "Quarterly report", "Numbers inside",
		h.now.Add(-time.Hour), domainmail.ReadStateUnread, domainshared.Some(domainmail.FollowUpFlagged))
	msg = domainmail.NewMessage(msg.Folder(), msg.ID(),
		msg.Metadata().WithHasAttachments(domainshared.Some(true)).WithImportance(importanceOf(domainmail.ImportanceHigh)))
	summary := summarizeMessageRow(msg, components.ClockAt(time.UTC, h.now))

	if !summary.highImportance {
		t.Fatal("summary.highImportance = false, want true")
	}
	details := summary.accessibleDetails
	important, flagged, attached, preview := strings.Index(details, "High importance"),
		strings.Index(details, "Flagged"), strings.Index(details, "Has attachments"), strings.Index(details, "Numbers inside")
	if important < 0 || flagged < important || attached < flagged || preview < attached {
		t.Fatalf("details = %q, want High importance, then Flagged, then Has attachments, then the preview", details)
	}

	for _, level := range []domainshared.Option[domainmail.Importance]{
		importanceOf(domainmail.ImportanceNormal), importanceOf(domainmail.ImportanceLow), domainshared.None[domainmail.Importance](),
	} {
		other := domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithImportance(level))
		got := summarizeMessageRow(other, components.ClockAt(time.UTC, h.now))
		if got.highImportance || strings.Contains(got.accessibleDetails, "importance") {
			t.Errorf("importance %v: summary = %+v, want no high importance", level, got)
		}
	}
}

func TestReaderHeaderStatesHighImportanceOnlyForHighMessages(t *testing.T) {
	cases := []struct {
		name  string
		level domainshared.Option[domainmail.Importance]
		want  bool
	}{
		{"high", importanceOf(domainmail.ImportanceHigh), true},
		{"normal", importanceOf(domainmail.ImportanceNormal), false},
		{"low", importanceOf(domainmail.ImportanceLow), false},
		{"unknown", domainshared.None[domainmail.Importance](), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			msg := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "Budget", "Preview",
				h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
			msg = domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithImportance(tc.level))
			h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body of the budget mail")))

			tt := newTester(t, h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)
			if err := tt.Click("Alice <alice@example.test>. Budget"); err != nil {
				t.Fatalf("select message: %v", err)
			}
			waitMailUntil(t, tt, func() bool { return tt.HasText("Body of the budget mail") }, "message opened")

			if got := tt.HasText("High importance"); got != tc.want {
				t.Fatalf("reader states High importance = %v, want %v; texts=%q", got, tc.want, tt.Texts())
			}
		})
	}
}
