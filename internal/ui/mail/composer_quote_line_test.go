package mail

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var replyQuoteLineTexts = []string{replyQuoteAddedText, replyQuoteShortenedText, replyQuoteUnreadableLine, replyQuoteUnreadableText}

// timesShown counts the texts on screen that read exactly text.
func timesShown(tt *ui.Tester, text string) int {
	return strings.Count("\x00"+strings.Join(tt.Texts(), "\x00")+"\x00", "\x00"+text+"\x00")
}

// quoteLinesShown is how many of the three lines of the design are on screen.
func quoteLinesShown(tt *ui.Tester) int {
	shown := 0
	for _, text := range replyQuoteLineTexts {
		shown += timesShown(tt, text)
	}
	return shown
}

// longOriginal is plain text over the quote's budget, which a reply cuts.
var longOriginal = strings.Repeat("a line of the original\n", domainmail.MaxReplyQuoteBytes/10)

func newQuoteHarness(t *testing.T, original string) *popoutHarness {
	t.Helper()
	return newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
		return first, domainmail.NewMessageBody(domainmail.BodyTypeText, original)
	})
}

// openQuoted opens the action on the first message and waits for the line.
func openQuoted(t *testing.T, h *popoutHarness, action string, mode composerMode) *composerState {
	t.Helper()
	h.read(t, firstRow, "r1")
	openComposer(t, h.mailTestHarness, h.tt, action, mode)
	cs := h.view.composer
	waitMailUntil(t, h.tt, func() bool { return cs.quoteRead }, "the status of the original")
	h.tt.Frame()
	return cs
}

var quotedActions = []struct {
	action string
	mode   composerMode
}{{"Reply", composerReply}, {"Reply all", composerReplyAll}}

func TestAReplyOrReplyAllSaysWhatIsQuotedOfTheOriginal(t *testing.T) {
	for _, tc := range quotedActions {
		for _, state := range []struct {
			name, original, want string
		}{
			{"added", "Hello first", replyQuoteAddedText},
			{"shortened", longOriginal, replyQuoteShortenedText},
		} {
			t.Run(tc.action+"/"+state.name, func(t *testing.T) {
				h := newQuoteHarness(t, state.original)
				openQuoted(t, h, tc.action, tc.mode)

				if got := timesShown(h.tt, state.want); got != 1 {
					t.Fatalf("%q shown %d times; texts=%q", state.want, got, h.tt.Texts())
				}
				if got := quoteLinesShown(h.tt); got != 1 {
					t.Errorf("%d lines about the original are shown, want 1", got)
				}
			})
		}
	}
}

// An original the cache cannot give shows as a quiet line in the held row. It is
// no notice and no alert, nothing was sent yet, and Send is never blocked by it.
func TestAnOriginalThatCannotBeReadAtOpenShowsAQuietLineAndMovesNothing(t *testing.T) {
	for _, tc := range quotedActions {
		t.Run(tc.action, func(t *testing.T) {
			h := newQuoteHarness(t, "Hello first")
			h.read(t, firstRow, "r1")
			h.tt.UseScreenReader()
			h.cache.Fail("ReadMessage", errors.New("cache unavailable"))
			// Without a workflow nothing answers, so this frame is the state
			// before the answer.
			workflow := h.workflow
			h.view.workflow = nil
			h.view.commit(func() { openQuotedComposer(h.view, tc.mode) })
			h.tt.Frame()
			before := bodyBounds(t, h)

			h.view.workflow = workflow
			h.view.loadReplyQuoteStatus(h.view.composer)
			waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(replyQuoteUnreadableLine) }, "the quiet line")

			if got := quoteLinesShown(h.tt); got != 1 {
				t.Errorf("%d lines about the original are shown, want 1; texts=%q", got, h.tt.Texts())
			}
			if after := bodyBounds(t, h); after != before {
				t.Errorf("the message field moved from %v to %v when the answer came", before, after)
			}
			if alerts := h.tt.Alerts(); len(alerts) != 0 {
				t.Errorf("an unread original raised the alerts %q", alerts)
			}
			if _, notice := h.view.composerStatusNotice(h.view.composer); notice {
				t.Error("an unread original shows a notice before anything was sent")
			}
			for _, text := range h.tt.Texts() {
				if strings.Contains(text, nothingSentSentence) {
					t.Errorf("%q says nothing was sent before a send", text)
				}
			}
		})
	}
}

