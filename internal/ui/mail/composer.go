package mail

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type composerMode int

const (
	composerNewMessage composerMode = iota
	composerReply
	composerReplyAll
	composerForward
)

type pendingCertainty int

const (
	certaintyUnknown pendingCertainty = iota
	certaintyAccepted
	certaintyRejected
)

type composerStatus int

const (
	composerEditing composerStatus = iota
	composerInvalidDraft
	composerSending
	composerAccepted
	composerAcceptedNeedsResolution
	composerRejectedNeedsResolution
	composerOutcomeUnknown
	composerPermissionRequired
	composerProviderFailed
	composerReplySourceUnavailable
	composerResolvedUnknown
	composerCacheFailed
	composerCacheUnavailable
	composerDuplicateConfirmation
	composerDraftNotSent
	composerDraftSaving
	composerDraftSaved
	composerDraftUnchanged
	composerDraftNotCreated
	composerDraftReloaded
	composerDraftFailed
	composerDraftConflict
	composerDraftOutcomeUnknown
	composerDraftIncomplete
	composerDraftDiscarding
	composerDraftDiscarded
)

type recipientsPhase int

const (
	recipientsLoading recipientsPhase = iota
	recipientsReady
	recipientsEmpty
	recipientsFailed
)

// composerState is one message being written. Its signals are the only copy of
// what the fields edit, so typed text is safe from background results and from
// the pane moving to another window or size.
type composerState struct {
	to, cc, bcc, subject *ui.Signal[string]

	open           bool
	mode           composerMode
	source         domainmail.ReplySource
	sourceSubject  string
	hasSourceSubj  bool
	validationErr  string
	status         composerStatus
	statusErr      error
	statusCacheErr error
	certainty      pendingCertainty
	rejectedErr    error
	inFlight       bool
	session        uint64

	// quote is what a reply says of its original, read once when the composer
	// opened. quoteRead is false until the answer is in. The send decides what
	// is quoted, so this only describes it.
	quote     appmail.ReplyQuoteStatus
	quoteRead bool

	// verifiedSenders is the mailbox address followed by its aliases, set only
	// when the provider can send from an alias. fromChoice is the From picker's
	// address. The first entry is the default and sends with no chosen sender.
	verifiedSenders []domainmail.Recipient
	fromChoice      *ui.Signal[string]

	// recipients is the reply-all load state. replyAllRecipients is what the
	// user is shown and what is sent, valid only when recipients is ready.
	recipients         recipientsPhase
	replyAllRecipients domainmail.ReplyAllRecipients
	// forwardOmitsAttachments is set when the provider's forward drops the
	// source's attachments, and forwardCheckFailed when that could not be read.
	forwardOmitsAttachments bool
	forwardCheckFailed      bool
	// notSentStep is the step that stopped a draft from being sent, for the
	// composerDraftNotSent text.
	notSentStep appmail.DraftStep

	// draft is the server draft the composer is bound to once bound. It holds
	// the server's content, so an edit is saved only when it differs.
	// serverDirty means the composer changed the server's drafts, so closing it
	// syncs the lists.
	draft          domainmail.VersionedServerDraft
	bound          bool
	serverDirty    bool
	confirmDiscard bool
	// createAttempt is the operation of this message's create whose outcome is
	// unknown. Check Drafts binds the draft it finds only to this message.
	createAttempt domainshared.Option[domainmail.DraftOperationID]

	// attachments are the files picked from the disk, read when the message is
	// sent or saved. removed are the files of the bound draft the user took off,
	// and fileAttempt is what a save that stopped early had in flight.
	attachments   []SelectedLocalFile
	removed       []domainmail.AttachmentID
	fileAttempt   *draftFileAttempt
	attachPicking bool
	attachErr     string

	// bccShown is set once the user asks for the Bcc row. A Bcc with text shows
	// its row whether or not it is set.
	bccShown bool
	// bccFocus asks the Bcc row to take the focus when it is built: the Bcc
	// button was pressed, and it is gone with its row open.
	bccFocus bool
	// lastFocus is the field that holds the keyboard, none when it is elsewhere.
	// hiddenFocus is lastFocus as Mail was left, before the unmount took the
	// keyboard away. refocus asks that field to take it back when the form is
	// built next: Mail was out of sight.
	lastFocus, hiddenFocus, refocus composerField

	// doc is the message, the only copy of its text. A message with no
	// formatting goes out as plain text, one with formatting as HTML.
	// loaded is the text a draft filled the document with, so a draft whose
	// text is still that is left as the server has it.
	doc    *richtext.Document
	scroll *ui.ScrollState
	loaded richtext.Text
	// signed is the text as the signature was inserted, so a body that is
	// still only that holds nothing the person wrote.
	signed richtext.Text
	gate   *selectionGate
	marks  markState
	// space is the room the editor leaves around lists and quotes.
	space *blockSpace
	// toolbarOpen is the floating toolbar behind Aa. It starts closed in every
	// message.
	toolbarOpen bool
	linkOpen    bool
	linkURL     *ui.Signal[string]
	linkErr     string
	// plainOnly is "Send as plain text" for this message: no formatting is
	// offered or sent. confirmPlain asks before it removes formatting.
	plainOnly    bool
	confirmPlain bool
}

func newComposerState(mode composerMode, session uint64) *composerState {
	return &composerState{
		open:       true,
		mode:       mode,
		session:    session,
		to:         ui.NewSignal(""),
		cc:         ui.NewSignal(""),
		bcc:        ui.NewSignal(""),
		subject:    ui.NewSignal(""),
		fromChoice: ui.NewSignal(""),
		doc:        richtext.NewDocument(richtext.NewText("")),
		scroll:     ui.NewScrollState(),
		gate:       newSelectionGate(),
		linkURL:    ui.NewSignal(""),
	}
}

// composeToBusyToast says why New mail from the Address Book opened no message.
const composeToBusyToast = "Finish or discard the open message first."

func (v *View) openNewComposer() { v.openNewComposerTo("") }

// openNewComposerTo opens a new message addressed to address, or a blank one.
func (v *View) openNewComposerTo(address string) {
	v.openNewComposerFrom(v.mainReader, address)
}

