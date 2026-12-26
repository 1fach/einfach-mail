package mail

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
)

// replyAttachmentCaps is every mail action, as allMailCapabilities has, plus
// the right to attach files.
func replyAttachmentCaps(excluded ...domainaccount.MailAction) domainaccount.Capabilities {
	var actions []domainaccount.MailAction
next:
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		for _, e := range excluded {
			if a == e {
				continue next
			}
		}
		actions = append(actions, a)
	}
	actions = append(actions, domainaccount.MailActionSendAttachments)
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

type replyKindCase struct {
	name      string
	mode      composerMode
	open      string
	send      string
	draftKind bool
}

var replyKindCases = []replyKindCase{
	{name: "reply", mode: composerReply, open: "Reply", send: "Send"},
	{name: "reply all", mode: composerReplyAll, open: "Reply all", send: "Send", draftKind: true},
	{name: "forward", mode: composerForward, open: "Forward", send: "Send forward", draftKind: true},
}

// openReplyKindComposer opens the composer of one reply kind over a seeded message
// with a fake file picker that offers one local file.
func openReplyKindComposer(t *testing.T, kind replyKindCase, caps domainaccount.Capabilities) (*mailTestHarness, *ui.Tester, *fakeUIAttachmentFiles) {
	t.Helper()
	h, tt := openSeededMessage(t, caps)
	files := newFakeUIAttachmentFiles()
	files.picked = []SelectedLocalFile{{Path: "/tmp/notes.txt", Name: "notes.txt", ContentType: "text/plain", Size: 5}}
	files.readFiles["/tmp/notes.txt"] = applicationtest.Must(domainmail.NewOutgoingAttachment("notes.txt", "text/plain", []byte("hello")))
	h.view.commit(func() { h.view.opts.AttachmentFiles = files })
	if err := tt.Click(kind.open); err != nil {
		t.Fatalf("open %s composer: %v", kind.name, err)
	}
	waitMailUntil(t, tt, func() bool {
		cs := h.view.composer
		return cs != nil && cs.mode == kind.mode && (kind.mode != composerReplyAll || cs.recipients == recipientsReady)
	}, kind.name+" composer ready")
	if kind.mode == composerForward {
		h.view.composer.to.Set("carol@example.test")
	}
	tt.Frame()
	return h, tt, files
}

func attachPickedFile(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	h.view.commit(h.view.pickComposerAttachments)
	waitMailUntil(t, tt, func() bool {
		return h.view.composer != nil && len(h.view.composer.attachments) == 1 && !h.view.composer.attachPicking
	}, "file attached")
	tt.Frame()
}

func TestReplyKindsOfferAttachingWhereTheAccountAllowsIt(t *testing.T) {
	for _, kind := range replyKindCases {
		t.Run(kind.name, func(t *testing.T) {
			h, tt, _ := openReplyKindComposer(t, kind, replyAttachmentCaps())
			if !h.view.canAttachFiles(h.view.composer) {
				t.Fatal("the composer must offer attaching files")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Attach file…"); !ok {
				t.Fatal("the paperclip is missing")
			}
		})
		t.Run(kind.name+" without SendAttachments", func(t *testing.T) {
			h, tt, _ := openReplyKindComposer(t, kind, mailCapabilitiesWithout(domainaccount.MailActionSendAttachments))
			if h.view.canAttachFiles(h.view.composer) {
				t.Fatal("an account without SendAttachments must not offer attaching files")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Attach file…"); ok {
				t.Fatal("the paperclip is shown")
			}
		})
	}
}

func TestReplyKindsSendTheAttachedFile(t *testing.T) {
	for _, kind := range replyKindCases {
		t.Run(kind.name, func(t *testing.T) {
			h, tt, _ := openReplyKindComposer(t, kind, replyAttachmentCaps())
			attachPickedFile(t, h, tt)
			if !tt.HasText("notes.txt") {
				t.Fatal("the chip of the attached file is missing")
			}
			if !h.view.HasUnsavedComposer() {
				t.Fatal("a picked file is unsaved input")
			}

			h.view.commit(h.view.submitComposer)
			waitMailUntil(t, tt, func() bool {
				return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerAccepted
			}, "send accepted")

			sent := h.provider.SentAttachments()
			if len(sent) != 1 || len(sent[0]) != 1 || sent[0][0].Name() != "notes.txt" {
				t.Fatalf("sent files = %+v, want the one attached file", sent)
			}
			wantUploads := 0
			if kind.draftKind {
				wantUploads = 1
			}
			if got := countCalls(h, "AttachFilesToDraft"); got != wantUploads {
				t.Fatalf("AttachFilesToDraft calls = %d, want %d", got, wantUploads)
			}
		})
	}
}