func TestASendAfterAnUnreadOriginalStillWorksOrSaysItsOwnErrorOnce(t *testing.T) {
	for _, tc := range quotedActions {
		for _, recovered := range []bool{true, false} {
			t.Run(tc.action+"/recovered="+strconv.FormatBool(recovered), func(t *testing.T) {
				h := newQuoteHarness(t, "Hello first")
				h.read(t, firstRow, "r1")
				h.cache.Fail("ReadMessage", errors.New("cache unavailable"))
				openComposer(t, h.mailTestHarness, h.tt, tc.action, tc.mode)
				waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(replyQuoteUnreadableLine) }, "the quiet line")
				if recovered {
					h.cache.Fail("ReadMessage", nil)
				}
				h.view.composer.setBodyText("Body")

				click(t, h.tt, "Send")
				if recovered {
					waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Message sent.") }, "the send")
					if got := quoteLinesShown(h.tt); got != 0 {
						t.Errorf("%d lines about the original after the send; texts=%q", got, h.tt.Texts())
					}
					return
				}
				waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(replyQuoteUnreadableText) }, "the error of the send")
				if got := quoteLinesShown(h.tt); got != 1 || timesShown(h.tt, replyQuoteUnreadableText) != 1 {
					t.Errorf("want the error of the send once and no line; texts=%q", h.tt.Texts())
				}
			})
		}
	}
}

// The line was read when the composer opened. A send that then cannot read the
// original says so once, and the line gives way.
func TestASendThatCannotReadTheOriginalAfterAGoodLineSaysSoOnce(t *testing.T) {
	for _, tc := range quotedActions {
		t.Run(tc.action, func(t *testing.T) {
			h := newQuoteHarness(t, "Hello first")
			openQuoted(t, h, tc.action, tc.mode)
			if timesShown(h.tt, replyQuoteAddedText) != 1 {
				t.Fatalf("no line before the send; texts=%q", h.tt.Texts())
			}
			h.cache.Fail("ReadMessage", errors.New("cache unavailable"))
			h.view.composer.setBodyText("Body")

			click(t, h.tt, "Send")
			waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(replyQuoteUnreadableText) }, "the error of the send")

			if got := timesShown(h.tt, replyQuoteUnreadableText); got != 1 {
				t.Errorf("the error is shown %d times, want once", got)
			}
			if got := quoteLinesShown(h.tt); got != 1 {
				t.Errorf("%d lines about the original are shown, want only the error; texts=%q", got, h.tt.Texts())
			}
			if h.view.composer == nil || h.view.composer.inFlight || h.provider.Count("ReplyToMessage") != 0 {
				t.Error("a send that read nothing left the composer, or sent")
			}
		})
	}
}

func TestOnlyReplyAndReplyAllSayThatTheOriginalIsAdded(t *testing.T) {
	t.Run("new message", func(t *testing.T) {
		h := newQuoteHarness(t, "Hello first")
		openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
		h.tt.Frame()
		if got := quoteLinesShown(h.tt); got != 0 || h.view.composer.quoteRead {
			t.Errorf("a new message shows %d lines or read the original; texts=%q", got, h.tt.Texts())
		}
	})
	t.Run("forward", func(t *testing.T) {
		h := newQuoteHarness(t, "Hello first")
		h.read(t, firstRow, "r1")
		openComposer(t, h.mailTestHarness, h.tt, "Forward", composerForward)
		h.tt.Frame()
		if got := quoteLinesShown(h.tt); got != 0 || h.view.composer.quoteRead {
			t.Errorf("a forward shows %d lines or read the original; texts=%q", got, h.tt.Texts())
		}
		if !h.tt.HasText("Forward the original message.") {
			t.Error("the forward lost its own note")
		}
	})
	t.Run("draft", func(t *testing.T) {
		h := newMailTestHarness(t, draftCapabilities())
		seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
		h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
			content := draftContent(t, []string{"bob@example.test"}, "Plan", "")
			return applicationtest.ServerDraft(h.accountID, id, "v1", content), nil
		}
		tt := startDraftTester(t, h)
		openDraftFromDrafts(t, h, tt, "Plan")
		click(t, tt, "Edit draft")
		waitMailUntil(t, tt, func() bool { return h.view.composer != nil && h.view.composer.bound }, "the draft")
		if got := quoteLinesShown(tt); got != 0 || h.view.composer.quoteRead {
			t.Errorf("a draft shows %d lines or read the original; texts=%q", got, tt.Texts())
		}
	})
}