func (v *View) openNewComposerFrom(from *readerPane, address string) {
	if v.focusOpenComposer(from) {
		return
	}
	if !v.mailCaps().Supports(domainaccount.MailActionSend) || v.syncStatus.isActive() {
		return
	}
	cs := newComposerState(composerNewMessage, v.nextComposerSession())
	cs.to.Set(address)
	v.openComposerState(cs)
	v.showComposerWhereSeen(from)
}

// openPendingComposeTo opens the message InitialComposeTo asked for once the
// load and sync have settled, and drops the request whether or not it opens, so
// a later settle never opens it again.
func (v *View) openPendingComposeTo() {
	if v.pendingComposeTo == "" || v.syncStatus.isActive() {
		return
	}
	address := v.pendingComposeTo
	v.pendingComposeTo = ""
	if v.composer != nil {
		v.focusOpenComposer(v.mainReader)
		v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: composeToBusyToast})
		return
	}
	v.openNewComposerTo(address)
}

func (v *View) openReplyComposer(pane *readerPane) {
	if v.focusOpenComposer(pane) {
		return
	}
	if !v.mailCaps().Supports(domainaccount.MailActionReply) || v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return
	}
	if pane.detail.kind != detailOpened || v.selectedFolder == nil {
		return
	}
	msg := pane.detail.opened.Message()
	if msg.Folder() != *v.selectedFolder || !v.selectedMessageIsCached(msg.ID()) {
		return
	}
	subj, hasSubj := msg.Metadata().Subject().Get()
	cs := newComposerState(composerReply, v.nextComposerSession())
	cs.source = domainmail.NewReplySource(msg.Folder(), msg.ID())
	cs.sourceSubject, cs.hasSourceSubj = subj, hasSubj
	v.openComposerState(cs)
	v.showComposerWhereSeen(pane)
	if v.composer == cs {
		v.loadReplyQuoteStatus(cs)
	}
}

func (v *View) openReplyAllComposer(pane *readerPane) {
	v.openDraftReplyOrForward(pane, composerReplyAll, domainaccount.MailActionReplyAll)
}

func (v *View) openForwardComposer(pane *readerPane) {
	v.openDraftReplyOrForward(pane, composerForward, domainaccount.MailActionForward)
}

func (v *View) openDraftReplyOrForward(pane *readerPane, mode composerMode, action domainaccount.MailAction) {
	if v.focusOpenComposer(pane) {
		return
	}
	if !v.mailCaps().Supports(action) || v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return
	}
	if pane.detail.kind != detailOpened || v.selectedFolder == nil {
		return
	}
	msg := pane.detail.opened.Message()
	if msg.Folder() != *v.selectedFolder || !v.selectedMessageIsCached(msg.ID()) {
		return
	}
	subj, hasSubj := msg.Metadata().Subject().Get()
	cs := newComposerState(mode, v.nextComposerSession())
	cs.source = domainmail.NewReplySource(msg.Folder(), msg.ID())
	cs.sourceSubject, cs.hasSourceSubj = subj, hasSubj
	v.openComposerState(cs)
	v.showComposerWhereSeen(pane)
	if v.composer == cs {
		v.loadReplyContext(cs)
		if cs.quotesOriginal() {
			v.loadReplyQuoteStatus(cs)
		}
	}
}

func (v *View) loadReplyContext(cs *composerState) {
	if v.workflow == nil {
		cs.recipients = recipientsFailed
		cs.forwardCheckFailed = true
		return
	}
	self := domainshared.None[domainmail.Recipient]()
	if mailbox, ok := v.account.Profile.Mailbox().Get(); ok {
		if parsed, err := domainmail.ParseRecipient(mailbox.Address()); err == nil {
			self = domainshared.Some(parsed)
		}
	}
	aliases := v.account.Profile.SenderAliases()
	workflow, ctx, source := v.workflow, v.rootCtx, cs.source
	go func() {
		replyContext, err := workflow.LoadReplyContext(ctx, source)
		v.postUI(func() {
			if v.composer != cs {
				return
			}
			cs.applyReplyContext(replyContext, err, self, aliases)
		})
	}()
}

// applyReplyContext fails closed without a known own address, because the
// account could not be excluded from a reply all. Aliases are excluded too.
func (cs *composerState) applyReplyContext(
	replyContext domainmail.ReplyContext,
	loadErr error,
	self domainshared.Option[domainmail.Recipient],
	aliases []domainmail.Recipient,
) {
	switch cs.mode {
	case composerForward:
		cs.forwardCheckFailed = loadErr != nil
		cs.forwardOmitsAttachments = loadErr == nil && replyContext.ForwardOmitsAttachments()
	case composerReplyAll:
		own, known := self.Get()
		if loadErr != nil || !known {
			cs.recipients = recipientsFailed
			return
		}
		recipients, err := replyContext.Addressing().ReplyAll(own, aliases...)
		switch {
		case errors.Is(err, domainmail.ErrNoReplyAllRecipients):
			cs.recipients = recipientsEmpty
		case err != nil:
			cs.recipients = recipientsFailed
		default:
			cs.replyAllRecipients = recipients
			cs.recipients = recipientsReady
		}
	}
}

func (v *View) nextComposerSession() uint64 {
	if v.composer == nil {
		return 1
	}
	return v.composer.session + 1
}

func (v *View) openComposerState(cs *composerState) {
	cs.status = composerEditing
	if !v.pendingSendLoaded || v.pendingSendErr != nil {
		cs.status = composerCacheUnavailable
	}
	if v.pendingSend != nil {
		cs.certainty = certaintyUnknown
	}
	if v.mailCaps().Supports(domainaccount.MailActionSendFromAlias) {
		cs.verifiedSenders = v.account.Profile.VerifiedSenders()
	}
	if len(cs.verifiedSenders) > 0 {
		cs.fromChoice.Set(cs.verifiedSenders[0].Value())
	}
	v.composer = cs
	v.settleSignature(cs)
}

func (c *composerState) title(hasPending bool) string {
	if c.mode == composerNewMessage && hasPending {
		return "Resolve pending send"
	}
	if c.bound {
		return "Edit draft"
	}
	switch c.mode {
	case composerReply:
		return "Reply"
	case composerReplyAll:
		return "Reply all"
	case composerForward:
		return "Forward message"
	default:
		return "New message"
	}
}