func TestReplyKindsRemovingTheFileSendsWithoutFiles(t *testing.T) {
	for _, kind := range replyKindCases {
		t.Run(kind.name, func(t *testing.T) {
			h, tt, _ := openReplyKindComposer(t, kind, replyAttachmentCaps())
			attachPickedFile(t, h, tt)
			h.view.commit(func() { h.view.composer.removeAttachment("/tmp/notes.txt") })
			tt.Frame()
			if tt.HasText("notes.txt") {
				t.Fatal("the chip stayed after Remove")
			}
			h.view.commit(h.view.submitComposer)
			waitMailUntil(t, tt, func() bool {
				return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerAccepted
			}, "send accepted")
			if sent := h.provider.SentAttachments(); len(sent) != 1 || len(sent[0]) != 0 {
				t.Fatalf("sent files = %+v, want none", sent)
			}
			if got := countCalls(h, "AttachFilesToDraft"); got != 0 {
				t.Fatalf("AttachFilesToDraft calls = %d, want 0", got)
			}
		})
	}
}

func TestReplyKindsReadFailureWritesNothing(t *testing.T) {
	for _, kind := range replyKindCases {
		t.Run(kind.name, func(t *testing.T) {
			h, tt, files := openReplyKindComposer(t, kind, replyAttachmentCaps())
			attachPickedFile(t, h, tt)
			files.mu.Lock()
			files.readErr = errors.New("permission denied")
			files.mu.Unlock()

			h.view.commit(h.view.submitComposer)
			waitMailUntil(t, tt, func() bool {
				return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerInvalidDraft
			}, "read failure settled")
			if got := h.view.composer.validationErr; got != "An attached file could not be read. Nothing was sent. Remove or re-attach the file and try again." {
				t.Fatalf("validationErr = %q", got)
			}
			for _, call := range []string{"ReplyToMessage", "CreateReplyAllDraft", "CreateForwardDraft", "AttachFilesToDraft", "SendDraft"} {
				if n := countCalls(h, call); n != 0 {
					t.Fatalf("%s called %d times after a local read failure", call, n)
				}
			}
			if _, found := h.cache.Pending(); found {
				t.Fatal("a marker was staged although no file could be read")
			}
		})
	}
}

func TestReplyKindsShareTheAttachmentLimits(t *testing.T) {
	const mib = int64(1024 * 1024)
	for _, kind := range replyKindCases {
		t.Run(kind.name, func(t *testing.T) {
			h, tt, files := openReplyKindComposer(t, kind, replyAttachmentCaps())
			pick := func(list ...SelectedLocalFile) {
				files.mu.Lock()
				files.picked = list
				files.mu.Unlock()
				h.view.commit(h.view.pickComposerAttachments)
				waitMailUntil(t, tt, func() bool { return !h.view.composer.attachPicking }, "picker settled")
				tt.Frame()
			}
			big := func(name string, size int64) SelectedLocalFile {
				return SelectedLocalFile{Path: "/tmp/" + name, Name: name, ContentType: "text/plain", Size: size}
			}
			pick(big("a.txt", 13*mib))
			pick(big("b.txt", 13*mib))
			if len(h.view.composer.attachments) != 1 {
				t.Fatalf("attached = %d, want the second 13 MiB file refused", len(h.view.composer.attachments))
			}
			if !tt.HasText("Total attachment size cannot exceed 25 MiB.") {
				t.Fatal("the limit notice of the new message composer is missing")
			}
			pick(big("empty.txt", 0))
			if !tt.HasText("Empty files cannot be attached.") {
				t.Fatal("the empty file notice is missing")
			}
		})
	}
}

func TestForwardNoticeSaysOnlyTheOriginalsAreLeftOut(t *testing.T) {
	h, tt, _ := openReplyKindComposer(t, replyKindCases[2], replyAttachmentCaps())
	h.view.commit(func() { h.view.composer.forwardOmitsAttachments = true })
	tt.Frame()
	if !tt.HasText("Attachments of the original are not included when forwarding from this account") {
		t.Fatalf("notice missing; texts=%q", tt.Texts())
	}
	attachPickedFile(t, h, tt)
	if !tt.HasText("notes.txt") {
		t.Fatal("the user's own file must still be attachable beside the notice")
	}
}

func TestDraftKindsSayWhenTheFilesDidNotUpload(t *testing.T) {
	for _, kind := range replyKindCases {
		if !kind.draftKind {
			continue
		}
		t.Run(kind.name, func(t *testing.T) {
			h, tt, _ := openReplyKindComposer(t, kind, replyAttachmentCaps())
			h.provider.AttachFilesFn = func([]domainmail.OutgoingAttachment) error { return appmail.ErrAttachmentUploadFailed }
			attachPickedFile(t, h, tt)

			h.view.commit(h.view.submitComposer)
			waitMailUntil(t, tt, func() bool {
				return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerDraftNotSent
			}, "draft left unsent")
			tt.Frame()

			if !tt.HasText("The message was not sent, because its files could not be attached. It was saved as a draft that may miss some of them. Check it before sending it.") {
				t.Fatalf("the unsent draft notice is missing; texts=%q", tt.Texts())
			}
			if n := countCalls(h, "SendDraft"); n != 0 {
				t.Fatalf("SendDraft called %d times with files missing", n)
			}
			if _, found := h.cache.Pending(); !found {
				t.Fatal("the marker must stay so the saved draft is not forgotten")
			}
		})
	}
}