// The row of the line is there before the answer, so the text above it does not
// move when the answer comes.
func TestTheLineTakesItsPlaceBeforeTheAnswerAndMovesNothing(t *testing.T) {
	for _, tc := range quotedActions {
		t.Run(tc.action, func(t *testing.T) {
			h := newQuoteHarness(t, "Hello first")
			h.read(t, firstRow, "r1")
			// Without a workflow nothing answers, so this frame is the state
			// before the answer.
			workflow := h.workflow
			h.view.workflow = nil
			h.view.commit(func() { openQuotedComposer(h.view, tc.mode) })
			h.tt.Frame()
			before := bodyBounds(t, h)
			if h.view.composer.quoteRead || !h.view.composer.replyQuoteRowShown() {
				t.Fatal("the row of the line is not held before the answer")
			}

			h.view.workflow = workflow
			h.view.loadReplyQuoteStatus(h.view.composer)
			waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(replyQuoteAddedText) }, "the line")

			if after := bodyBounds(t, h); after != before {
				t.Errorf("the message field moved from %v to %v when the line came", before, after)
			}
		})
	}
}

func openQuotedComposer(v *View, mode composerMode) {
	if mode == composerReply {
		v.openReplyComposer(v.mainReader)
		return
	}
	v.openReplyAllComposer(v.mainReader)
}

func bodyBounds(t *testing.T, h *popoutHarness) ui.Rect {
	t.Helper()
	label := plainBodyLabelOf(h.view.composer.mode)
	field, ok := h.tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no field %q", label)
	}
	return field.Bounds
}

// countingCache counts the reads of one message, to see whether a read started.
type countingCache struct {
	*applicationtest.MailCache
	reads atomic.Int32
}

func (c *countingCache) ReadMessage(ctx context.Context, folder domainmail.FolderReference, id domainshared.MessageID) (appmail.CachedMessage, bool, error) {
	c.reads.Add(1)
	return c.MailCache.ReadMessage(ctx, folder, id)
}