func (c *composerState) sendButtonLabel() string {
	if c.status == composerSending {
		return "Sending…"
	}
	switch c.mode {
	case composerReply, composerReplyAll:
		return "Send"
	case composerForward:
		return "Send forward"
	default:
		return "Send"
	}
}

func (v *View) canComposerSend() bool {
	if v.composer == nil || v.composer.inFlight || v.composer.attachPicking {
		return false
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return false
	}
	if v.composer.mode == composerReplyAll && v.composer.recipients != recipientsReady {
		return false
	}
	switch v.composer.status {
	case composerSending, composerAccepted, composerDuplicateConfirmation, composerResolvedUnknown, composerDraftNotSent,
		composerDraftSaving, composerDraftDiscarding, composerDraftDiscarded, composerDraftConflict, composerDraftOutcomeUnknown:
		return false
	default:
		return true
	}
}

func (v *View) composerFieldsDisabled() bool {
	if v.composer == nil || v.composer.inFlight || v.composer.attachPicking {
		return true
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return true
	}
	switch v.composer.status {
	case composerAccepted, composerDuplicateConfirmation, composerResolvedUnknown,
		composerDraftSaving, composerDraftDiscarding, composerDraftDiscarded, composerDraftOutcomeUnknown:
		return true
	default:
		return false
	}
}

func (v *View) inlineComposerOpen() bool {
	return v.composer != nil && v.composer.open && v.composerWindow == nil
}

func (v *View) buildComposerPane(compact bool) {
	opened := func() *composerState {
		if v.composer == nil || !v.composer.open {
			return nil
		}
		return v.composer
	}
	switchOn(v, opened, func(cs *composerState) {
		if cs == nil {
			return
		}
		v.watchComposerInput(cs)
		ui.Column().Key("mail-composer").
			Role(ui.RoleGroup).
			Label("Composer").
			Style(paneStyle, s.Background(theme.Of().Card)).
			Children(func() {
				v.buildComposerHeader(cs, compact)
				// The column is as tall as the pane at least, so the message
				// takes the height the rows leave, and a short window scrolls.
				ui.ScrollView().Key("mail-composer-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
					ui.Column().Style(s.MinHeight(s.Percent(100))).Children(func() {
						v.show(func() bool { return v.pendingSend != nil || v.pendingDraft != nil }, func() {
							ui.Column().Key("mail-composer-banners").Style(s.Gap(theme.SpaceS), s.Padding(theme.SpaceM, theme.SpaceXL)).Children(func() {
								v.buildPendingSendRecoveryBanner(cs)
								v.buildPendingDraftBanner("mail-composer-pending-draft")
							})
						})
						v.buildComposerFormFields(cs)
						v.buildReplyQuoteLine(cs)
						v.buildForwardNote(cs)
					})
				})
				status := func() (components.InfoBarSpec, bool) { return v.composerStatusNotice(cs) }
				v.show(func() bool { _, visible := status(); return visible }, func() {
					ui.Column().Key("mail-composer-notice").Style(s.NoShrink(true), s.Padding(theme.SpaceS, theme.SpaceXL, 0)).Children(func() {
						v.notice(status)
					})
				})
				v.buildComposerAttachments(cs)
				v.buildComposerActions(cs)
			})
	})
}

func (v *View) buildComposerHeader(cs *composerState, compact bool) {
	ui.Row().Key("mail-composer-header").
		Style(s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceS), s.Padding(0, theme.SpaceL, 0, theme.SpaceXL), s.BorderColor(theme.Of().Divider), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if compact && v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			ui.Text(live(v, func() string { return cs.title(v.pendingSend != nil) })).
				Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(theme.Subhead), s.FontWeight(s.Semibold)).
				Role(ui.RoleHeading).
				Level(2)
			popOut, dockBack := v.act(v.popOutComposer), v.act(v.dockComposer)
			components.GlassPillGroup("composer-window", "Window actions", live(v, func() []components.GlassPillAction {
				switch {
				case v.composerWindow != nil:
					action := components.GlassPillAction{ID: "composer-dock-back", Label: dockBackLabel, Icon: icons.DockIn, OnClick: dockBack}
					if v.hidden {
						action.Disabled, action.Tooltip = true, dockHiddenReason
					}
					return []components.GlassPillAction{action}
				case v.opts.PopoutHost != nil:
					return []components.GlassPillAction{{ID: "composer-pop-out", Label: popOutLabel, Icon: icons.PopOut, OnClick: popOut}}
				default:
					return nil
				}
			}))
		})
}

// buildComposerDialogs builds into whichever window hosts the composer.
func (v *View) buildComposerDialogs() {
	v.buildDiscardDraftDialog()
	v.buildPlainTextSwitchDialog()
}

// buildPendingSendRecoveryBanner's step to clear an unresolved send sends
// nothing.
func (v *View) buildPendingSendRecoveryBanner(cs *composerState) {
	p := theme.Of()
	// pending outlasts v.pendingSend for the bindings of a banner that is going.
	var pending domainmail.PendingSend
	current := func() domainmail.PendingSend {
		if v.pendingSend != nil {
			pending = *v.pendingSend
		}
		return pending
	}
	copyText := func() (msg, button string) {
		return pendingSendCopy(v.account.ProviderKind, current(), cs.certainty, cs.rejectedErr)
	}
	v.show(func() bool { return v.pendingSend != nil }, func() {
		ui.Column().Key("mail-pending-send").
			Role(ui.RoleAlert).
			Label(live(v, func() string {
				msg, _ := copyText()
				return pendingOperationLabel(current().Target()) + ". " + msg
			})).
			Style(s.Padding(theme.SpaceM), s.Gap(theme.SpaceS), s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Warning.Base), s.Radius(theme.RadiusCard)).
			Children(func() {
				ui.Text(live(v, func() string { msg, _ := copyText(); return msg }))
				lines := ui.NewMemoFunc(live(v, func() []pendingSendLine { return pendingSendLines(current()) }), slices.Equal[[]pendingSendLine])
				ui.For(lines, func(line pendingSendLine) string { return line.text }, func(line pendingSendLine) {
					ui.Text(line.text).Style(s.FontSize(theme.Caption), s.When(line.muted, mutedText))
				})
				ui.Row().Children(func() {
					ui.Button(live(v, func() string { _, label := copyText(); return label })).Key("resolve-pending-mail-send").
						Disabled(live(v, func() bool { return cs.inFlight })).
						OnClick(v.act(v.resolvePendingSend))
				})
			})
	})
}