// An answer for a composer that closed before it came changes nothing, and a
// composer that is already gone starts no read.
func TestALateAnswerForAClosedComposerIsDroppedAndAGoneComposerReadsNothing(t *testing.T) {
	h := newQuoteHarness(t, longOriginal)
	counting := &countingCache{MailCache: h.cache}
	h.view.workflow = appmail.NewMailWorkflow(h.accountID, h.provider, counting, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	h.read(t, firstRow, "r1")
	openComposer(t, h.mailTestHarness, h.tt, "Reply", composerReply)
	cs := h.view.composer
	waitMailUntil(t, h.tt, func() bool { return cs.quoteRead }, "the answer")
	queued := func() bool { h.view.mu.Lock(); defer h.view.mu.Unlock(); return len(h.view.results) > 0 }

	// The composer closes before its answer comes: the cache says unreadable,
	// and the closed composer keeps what it had.
	h.cache.Fail("ReadMessage", errors.New("cache unavailable"))
	h.view.loadReplyQuoteStatus(cs)
	waitFor(t, queued, "the queued answer")
	h.view.commit(h.view.dropComposer)
	h.tt.Frame()
	if h.view.composer != nil || cs.quote != appmail.ReplyQuoteShortened {
		t.Errorf("an answer reached a composer that was closed: quote=%v", cs.quote)
	}

	// Asking for a composer that is gone starts no read.
	h.cache.Fail("ReadMessage", nil)
	before := counting.reads.Load()
	h.view.loadReplyQuoteStatus(cs)
	h.view.openReplyComposer(h.view.mainReader)
	waitMailUntil(t, h.tt, func() bool { return h.view.composer != nil && h.view.composer.quoteRead }, "the new answer")
	if reads := counting.reads.Load() - before; reads != 1 {
		t.Errorf("%d reads started, want only the one of the open composer", reads)
	}
	if h.view.composer == cs || cs.quote != appmail.ReplyQuoteShortened || timesShown(h.tt, replyQuoteShortenedText) != 1 {
		t.Errorf("the new composer or the old one changed; texts=%q", h.tt.Texts())
	}
}

// The line is part of the message, so a composer that moves between the pane and
// a window keeps it.
func TestTheLineFollowsTheComposerBetweenPaneAndWindow(t *testing.T) {
	h := newQuoteHarness(t, longOriginal)
	cs := openQuoted(t, h, "Reply", composerReply)
	if timesShown(h.tt, replyQuoteShortenedText) != 1 {
		t.Fatalf("no line in the pane; texts=%q", h.tt.Texts())
	}

	h.view.commit(h.view.popOutComposer)
	var compose *fakePopoutWindow
	for _, w := range h.host.open() {
		if w.opts.Title == "Reply" {
			compose = w
		}
	}
	if compose == nil {
		t.Fatalf("no compose window; windows=%d", len(h.host.open()))
	}
	ct := compose.tester()
	ct.Frame()
	if got := timesShown(ct, replyQuoteShortenedText); got != 1 {
		t.Fatalf("the window shows the line %d times; texts=%q", got, ct.Texts())
	}

	h.view.commit(h.view.dockComposer)
	h.tt.Frame()
	if h.view.composer != cs || timesShown(h.tt, replyQuoteShortenedText) != 1 {
		t.Errorf("the line is gone after docking back; texts=%q", h.tt.Texts())
	}
}

// Reply in a window of the reader while Mail is hidden opens the compose window,
// and the answer comes through the window.
func TestAReplyOfAReaderWindowWhileMailIsHiddenSaysWhatIsQuoted(t *testing.T) {
	for _, tc := range quotedActions {
		t.Run(tc.action, func(t *testing.T) {
			h := newHideHarness(t, 0)
			_, wt := h.readerWindow(t)
			h.hide()

			click(t, wt, tc.action)
			waitMailUntil(t, h.tt, func() bool { return h.view.composer != nil && h.view.composerWindow != nil }, "the compose window")
			cs := h.view.composer
			var compose *fakePopoutWindow
			for _, w := range h.host.open() {
				if strings.HasPrefix(w.opts.Title, "Reply") {
					compose = w
				}
			}
			if compose == nil {
				t.Fatal("no compose window")
			}
			ct := compose.tester()
			waitMailUntil(t, h.tt, func() bool { ct.Frame(); return cs.quoteRead }, "the answer")
			ct.Frame()

			if got := timesShown(ct, replyQuoteAddedText); got != 1 {
				t.Errorf("the compose window shows the line %d times; texts=%q", got, ct.Texts())
			}
		})
	}
}

// Reading the status marks and writes nothing: the provider is not asked, no
// content is stored, and no send is staged.
func TestReadingTheStatusAsksNoProviderAndStagesNothing(t *testing.T) {
	h := newQuoteHarness(t, "Hello first")
	before := len(h.provider.Calls())
	openQuoted(t, h, "Reply", composerReply)
	for _, call := range h.provider.Calls()[before:] {
		if strings.HasPrefix(call, "FetchMessageContent") || strings.HasPrefix(call, "Reply") || strings.HasPrefix(call, "Send") {
			t.Errorf("opening the reply called the provider with %s", call)
		}
	}
	if _, staged := h.cache.Pending(); staged || h.cache.WriteMarker(h.inboxRef) {
		t.Error("opening the reply staged a marker")
	}
}

// waitFor polls a condition that no frame is needed for.
func waitFor(t *testing.T, cond func() bool, desc string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", desc)
}

// In the compact pane the line still fits the composer on one line.
func TestTheLineFitsTheCompactComposerOnOneLine(t *testing.T) {
	for _, tc := range quotedActions {
		for _, text := range []struct{ original, line string }{
			{"Hello first", replyQuoteAddedText},
			{longOriginal, replyQuoteShortenedText},
		} {
			t.Run(tc.action+"/"+text.line, func(t *testing.T) {
				h := newQuoteHarness(t, text.original)
				h.tt.Resize(480, 720)
				h.tt.Frame()
				openQuoted(t, h, tc.action, tc.mode)

				composer, ok := h.tt.AccessByRole(ui.RoleGroup, "Composer")
				if !ok {
					t.Fatal("no composer")
				}
				line, found := h.tt.Find(text.line)
				if !found {
					t.Fatalf("the line is not on screen; texts=%q", h.tt.Texts())
				}
				if line.X < composer.Bounds.X || line.X+line.W > composer.Bounds.X+composer.Bounds.W {
					t.Errorf("the line %v runs out of the composer %v", line, composer.Bounds)
				}
				if line.H > 20 {
					t.Errorf("the line wraps: height %v", line.H)
				}
			})
		}
	}
}