type pendingSendLine struct {
	text  string
	muted bool
}

func pendingSendLines(pending domainmail.PendingSend) []pendingSendLine {
	target := pending.Target()
	var lines []pendingSendLine
	note := func(text string) { lines = append(lines, pendingSendLine{text: text}) }
	detail := func(text string) { lines = append(lines, pendingSendLine{text: text, muted: true}) }
	subject, hasSubject := target.Subject().Get()
	switch target.Kind() {
	case domainmail.SendTargetNewMessage:
		if r, ok := target.Recipient().Get(); ok {
			detail("To: " + r.Value())
		}
		if hasSubject {
			detail("Subject: " + subject)
		}
	case domainmail.SendTargetReply:
		note("Reply to the source message")
		if hasSubject {
			detail("Original subject: " + subject)
		} else {
			detail("Original message has no subject")
		}
	case domainmail.SendTargetReplyAll:
		note("Reply all to the source message")
		if hasSubject {
			detail("Original subject: " + subject)
		}
	case domainmail.SendTargetForward:
		note("Forward the source message")
		if hasSubject {
			detail("Original subject: " + subject)
		}
	case domainmail.SendTargetSavedDraft:
		note("Send the saved draft")
		if hasSubject {
			detail("Subject: " + subject)
		}
	}
	detail("Started: " + pending.CreatedAt().Format(time.RFC3339))
	return lines
}

// composerMayFocus reports whether the composer may ask for the focus as it is
// made. MyGo's AutoFocus ignores an open modal, so a composer made under one
// would take the keyboard from it. A pop-out window is never covered.
func (v *View) composerMayFocus() bool {
	return v.composerWindow != nil || v.opts.Covered == nil || !ui.Untrack(v.opts.Covered)
}

func (v *View) buildReplyAllRecipients(cs *composerState) {
	danger := s.TextColor(theme.Of().Danger.Base)
	ui.Column().Key("mail-reply-all-recipients").Style(s.Gap(theme.SpaceXXS)).Children(func() {
		switchOn(v, func() recipientsPhase { return cs.recipients }, func(phase recipientsPhase) {
			switch phase {
			case recipientsLoading:
				ui.Text("Loading recipients…").Style(mutedCaption)
			case recipientsFailed:
				ui.Text("Recipients could not be loaded.").Style(danger)
			case recipientsEmpty:
				ui.Text("Reply all has no recipients other than this account. Nothing can be sent.").Style(danger)
			case recipientsReady:
				ui.Text("To: " + joinRecipients(cs.replyAllRecipients.To()))
				if cc := cs.replyAllRecipients.Cc(); len(cc) > 0 {
					ui.Text("Cc: " + joinRecipients(cc))
				}
			}
		})
	})
}

func (v *View) buildForwardAttachmentNotice(cs *composerState) {
	notice := func() string {
		switch {
		case cs.forwardOmitsAttachments:
			return "Attachments of the original are not included when forwarding from this account"
		case cs.forwardCheckFailed:
			return "Could not check the message for attachments. Attachments may not be included."
		default:
			return ""
		}
	}
	v.show(func() bool { return notice() != "" }, func() {
		ui.Text(live(v, notice)).Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().Warning.Base))
	})
}

func senderOptions(senders []domainmail.Recipient) []string {
	options := make([]string, 0, len(senders))
	for _, sender := range senders {
		options = append(options, sender.Value())
	}
	return options
}

// chosenSender is none for the mailbox address, so a primary-address send
// carries no From at all.
func (cs *composerState) chosenSender() domainshared.Option[domainmail.Recipient] {
	for i, sender := range cs.verifiedSenders {
		if i > 0 && sender.Value() == cs.fromChoice.Peek() {
			return domainshared.Some(sender)
		}
	}
	return domainshared.None[domainmail.Recipient]()
}

func withChosenSender[D any](cs *composerState, draft D, withFrom func(D, domainmail.Recipient) D) D {
	if from, ok := cs.chosenSender().Get(); ok {
		return withFrom(draft, from)
	}
	return draft
}

func joinRecipients(list []domainmail.Recipient) string {
	addresses := make([]string, len(list))
	for i, r := range list {
		addresses[i] = r.Value()
	}
	return strings.Join(addresses, ", ")
}

func composerBodyLabels(mode composerMode) (label, placeholder string) {
	switch mode {
	case composerReply:
		return "Reply message", "Write a reply"
	case composerReplyAll:
		return "Reply all message", "Write a reply to all"
	case composerForward:
		return "Forward note", "Add a note"
	default:
		return "Message", "Write a message"
	}
}

// forwardNoteDelay is how long the text rests before the forward note looks
// for formatting. Finding it reads the whole message, which a key press must
// not wait for in a long one.
const forwardNoteDelay = 250 * time.Millisecond

// buildForwardNote says the forwarded message stays plain text while the note
// above it carries formatting.
func (v *View) buildForwardNote(cs *composerState) {
	if cs.mode != composerForward {
		return
	}
	c := ui.Current()
	formatted := func() bool { return ui.Untrack(func() bool { return hasRichFormatting(cs.doc.Text()) }) }
	shown := ui.NewSignal(formatted())
	var cancel func()
	ui.Watch(cs.doc.Version, func(uint64, uint64) {
		if cancel != nil {
			cancel()
		}
		cancel = c.After(forwardNoteDelay, func() { shown.Set(formatted()) })
	})
	ui.Column().Style(s.Padding(0, theme.SpaceXL, theme.SpaceS)).Children(func() {
		ui.Show(shown.Get, func() {
			ui.Text("The forwarded message is added as plain text.").Style(mutedCaption)
		})
	})
}

func (v *View) composerStatusNotice(cs *composerState) (components.InfoBarSpec, bool) {
	msg, tone, alert, actionKind := v.composerStatusDetails(cs)
	spec := components.InfoBarSpec{
		ID:              "mail-composer-status",
		Tone:            tone,
		Message:         msg,
		Alert:           alert,
		AccessibleLabel: msg,
	}
	switch actionKind {
	case "permission":
		if v.canReviewMailWritePermission() {
			spec.ActionLabel = "Review Microsoft send permission…"
			spec.OnAction = v.requestSendPermission
		}
	case "reload":
		spec.ActionLabel = "Reload draft"
		spec.OnAction = v.reloadDraft
	case "duplicate":
		spec.ActionLabel = "Allow another send"
		spec.OnAction = func() {
			if cs.status == composerDuplicateConfirmation {
				cs.status = composerEditing
			}
		}
	}
	return spec, msg != ""
}

func (v *View) composerStatusDetails(cs *composerState) (msg string, tone theme.Tone, alert bool, actionKind string) {
	if msg, tone, alert, actionKind, ok := v.draftStatusDetails(cs); ok {
		return msg, tone, alert, actionKind
	}
	switch cs.status {
	case composerEditing:
		return "", theme.ToneInfo, false, ""
	case composerInvalidDraft:
		return cs.validationErr, theme.ToneError, true, ""
	case composerSending:
		return "Sending message…", theme.ToneInfo, false, ""
	case composerAccepted:
		return "Message sent.", theme.ToneSuccess, false, ""
	case composerAcceptedNeedsResolution:
		return "Message sent. Clear its status before sending another.", theme.ToneWarning, false, ""
	case composerRejectedNeedsResolution:
		return "The message was not sent, and its status could not be cleared. " + sendCacheErrorMessage(cs.statusCacheErr), theme.ToneError, true, ""
	case composerOutcomeUnknown:
		if v.pendingSend != nil && isDraftSendTarget(v.pendingSend.Target().Kind()) {
			m, _ := pendingSendCopy(v.account.ProviderKind, *v.pendingSend, certaintyUnknown, nil)
			return m, theme.ToneWarning, true, ""
		}
		return "This message may have been sent. Check Sent Items before sending it again.", theme.ToneWarning, true, ""
	case composerPermissionRequired:
		if !v.canReviewMailWritePermission() {
			return sendErrorMessage(v.account.ProviderKind, appmail.ErrSendPermissionRequired) +
				" Check that this account is allowed to send mail.", theme.ToneError, true, ""
		}
		return sendErrorMessage(v.account.ProviderKind, appmail.ErrSendPermissionRequired) +
			" Review the permission, then press Send again.", theme.ToneError, true, "permission"
	case composerProviderFailed:
		text := sendErrorMessage(v.account.ProviderKind, cs.statusErr)
		// These already say nothing was sent, and they hold for a send of the prepared
		// forward as well as for its preparation.
		refusal := errors.Is(cs.statusErr, appmail.ErrSendBlocked) || errors.Is(cs.statusErr, appmail.ErrSendRefused) ||
			errors.Is(cs.statusErr, appmail.ErrMailboxFull)
		if cs.mode == composerForward && !refusal {
			detail := text
			if errors.Is(cs.statusErr, appmail.ErrSendOutcomeUnknown) {
				detail = "The mail service could not confirm the original message."
			}
			// Many reasons already say it, and once is enough.
			prefix := "Forward could not be prepared."
			if !strings.Contains(detail, nothingSentSentence) {
				prefix += " " + nothingSentSentence
			}
			text = prefix + " " + detail
		}
		return text, theme.ToneError, true, ""
	case composerReplySourceUnavailable:
		switch cs.mode {
		case composerReply:
			return "The original message is no longer in the local cache. Reopen it before replying.", theme.ToneError, true, ""
		case composerReplyAll:
			return "The original message is no longer in the local cache. Reply all could not be prepared.", theme.ToneError, true, ""
		case composerForward:
			return "Forward could not be prepared. Nothing was sent. The original message is no longer in the local cache.", theme.ToneError, true, ""
		default:
			return "The original message is no longer in the local cache.", theme.ToneError, true, ""
		}
	case composerResolvedUnknown:
		return "The earlier send was cleared.", theme.ToneInfo, true, ""
	case composerCacheFailed:
		return sendCacheErrorMessage(cs.statusCacheErr), theme.ToneError, true, ""
	case composerDraftNotSent:
		return cs.draftNotSentMessage(), theme.ToneWarning, true, ""
	case composerCacheUnavailable:
		return "The send status could not be checked. Unlock your keyring before sending again.", theme.ToneError, true, ""
	case composerDuplicateConfirmation:
		return "The earlier message may still arrive later. Sending again could create a duplicate.", theme.ToneWarning, true, "duplicate"
	default:
		return "", theme.ToneInfo, false, ""
	}
}

// draftNotSentMessage says what stopped the saved draft and what to check on it.
func (cs *composerState) draftNotSentMessage() string {
	if cs.notSentStep == appmail.DraftStepFiles {
		return "The message was not sent, because its files could not be attached. It was saved as a draft that may miss some of them. Check it before sending it."
	}
	return "Reply all was not sent, because its recipients could not be confirmed. It was saved as a draft that may list other recipients. Check them before sending it."
}

func (v *View) buildComposerActions(cs *composerState) {
	p := theme.Of()
	discarded := func() bool { return cs.status == composerDraftDiscarded }
	canSubmit := func() bool {
		isDraftPending := v.pendingSend != nil && isDraftSendTarget(v.pendingSend.Target().Kind())
		return cs.status != composerResolvedUnknown && !isDraftPending && !discarded()
	}
	ui.Row().Key("mail-composer-footer").
		Style(
			s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(theme.SpaceS),
			s.Padding(theme.SpaceM, theme.SpaceL, theme.SpaceM, theme.Space5),
			s.BorderColor(p.Divider), s.BorderWidth(1, 0, 0, 0),
		).
		Children(func() {
			ui.Row().Key("mail-composer-footer-lead").Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.SpaceS), s.Wrap(true)).Children(func() {
				v.buildAttachButton(cs)
				v.buildFormatToggle(cs)
				for _, note := range v.composerFooterNotes(cs) {
					v.show(note.visible, func() {
						ui.Text(live(v, note.text)).Key(note.key).
							Style(s.MinWidth(0), s.FontSize(theme.Caption), s.TextColor(p.TextSubtle))
					})
				}
			})
			v.show(func() bool { return cs.bound && !discarded() }, func() {
				composerFooterButton("mail-discard-draft-button", func() string { return "Discard draft" }, footerGhost).
					Disabled(live(v, func() bool { return !v.canDiscardDraft() })).
					OnClick(v.act(v.askDiscardDraft))
			})
			composerFooterButton("mail-compose-cancel", live(v, func() string {
				if cs.bound {
					return "Close"
				}
				return "Discard"
			}), footerGhost).
				Disabled(live(v, func() bool { return cs.inFlight || v.draftBusy })).
				OnClick(v.act(v.closeComposer))
			v.show(func() bool { return v.draftWritesSupported() && cs.mode == composerNewMessage && canSubmit() }, func() {
				composerFooterButton("mail-save-draft-button", func() string { return "Save draft" }, footerSecondary).
					Disabled(live(v, func() bool { return !v.canSaveDraft() })).
					OnClick(v.act(v.saveDraft))
			})
			v.show(canSubmit, func() {
				composerFooterButton("mail-send-button", live(v, cs.sendButtonLabel), footerPrimary).
					Disabled(live(v, func() bool { return !v.canComposerSend() })).
					OnClick(v.act(v.submitComposer))
			})
		})
}

type footerButtonKind int

const (
	footerGhost footerButtonKind = iota
	footerSecondary
	footerPrimary
)

// composerFooterButton is a button of the footer in the design's three looks:
// Discard and Close with no surface, Save draft on the card fill with a firm hairline, and Send in
// the accent with its paper plane.
func composerFooterButton(key string, label func() string, kind footerButtonKind) ui.Element {
	p := theme.Of()
	look := s.Of(
		s.Height(theme.Length(theme.ControlHeight)), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Gap(6),
		s.Radius(theme.RadiusS), s.BorderWidth(1), s.BorderColor(s.Transparent), s.Background(s.Transparent),
		s.TextColor(p.Text),
	)
	weight := s.FontWeight(s.Regular)
	switch kind {
	case footerGhost:
		look = s.Of(look, s.Padding(0, 10), s.Hover(s.Background(p.ListHover)), s.Pressed(s.Background(p.Active)),
			s.Disabled(s.TextColor(p.TextDisabled)))
	case footerSecondary:
		weight = s.FontWeight(s.Medium)
		look = s.Of(look, s.Padding(0, theme.SpaceM), s.Background(p.Card), s.BorderColor(p.HairlineStrong),
			s.Hover(s.Background(p.ListHover.Over(p.Card))), s.Pressed(s.Background(p.Active)),
			s.Disabled(s.TextColor(p.TextDisabled), s.Opacity(0.6)))
	case footerPrimary:
		weight = s.FontWeight(s.Semibold)
		look = s.Of(look, s.Padding(0, theme.SpaceL), s.Background(p.Primary), s.TextColor(p.OnPrimary), s.BorderColor(p.Glass.Rim),
			s.Shadow(
				s.BoxShadow{Y: 1, Blur: 2, Color: p.ShadowAmbient},
				s.BoxShadow{Y: 4, Blur: 12, Color: p.Primary.Alpha(0.12)},
			),
			s.Hover(s.Background(p.PrimaryHover)), s.Pressed(s.Background(p.PrimaryPressed)),
			s.Disabled(s.Background(p.Active), s.TextColor(p.TextDisabled), s.BorderColor(p.Divider), s.Shadow(s.BoxShadow{Color: s.Transparent})))
	}
	return ui.ButtonBase().Key(key).
		Label(label).
		Style(look).
		Children(func() {
			if kind == footerPrimary {
				ui.Icon(icons.Send).Style(s.FontSize(theme.Length(theme.IconS)))
			}
			ui.Text(label).Style(s.FontSize(theme.Body), weight, s.SingleLine(true))
		})
}

func (v *View) submitComposer() {
	if !v.canComposerSend() || v.workflow == nil {
		return
	}
	cs := v.composer
	if cs.bound {
		v.sendBoundDraft()
		return
	}
	submission, errMsg := validateComposerDraft(cs, v.formattingOn())
	if errMsg != "" {
		cs.status = composerInvalidDraft
		cs.validationErr = errMsg
		return
	}

	cs.inFlight = true
	cs.status = composerSending
	cs.validationErr = ""
	attached := slices.Clone(cs.attachments)
	files := v.opts.AttachmentFiles
	workflow := v.workflow
	ctx := v.rootCtx

	go func() {
		if len(attached) > 0 {
			withFiles, msg := attachFilesToSubmission(ctx, files, submission, attached)
			if msg != "" {
				v.postUI(func() {
					cs.inFlight = false
					if v.composer == cs {
						cs.status = composerInvalidDraft
						cs.validationErr = msg
					}
				})
				return
			}
			submission = withFiles
		}

		outcome, sendErr := dispatchComposerSubmission(ctx, workflow, submission)
		pending, found, pendingErr := workflow.LoadPendingSend(ctx)
		v.postUI(func() {
			v.finishComposerSend(cs, outcome, sendErr, pending, found, pendingErr)
		})
	}()
}

// attachFilesToSubmission reads the picked files and puts them on whichever
// draft the submission holds. A non-empty message means nothing may be sent.
func attachFilesToSubmission(
	ctx context.Context,
	files AttachmentFiles,
	submission validatedSubmission,
	attached []SelectedLocalFile,
) (validatedSubmission, string) {
	if files == nil {
		return submission, "Attachment file access is unavailable. Nothing was sent."
	}
	outgoing := make([]domainmail.OutgoingAttachment, 0, len(attached))
	for _, f := range attached {
		att, err := files.ReadAttachment(ctx, f.Path, domainmail.MaxOutgoingAttachmentBytes)
		if err != nil {
			return submission, localAttachmentReadMessage(err)
		}
		outgoing = append(outgoing, att)
	}
	var err error
	switch submission.mode {
	case composerNewMessage:
		submission.draft, err = submission.draft.WithAttachments(outgoing)
	case composerReply:
		submission.replyDraft, err = submission.replyDraft.WithAttachments(outgoing)
	case composerReplyAll:
		submission.replyAll, err = submission.replyAll.WithAttachments(outgoing)
	case composerForward:
		submission.forward, err = submission.forward.WithAttachments(outgoing)
	}
	if err != nil {
		return submission, localAttachmentReadMessage(err)
	}
	return submission, ""
}

type validatedSubmission struct {
	mode       composerMode
	draft      domainmail.Draft
	replyDraft domainmail.ReplyDraft
	replyAll   domainmail.ReplyAllDraft
	forward    domainmail.ForwardDraft
}

func validateComposerDraft(cs *composerState, htmlOK bool) (validatedSubmission, string) {
	body, errMsg := cs.outgoingBody(htmlOK)
	if errMsg != "" {
		return validatedSubmission{}, errMsg
	}
	switch cs.mode {
	case composerNewMessage:
		rec, err := domainmail.ParseRecipient(cs.to.Peek())
		if err != nil {
			return validatedSubmission{}, "Enter one valid email address."
		}
		if strings.TrimSpace(cs.cc.Peek()) != "" {
			if _, err := parseRecipientList(cs.cc.Peek()); err != nil {
				return validatedSubmission{}, "Enter valid Cc email addresses or leave Cc empty."
			}
			return validatedSubmission{}, "Cc recipients are not supported for single-recipient send yet."
		}
		if strings.TrimSpace(cs.bcc.Peek()) != "" {
			if _, err := parseRecipientList(cs.bcc.Peek()); err != nil {
				return validatedSubmission{}, "Enter valid Bcc email addresses or leave Bcc empty."
			}
			return validatedSubmission{}, "Bcc recipients are not supported for single-recipient send yet."
		}
		subj, err := domainmail.ParseSubject(cs.subject.Peek())
		if err != nil {
			if errors.Is(err, domainmail.ErrMultilineSubject) {
				return validatedSubmission{}, "Keep the subject on one line."
			}
			return validatedSubmission{}, "Enter a subject."
		}
		return validatedSubmission{
			mode:  composerNewMessage,
			draft: withChosenSender(cs, domainmail.NewDraft(rec, subj, body.PlainText()).WithOutgoingBody(body), domainmail.Draft.WithFrom),
		}, ""
	case composerReply:
		return validatedSubmission{
			mode:       composerReply,
			replyDraft: withChosenSender(cs, domainmail.NewReplyDraft(cs.source, body.PlainText()).WithOutgoingBody(body), domainmail.ReplyDraft.WithFrom),
		}, ""
	case composerReplyAll:
		if cs.recipients != recipientsReady {
			return validatedSubmission{}, "Reply all recipients are not ready."
		}
		replyAll := domainmail.NewReplyAllDraft(cs.source, cs.replyAllRecipients, domainmail.NewPlainTextBody(body.PlainText())).
			WithOutgoingBody(body)
		return validatedSubmission{
			mode:     composerReplyAll,
			replyAll: withChosenSender(cs, replyAll, domainmail.ReplyAllDraft.WithFrom),
		}, ""
	case composerForward:
		list, err := parseRecipientList(cs.to.Peek())
		if err != nil {
			return validatedSubmission{}, "Enter one or more valid email addresses."
		}
		recipients, err := domainmail.NewRecipients(list)
		if err != nil {
			return validatedSubmission{}, "Enter one or more valid email addresses."
		}
		forward := domainmail.NewForwardDraft(cs.source, recipients, domainmail.NewPlainTextBody(body.PlainText())).
			WithOutgoingBody(body)
		return validatedSubmission{
			mode:    composerForward,
			forward: withChosenSender(cs, forward, domainmail.ForwardDraft.WithFrom),
		}, ""
	default:
		return validatedSubmission{}, "Invalid composer state."
	}
}

func parseRecipientList(raw string) ([]domainmail.Recipient, error) {
	normalized := strings.ReplaceAll(raw, ";", ",")
	parts := strings.Split(normalized, ",")
	var out []domainmail.Recipient
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		rec, err := domainmail.ParseRecipient(trimmed)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if len(out) == 0 {
		return nil, domainmail.ErrInvalidRecipient
	}
	return out, nil
}

func dispatchComposerSubmission(
	ctx context.Context,
	workflow *appmail.MailWorkflow,
	sub validatedSubmission,
) (appmail.SendOutcome, error) {
	now := time.Now()
	switch sub.mode {
	case composerNewMessage:
		return workflow.SendMessage(ctx, sub.draft, now)
	case composerReply:
		return workflow.ReplyToMessage(ctx, sub.replyDraft, now)
	case composerReplyAll:
		return workflow.ReplyAllToMessage(ctx, sub.replyAll, now)
	case composerForward:
		return workflow.ForwardMessage(ctx, sub.forward, now)
	default:
		return appmail.SendOutcome{}, appshared.ErrUnsupportedOperation
	}
}

func (v *View) finishComposerSend(
	cs *composerState,
	outcome appmail.SendOutcome,
	sendErr error,
	pending domainmail.PendingSend,
	found bool,
	pendingErr error,
) {
	cs.inFlight = false
	v.pendingSendLoaded = true
	v.pendingSendErr = pendingErr
	if pendingErr == nil {
		if found {
			pCopy := pending
			v.pendingSend = &pCopy
		} else {
			v.pendingSend = nil
		}
	}

	if v.composer != cs {
		return
	}
	if pendingErr != nil {
		cs.status = composerCacheUnavailable
		return
	}

	if sendErr == nil {
		switch outcome.Kind {
		case appmail.SendAccepted:
			v.pendingSend = nil
			cs.status = composerAccepted
		case appmail.SendAcceptedNeedsResolution:
			pCopy := outcome.Pending
			v.pendingSend = &pCopy
			cs.certainty = certaintyAccepted
			cs.status = composerAcceptedNeedsResolution
		case appmail.SendOutcomeUnknown:
			pCopy := outcome.Pending
			v.pendingSend = &pCopy
			cs.certainty = certaintyUnknown
			cs.status = composerOutcomeUnknown
		case appmail.SendDraftNotSent:
			pCopy := outcome.Pending
			v.pendingSend = &pCopy
			cs.certainty = certaintyUnknown
			cs.status = composerDraftNotSent
			cs.notSentStep = outcome.Step
		}
		return
	}

	var pendingReqErr *appmail.PendingResolutionRequiredError
	if errors.As(sendErr, &pendingReqErr) {
		pCopy := pendingReqErr.Pending
		v.pendingSend = &pCopy
		cs.certainty = certaintyUnknown
		cs.status = composerOutcomeUnknown
		return
	}
	var rejNeedsResErr *appmail.RejectedNeedsResolutionError
	if errors.As(sendErr, &rejNeedsResErr) {
		pCopy := rejNeedsResErr.Pending
		v.pendingSend = &pCopy
		cs.certainty = certaintyRejected
		cs.rejectedErr = rejNeedsResErr.Provider
		cs.statusCacheErr = rejNeedsResErr.Cache
		cs.status = composerRejectedNeedsResolution
		return
	}
	if errors.Is(sendErr, appmail.ErrReplySourceNotCached) {
		cs.status = composerReplySourceUnavailable
		return
	}
	if errors.Is(sendErr, appmail.ErrSendPermissionRequired) || errors.Is(sendErr, appshared.ErrAccessDenied) {
		cs.status = composerPermissionRequired
		cs.statusErr = sendErr
		return
	}
	if errors.Is(sendErr, appmail.ErrDraftChanged) {
		cs.status, cs.statusErr = composerDraftConflict, sendErr
		return
	}
	if isCacheError(sendErr) {
		cs.status = composerCacheFailed
		cs.statusCacheErr = sendErr
		return
	}
	cs.status = composerProviderFailed
	cs.statusErr = sendErr
}

func (v *View) resolvePendingSend() {
	if v.composer == nil || v.composer.inFlight || v.pendingSend == nil || v.workflow == nil {
		return
	}
	cs := v.composer
	pending := *v.pendingSend
	certainty := cs.certainty
	draftOp := isDraftSendTarget(pending.Target().Kind())
	cs.inFlight = true
	cs.status = composerSending

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		err := workflow.ResolvePendingSend(ctx, pending.OperationID())
		v.postUI(func() {
			cs.inFlight = false
			if v.composer != cs {
				return
			}
			if err != nil {
				var pendingReqErr *appmail.PendingResolutionRequiredError
				if errors.As(err, &pendingReqErr) {
					pCopy := pendingReqErr.Pending
					v.pendingSend = &pCopy
					cs.certainty = certaintyUnknown
					cs.status = composerOutcomeUnknown
					return
				}
				cs.status = composerCacheFailed
				cs.statusCacheErr = err
				return
			}
			v.pendingSend = nil
			v.pendingSendErr = nil
			v.pendingSendLoaded = true
			switch certainty {
			case certaintyAccepted:
				cs.status = composerAccepted
			case certaintyRejected:
				if errors.Is(cs.rejectedErr, appmail.ErrSendPermissionRequired) || errors.Is(cs.rejectedErr, appshared.ErrAccessDenied) {
					cs.status = composerPermissionRequired
					cs.statusErr = cs.rejectedErr
				} else {
					cs.status = composerProviderFailed
					cs.statusErr = cs.rejectedErr
				}
			default:
				if draftOp {
					cs.status = composerResolvedUnknown
				} else {
					cs.status = composerDuplicateConfirmation
				}
			}
		})
	}()
}

func isDraftSendTarget(kind domainmail.SendTargetKind) bool {
	return kind == domainmail.SendTargetReplyAll || kind == domainmail.SendTargetForward ||
		kind == domainmail.SendTargetSavedDraft
}

func pendingOperationLabel(target domainmail.SendTarget) string {
	switch target.Kind() {
	case domainmail.SendTargetNewMessage:
		return "New message"
	case domainmail.SendTargetReply:
		return "Reply to the source message"
	case domainmail.SendTargetReplyAll:
		return "Reply all to the source message"
	case domainmail.SendTargetForward:
		return "Forward the source message"
	case domainmail.SendTargetSavedDraft:
		return "Send a saved draft"
	default:
		return "Mail operation"
	}
}

func pendingSendCopy(provider appaccount.ProviderKind, pending domainmail.PendingSend, certainty pendingCertainty, rejectedErr error) (string, string) {
	switch certainty {
	case certaintyAccepted:
		return "Message sent, but its status could not be cleared.", "Clear status"
	case certaintyRejected:
		return sendErrorMessage(provider, rejectedErr) + " The status of the message could not be cleared.", "Clear status"
	default:
		if isDraftSendTarget(pending.Target().Kind()) {
			return draftUnknownSendCopy(pending.Phase()), "I checked Drafts and Sent Items"
		}
		return "This message may have been sent. Check Sent Items before sending it again.", "I checked Sent Items"
	}
}

func draftUnknownSendCopy(phase domainmail.SendPhase) string {
	switch phase.Kind() {
	case domainmail.PhaseCreateMayHaveDispatched:
		return "A draft may have been created. Check Drafts and Sent Items."
	case domainmail.PhaseDraftReady:
		return "A draft was created, but it may not have been sent. Check Drafts and Sent Items."
	case domainmail.PhaseSendMayHaveDispatched:
		return "This message may have been sent. Check Drafts and Sent Items."
	default:
		return "This message may have been sent. Check Sent Items before sending it again."
	}
}

func isCacheError(err error) bool {
	return errors.Is(err, appshared.ErrCacheUnavailable) ||
		errors.Is(err, appshared.ErrCacheInUse) ||
		errors.Is(err, appshared.ErrCacheMissingEncryptionKey) ||
		errors.Is(err, appshared.ErrCacheInvalidData) ||
		errors.Is(err, appshared.ErrCacheAccountMismatch) ||
		errors.Is(err, appmail.ErrSendAlreadyPending) ||
		errors.Is(err, appmail.ErrPendingSendMismatch) ||
		errors.Is(err, appmail.ErrPendingSendNotFound)
}
