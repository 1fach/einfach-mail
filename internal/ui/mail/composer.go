package mail

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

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
	composerDraftDiscarding
	composerDraftDiscarded
)

// recipientsPhase is how far loading a reply-all or forward source context got.
type recipientsPhase int

const (
	recipientsLoading recipientsPhase = iota
	recipientsReady
	recipientsEmpty
	recipientsFailed
)

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type composerState struct {
	open           bool
	mode           composerMode
	source         domainmail.ReplySource
	sourceSubject  string
	hasSourceSubj  bool
	to             string
	cc             string
	bcc            string
	subject        string
	body           string
	validationErr  string
	status         composerStatus
	statusErr      error
	statusCacheErr error
	certainty      pendingCertainty
	rejectedErr    error
	inFlight       bool
	session        uint64

	// verifiedSenders is the account's mailbox address followed by its aliases,
	// and is set only when the provider can send from an alias. fromChoice is
	// the address the From picker holds; the mailbox address, the first entry,
	// is the default and sends with no chosen sender.
	verifiedSenders []domainmail.Recipient
	fromChoice      string

	// recipients is the reply-all load state; replyAllRecipients is the set the
	// user is shown and that is sent, valid only when recipients is ready.
	recipients         recipientsPhase
	replyAllRecipients domainmail.ReplyAllRecipients
	// forwardOmitsAttachments is set when the provider's forward drops the
	// source's attachments; forwardCheckFailed when that could not be read.
	forwardOmitsAttachments bool
	forwardCheckFailed      bool

	// draft is the draft on the server the composer is bound to once bound.
	// Its content is what the server holds, so an edit is a save only when it
	// differs. serverDirty is set when the composer changed the server's
	// drafts, and closing it then syncs the lists. confirmDiscard is the
	// Discard draft confirmation.
	draft          domainmail.VersionedServerDraft
	bound          bool
	serverDirty    bool
	confirmDiscard bool

	attachments   []SelectedLocalFile
	attachPicking bool
	attachErr     string

	// richMode composes in the rich text editor, whose document is richDoc.
	// body is the plain-text field's text and is not kept up to date while
	// richMode is set. formatChoice is the format switcher's selection.
	// confirmPlain is the Switch to plain text confirmation. linkOpen shows the
	// link row, which edits linkURL and shows linkErr.
	richMode     bool
	richDoc      *richtext.Document
	formatChoice int
	confirmPlain bool
	linkOpen     bool
	linkURL      string
	linkErr      string

	// caretToStart asks the body field to put its caret before the inserted
	// signature on the next build, so the user types above it.
	caretToStart bool
	// bodyFocus and bodyWasFocused catch the first Tab into the body field,
	// which selects all of its text and would let the first key typed replace
	// the signature. signedBody is the body as inserted; once it differs the
	// user has edited it and the field is left alone.
	bodyFocus      ui.Handle
	bodyWasFocused bool
	signedBody     string
}

func (v *View) openNewComposer() {
	if v.focusOpenComposer() {
		return
	}
	if !v.mailCaps().Supports(domainaccount.MailActionSend) || v.syncStatus.isActive() {
		return
	}
	v.openComposerState(composerState{
		open:    true,
		mode:    composerNewMessage,
		session: v.nextComposerSession(),
	})
}

func (v *View) openReplyComposer() {
	if v.focusOpenComposer() {
		return
	}
	if !v.mailCaps().Supports(domainaccount.MailActionReply) || v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return
	}
	if v.detail.kind != detailOpened || v.selectedFolder == nil {
		return
	}
	msg := v.detail.opened.Message()
	if msg.Folder() != *v.selectedFolder || !v.selectedMessageIsCached(msg.ID()) {
		return
	}
	subj, hasSubj := msg.Metadata().Subject().Get()
	v.openComposerState(composerState{
		open:          true,
		mode:          composerReply,
		source:        domainmail.NewReplySource(msg.Folder(), msg.ID()),
		sourceSubject: subj,
		hasSourceSubj: hasSubj,
		session:       v.nextComposerSession(),
	})
}

func (v *View) openReplyAllComposer() {
	v.openDraftReplyOrForward(composerReplyAll, domainaccount.MailActionReplyAll)
}

func (v *View) openForwardComposer() {
	v.openDraftReplyOrForward(composerForward, domainaccount.MailActionForward)
}

func (v *View) openDraftReplyOrForward(mode composerMode, action domainaccount.MailAction) {
	if v.focusOpenComposer() {
		return
	}
	if !v.mailCaps().Supports(action) || v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return
	}
	if v.detail.kind != detailOpened || v.selectedFolder == nil {
		return
	}
	msg := v.detail.opened.Message()
	if msg.Folder() != *v.selectedFolder || !v.selectedMessageIsCached(msg.ID()) {
		return
	}
	subj, hasSubj := msg.Metadata().Subject().Get()
	v.openComposerState(composerState{
		open:          true,
		mode:          mode,
		source:        domainmail.NewReplySource(msg.Folder(), msg.ID()),
		sourceSubject: subj,
		hasSourceSubj: hasSubj,
		session:       v.nextComposerSession(),
	})
	v.loadReplyContext(v.composer)
}

// loadReplyContext reads the source's addressing off the UI thread, then
// computes the reply-all recipients the composer shows and sends.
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

// applyReplyContext records a loaded context. Without a known own address the
// account could not be excluded from a reply all, so that case fails closed.
// The account's aliases are excluded like its own address.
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

func (v *View) openComposerState(st composerState) {
	st.status = composerEditing
	if !v.pendingSendLoaded || v.pendingSendErr != nil {
		st.status = composerCacheUnavailable
	}
	if v.pendingSend != nil {
		st.certainty = certaintyUnknown
	}
	if v.mailCaps().Supports(domainaccount.MailActionSendFromAlias) {
		st.verifiedSenders = v.account.Profile.VerifiedSenders()
	}
	if len(st.verifiedSenders) > 0 {
		st.fromChoice = st.verifiedSenders[0].Value()
	}
	v.composer = &st
	v.settleSignature(&st)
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
		return "Reply to message"
	case composerReplyAll:
		return "Reply to all"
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
	case composerReply:
		return "Send reply"
	case composerReplyAll:
		return "Send reply all"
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

// inlineComposerOpen reports whether the composer sits in the reading pane's
// slot: it is open and has not been popped out into its own window.
func (v *View) inlineComposerOpen() bool {
	return v.composer != nil && v.composer.open && v.composerWindow == nil
}

// buildComposerPane builds the composer as an opaque card: a header strip that
// names it and moves it between the reading pane and its own window, the
// scrolling form, and the footer with the draft note and the actions. compact
// puts the sidebar toggle at the start of the strip, as the reader's strip does.
func (v *View) buildComposerPane(compact bool) {
	if v.composer == nil || !v.composer.open {
		return
	}
	cs := v.composer
	p := theme.Of()
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-composer").
		Role(ui.RoleGroup).
		Label("Composer").
		Style(style.Background(p.Card), style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).
		Children(func() {
			v.buildComposerHeader(cs, p, compact)
			ui.ScrollView().Key("mail-composer-scroll").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Gap(theme.SpaceM), style.Padding(theme.SpaceL)).Children(func() {
					if v.pendingSend != nil {
						v.buildPendingSendRecoveryBanner(*v.pendingSend, cs, p)
					}
					v.buildPendingDraftBanner("mail-composer-pending-draft")
					v.buildComposerFormFields(cs)
					v.buildComposerStatusBanner(cs, p)
					v.buildComposerDisclaimer(cs, p)
				})
			})
			v.buildComposerActions(cs, p)
		})
}

// buildComposerHeader builds the composer's 52 px strip: its title, and the
// window action, Pop out in the reading pane and Dock back in its own window.
func (v *View) buildComposerHeader(cs *composerState, p theme.Palette, compact bool) {
	popped := v.composerWindow != nil
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("mail-composer-header").
		Style(style.MinHeight(theme.Scaled(theme.PaneHeaderHeight)), style.NoShrink(true), style.Align(style.Center), style.Gap(theme.SpaceS), style.Padding(0, theme.SpaceL, 0, theme.SpaceL), style.BorderColor(p.Divider), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if compact && v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			ui.Text(cs.title(v.pendingSend != nil)).
				Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).
				Role(ui.RoleHeading).
				Level(2)
			switch {
			case popped:
				components.GlassPillGroup("composer-window", "Window actions", components.GlassPillAction{
					ID: "composer-dock-back", Label: dockBackLabel, Icon: icons.DockIn, OnClick: v.dockComposer,
				})
			case v.opts.PopoutHost != nil:
				components.GlassPillGroup("composer-window", "Window actions", components.GlassPillAction{
					ID: "composer-pop-out", Label: popOutLabel, Icon: icons.PopOut, OnClick: v.popOutComposer,
				})
			}
		})
}

// buildComposerDialogs builds the confirmations of the composer's window: the
// discard of a server draft and the loss of rich text formatting. They render
// in whichever window hosts the composer.
func (v *View) buildComposerDialogs() {
	if v.composer == nil {
		return
	}
	v.buildDiscardDraftDialog()
	v.buildPlainTextSwitchDialog()
}

func (v *View) buildPendingSendRecoveryBanner(

	pending domainmail.PendingSend,
	cs *composerState,
	p theme.Palette,
) {
	msg, btnLabel := pendingSendCopy(pending, cs.certainty, cs.rejectedErr)
	target := pending.Target()
	// TODO(mygo 1.0): .Background(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-pending-send").
		Role(ui.RoleAlert).
		Label(pendingOperationLabel(target)+". "+msg).
		Style(style.Padding(theme.SpaceM), style.Gap(theme.SpaceS), style.Background(p.Muted), style.BorderWidth(1), style.BorderColor(p.Warning.Base), style.Radius(theme.RadiusCard)).
		Children(func() {
			ui.Text(msg)
			switch target.Kind() {
			case domainmail.SendTargetNewMessage:
				if r, ok := target.Recipient().Get(); ok {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("To: "+r.Value()).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
				if s, ok := target.Subject().Get(); ok {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Subject: "+s).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
			case domainmail.SendTargetReply:
				ui.Text("Reply to the source message").Style(style.FontSize(theme.Caption()))
				if s, ok := target.Subject().Get(); ok {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Original subject: "+s).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				} else {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Original message has no subject").Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
			case domainmail.SendTargetReplyAll:
				ui.Text("Reply all to the source message").Style(style.FontSize(theme.Caption()))
				if s, ok := target.Subject().Get(); ok {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Original subject: "+s).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
			case domainmail.SendTargetForward:
				ui.Text("Forward the source message").Style(style.FontSize(theme.Caption()))
				if s, ok := target.Subject().Get(); ok {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Original subject: "+s).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
			case domainmail.SendTargetSavedDraft:
				ui.Text("Send the saved draft").Style(style.FontSize(theme.Caption()))
				if s, ok := target.Subject().Get(); ok {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Subject: "+s).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Started: "+pending.CreatedAt().Format(time.RFC3339)).
				Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
			ui.Row().Children(func() {
				ui.Button(btnLabel).Key("resolve-pending-mail-send").
					Disabled(cs.inFlight).
					OnClick(v.resolvePendingSend)
			})
		})
}

func (v *View) buildComposerFormFields(cs *composerState) {
	disabled := v.composerFieldsDisabled()
	draftsEnabled := v.draftWritesSupported()
	sess := cs.session
	ui.Form(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(cs.verifiedSenders) > 1 {
			ui.Field("From", func() {
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep cs.fromChoice in a *ui.Signal and pass it
				ui.Select(&cs.fromChoice, senderOptions(cs.verifiedSenders)).Key(fmt.Sprintf("mail-from-select-%d", sess)).
					Label("From").
					Disabled(disabled)
			})
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch cs.mode {
		case composerNewMessage:
			ui.Field("To", func() {
				components.RecipientInput(components.RecipientInputSpec{
					ID:          fmt.Sprintf("mail-recipient-input-%d", sess),
					Label:       "To",
					Placeholder: "name@example.com",
					Value:       &cs.to,
					Suggestions: v.contactSuggestions,
					Multi:       draftsEnabled,
					Disabled:    disabled,
					AutoFocus:   true,
				})
			})
			v.buildContactsNotice()
			ui.Field("Cc", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep cs.cc in a *ui.Signal and pass it
				ui.TextInput(&cs.cc).
					Placeholder(ccBccPlaceholder(draftsEnabled)).Key(fmt.Sprintf("mail-cc-input-%d", sess)).
					Label("Cc").
					Disabled(disabled)
			})
			ui.Field("Bcc", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep cs.bcc in a *ui.Signal and pass it
				ui.TextInput(&cs.bcc).
					Placeholder(ccBccPlaceholder(draftsEnabled)).Key(fmt.Sprintf("mail-bcc-input-%d", sess)).
					Label("Bcc").
					Disabled(disabled)
			})
			ui.Field("Subject", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep cs.subject in a *ui.Signal and pass it
				ui.TextInput(&cs.subject).
					Placeholder("Subject").Key(fmt.Sprintf("mail-subject-input-%d", sess)).
					Label("Subject").
					Disabled(disabled)
			})
			v.buildComposerAttachmentsSection(cs, disabled)
		case composerReply:
			buildComposerSourceContext("mail-reply-context",
				"The mail service will use the original message's reply recipients, including Reply-To when present.",
				cs.sourceSubject, cs.hasSourceSubj)
		case composerReplyAll:
			buildReplyAllRecipients(cs)
			buildComposerSourceContext("mail-reply-all-context",
				"Reply all goes to exactly the recipients shown above.",
				cs.sourceSubject, cs.hasSourceSubj)
		case composerForward:
			ui.Field("Forward to", func() {
				components.RecipientInput(components.RecipientInputSpec{
					ID:          fmt.Sprintf("mail-forward-recipient-input-%d", sess),
					Label:       "Forward to",
					Placeholder: "name@example.com",
					Value:       &cs.to,
					Suggestions: v.contactSuggestions,
					Multi:       true,
					Disabled:    disabled,
					AutoFocus:   true,
				})
			})
			v.buildContactsNotice()
			buildComposerSourceContext("mail-forward-context",
				"Forward the original message.",
				cs.sourceSubject, cs.hasSourceSubj)
			buildForwardAttachmentNotice(cs)
		}

		v.buildComposerBody(cs, disabled)
	}).Key("mail-composer-form")

}

// ccBccPlaceholder says who may use Cc and Bcc: a plain send takes one
// recipient, while a saved draft keeps any number.
func ccBccPlaceholder(draftsEnabled bool) string {
	if draftsEnabled {
		return "Optional (saved with the draft; sending needs a saved draft)"
	}
	return "Optional (single-recipient To only)"
}

func buildReplyAllRecipients(cs *composerState) {
	p := theme.Of()
	ui.Column().Key("mail-reply-all-recipients").Style(style.Gap(theme.SpaceXXS)).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch cs.recipients {
		case recipientsLoading:
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Loading recipients…").Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
		case recipientsFailed:
			// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Recipients could not be loaded. Nothing was sent.").Style(style.TextColor(p.Danger.Base))
		case recipientsEmpty:
			// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Reply all has no recipients other than this account. Nothing can be sent.").Style(style.TextColor(p.Danger.Base))
		case recipientsReady:
			ui.Text("To: " + joinRecipients(cs.replyAllRecipients.To()))
			if cc := cs.replyAllRecipients.Cc(); len(cc) > 0 {
				ui.Text("Cc: " + joinRecipients(cc))
			}
		}
	})
}

func buildForwardAttachmentNotice(cs *composerState) {
	p := theme.Of()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case cs.forwardOmitsAttachments:
		// TODO(mygo 1.0): .TextColor(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Attachments are not included when forwarding from this account").
			Style(style.FontSize(theme.Caption()), style.TextColor(p.Warning.Base))
	case cs.forwardCheckFailed:
		// TODO(mygo 1.0): .TextColor(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Could not check the message for attachments. Attachments may not be included.").
			Style(style.FontSize(theme.Caption()), style.TextColor(p.Warning.Base))
	}
}

func senderOptions(senders []domainmail.Recipient) []string {
	options := make([]string, 0, len(senders))
	for _, sender := range senders {
		options = append(options, sender.Value())
	}
	return options
}

// chosenSender is the alias the From picker holds. It is none for the mailbox
// address, which is every send's default, so a primary-address send carries no
// From at all.
func (cs *composerState) chosenSender() domainshared.Option[domainmail.Recipient] {
	for i, sender := range cs.verifiedSenders {
		if i > 0 && sender.Value() == cs.fromChoice {
			return domainshared.Some(sender)
		}
	}
	return domainshared.None[domainmail.Recipient]()
}

// withChosenSender sends draft from the alias the From picker holds, and
// returns it unchanged for the mailbox address.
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

func buildComposerSourceContext(id, description, subject string, hasSubject bool) {
	p := theme.Of()
	ui.Column().Key(id).Style(style.Gap(theme.SpaceXXS)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(description).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
		if hasSubject {
			ui.Text("Original subject: " + subject).Style(style.FontSize(theme.Caption()))
		}
	})
}

func composerBodyLabels(mode composerMode) (string, string, string) {
	switch mode {
	case composerReply:
		return "Reply", "Plain-text reply", "Write a plain-text reply"
	case composerReplyAll:
		return "Reply all", "Plain-text reply to all", "Write a plain-text reply to all"
	case composerForward:
		return "Note", "Plain-text forward note", "Add a plain-text note"
	default:
		return "Message", "Plain-text message", "Write a plain-text message"
	}
}

func (v *View) buildComposerDisclaimer(cs *composerState, p theme.Palette) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if cs.richMode {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(richDisclaimer(cs.mode)).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
		return
	}
	var text string
	switch cs.mode {
	case composerReply:
		text = "Replies use plain text. The app keeps reply content in memory and saves no body in its local send status."
	case composerReplyAll:
		text = "Reply all uses plain text. The app keeps reply content in memory and saves no body in its local send status."
	case composerForward:
		text = "Your note uses plain text. The app saves no message body in its local send status."
	default:
		text = "Messages use plain text and one recipient. The app saves no message body in its local send status."
		if v.draftWritesSupported() {
			text = "Messages use plain text. Save draft keeps the message on the mail server, where it is not encrypted by this app. The app saves no message body in its local send status."
		}
	}
	// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(text).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
}

// richDisclaimer says what a rich text message contains and what the app keeps.
func richDisclaimer(mode composerMode) string {
	const policy = " Rich text is sent as sanitized HTML with no images or other remote content, and links must use https or mailto. The app saves no message body in its local send status."
	switch mode {
	case composerReply:
		return "Your reply uses rich text." + policy
	case composerReplyAll:
		return "Your reply to all uses rich text." + policy
	case composerForward:
		return "Your note uses rich text; the forwarded message is added as plain text." + policy
	default:
		return "Your message uses rich text." + policy
	}
}

func (v *View) buildComposerStatusBanner(cs *composerState, _ theme.Palette) {
	msg, tone, alert, actionKind := v.composerStatusDetails(cs)
	if msg == "" {
		return
	}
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
			spec.OnAction = func() {
				v.dropComposer()
				v.requestSendPermission()
			}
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
	components.InfoBar(spec)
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
		return "The mail service accepted the message for processing. This does not confirm delivery.", theme.ToneSuccess, false, ""
	case composerAcceptedNeedsResolution:
		return "The mail service accepted the message, but the local send marker remains. Clear it before sending another message.", theme.ToneWarning, false, ""
	case composerRejectedNeedsResolution:
		return "The mail service rejected this message, but the local send marker could not be cleared. " + sendCacheErrorMessage(cs.statusCacheErr), theme.ToneError, true, ""
	case composerOutcomeUnknown:
		if v.pendingSend != nil && isDraftSendTarget(v.pendingSend.Target().Kind()) {
			m, _ := pendingSendCopy(*v.pendingSend, certaintyUnknown, nil)
			return m, theme.ToneWarning, true, ""
		}
		return "The send outcome is unknown. The app will not resend this message automatically. Check Sent Items.", theme.ToneWarning, true, ""
	case composerPermissionRequired:
		if !v.canReviewMailWritePermission() {
			return sendErrorMessage(appmail.ErrSendPermissionRequired) +
				" Check that this account is allowed to send mail.", theme.ToneError, true, ""
		}
		return sendErrorMessage(appmail.ErrSendPermissionRequired) +
			" Review the delegated Mail.Send request to continue. Approval grants permission but does not send this message. Return here and press Send to submit it.", theme.ToneError, true, "permission"
	case composerProviderFailed:
		text := sendErrorMessage(cs.statusErr)
		if cs.mode == composerForward {
			detail := text
			if errors.Is(cs.statusErr, appmail.ErrSendOutcomeUnknown) {
				detail = "The mail service could not confirm the original message."
			}
			text = "Forward could not be prepared. Nothing was sent. " + detail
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
		return "The unresolved operation was cleared after manual review. This composer will not submit it again.", theme.ToneInfo, true, ""
	case composerCacheFailed:
		return sendCacheErrorMessage(cs.statusCacheErr), theme.ToneError, true, ""
	case composerDraftNotSent:
		return "The reply all was saved as a draft but not sent: its recipients could not be confirmed. The draft may still list recipients that were not shown here, so check them in Drafts before sending it from another app. The app will not retry or resend it automatically.", theme.ToneWarning, true, ""
	case composerCacheUnavailable:
		return "The local encrypted cache could not confirm send status. Resolve cache access before another send.", theme.ToneError, true, ""
	case composerDuplicateConfirmation:
		return "The earlier message may still arrive later. Sending again could create a duplicate.", theme.ToneWarning, true, "duplicate"
	default:
		return "", theme.ToneInfo, false, ""
	}
}

// plainDraftNote says why Save draft is off in Rich text or with attachments.
const plainDraftNote = "Drafts save in Plain text without attachments."

// draftNoteVisible reports whether the footer explains that a draft cannot be
// saved: the account keeps drafts, and Rich text or an attachment rules it out.
func (v *View) draftNoteVisible(cs *composerState) bool {
	return v.draftWritesSupported() && cs.mode == composerNewMessage && (cs.richMode || len(cs.attachments) > 0)
}

// buildComposerActions builds the footer: the one-line draft note, then
// Discard (Discard draft and Close for a draft on the server), Save draft and
// Send.
func (v *View) buildComposerActions(cs *composerState, p theme.Palette) {
	isDraftPending := v.pendingSend != nil && isDraftSendTarget(v.pendingSend.Target().Kind())
	hideSubmit := cs.status == composerResolvedUnknown || isDraftPending
	discarded := cs.status == composerDraftDiscarded
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("mail-composer-footer").
		Style(style.NoShrink(true), style.Wrap(true), style.Align(style.Center), style.Gap(theme.SpaceS), style.Padding(theme.SpaceS, theme.SpaceL), style.BorderColor(p.Divider), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.draftNoteVisible(cs) {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(plainDraftNote).
					Style(style.Grow(1), style.MinWidth(0), style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
			} else {
				ui.Box().Key("mail-composer-footer-spacer").Style(style.Grow(1))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if cs.bound {
				if !discarded {
					ui.Button("Discard draft").Key("mail-discard-draft-button").
						Disabled(!v.canDiscardDraft()).
						OnClick(v.askDiscardDraft)
				}
				ui.Button("Close").Key("mail-compose-cancel").
					Disabled(cs.inFlight).
					OnClick(v.closeComposer)
			} else {
				ui.Button("Discard").Key("mail-compose-cancel").
					Disabled(cs.inFlight).
					OnClick(v.closeComposer)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.draftWritesSupported() && cs.mode == composerNewMessage && !hideSubmit && !discarded {
				ui.Button("Save draft").Key("mail-save-draft-button").
					Disabled(!v.canSaveDraft()).
					OnClick(v.saveDraft)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !hideSubmit && !discarded {
				ui.PrimaryButton(cs.sendButtonLabel()).Key("mail-send-button").
					Disabled(!v.canComposerSend()).
					OnClick(v.submitComposer)
			}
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
	submission, errMsg := validateComposerDraft(cs)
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
		if submission.mode == composerNewMessage && len(attached) > 0 {
			if files == nil {
				v.postUI(func() {
					cs.inFlight = false
					if v.composer == cs {
						cs.status = composerInvalidDraft
						cs.validationErr = "Attachment file access is unavailable. Nothing was sent."
					}
				})
				return
			}
			outgoing := make([]domainmail.OutgoingAttachment, 0, len(attached))
			for _, f := range attached {
				att, readErr := files.ReadAttachment(ctx, f.Path, domainmail.MaxOutgoingAttachmentBytes)
				if readErr != nil {
					v.postUI(func() {
						cs.inFlight = false
						if v.composer == cs {
							cs.status = composerInvalidDraft
							cs.validationErr = localAttachmentReadMessage(readErr)
						}
					})
					return
				}
				outgoing = append(outgoing, att)
			}
			withAtts, attErr := submission.draft.WithAttachments(outgoing)
			if attErr != nil {
				v.postUI(func() {
					cs.inFlight = false
					if v.composer == cs {
						cs.status = composerInvalidDraft
						cs.validationErr = localAttachmentReadMessage(attErr)
					}
				})
				return
			}
			submission.draft = withAtts
		}

		outcome, sendErr := dispatchComposerSubmission(ctx, workflow, submission)
		pending, found, pendingErr := workflow.LoadPendingSend(ctx)
		v.postUI(func() {
			v.finishComposerSend(cs, outcome, sendErr, pending, found, pendingErr)
		})
	}()
}

type validatedSubmission struct {
	mode       composerMode
	draft      domainmail.Draft
	replyDraft domainmail.ReplyDraft
	replyAll   domainmail.ReplyAllDraft
	forward    domainmail.ForwardDraft
}

func validateComposerDraft(cs *composerState) (validatedSubmission, string) {
	body, errMsg := cs.outgoingBody()
	if errMsg != "" {
		return validatedSubmission{}, errMsg
	}
	switch cs.mode {
	case composerNewMessage:
		rec, err := domainmail.ParseRecipient(cs.to)
		if err != nil {
			return validatedSubmission{}, "Enter one valid email address."
		}
		if strings.TrimSpace(cs.cc) != "" {
			if _, err := parseRecipientList(cs.cc); err != nil {
				return validatedSubmission{}, "Enter valid Cc email addresses or leave Cc empty."
			}
			return validatedSubmission{}, "Cc recipients are not supported for single-recipient send yet."
		}
		if strings.TrimSpace(cs.bcc) != "" {
			if _, err := parseRecipientList(cs.bcc); err != nil {
				return validatedSubmission{}, "Enter valid Bcc email addresses or leave Bcc empty."
			}
			return validatedSubmission{}, "Bcc recipients are not supported for single-recipient send yet."
		}
		subj, err := domainmail.ParseSubject(cs.subject)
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
		list, err := parseRecipientList(cs.to)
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

func pendingSendCopy(pending domainmail.PendingSend, certainty pendingCertainty, rejectedErr error) (string, string) {
	switch certainty {
	case certaintyAccepted:
		return "The mail service accepted this message for processing. The local send marker could not be cleared.", "Clear accepted send marker"
	case certaintyRejected:
		return sendErrorMessage(rejectedErr) + " The local send marker could not be cleared.", "Clear rejected send marker"
	default:
		if isDraftSendTarget(pending.Target().Kind()) {
			return draftUnknownSendCopy(pending.Phase()), "I checked Drafts and Sent Items"
		}
		return "The mail service may have accepted this message. Check Sent Items before deciding whether to send another copy.", "I checked Sent Items"
	}
}

func draftUnknownSendCopy(phase domainmail.SendPhase) string {
	switch phase.Kind() {
	case domainmail.PhaseCreateMayHaveDispatched:
		return "The mail service may have created a draft. Check Drafts and Sent Items. The app will not retry this operation."
	case domainmail.PhaseDraftReady:
		return "A draft was created, but sending was not confirmed. Check Drafts and Sent Items. The app will not resend it automatically."
	case domainmail.PhaseSendMayHaveDispatched:
		return "Sending may have succeeded. Check Drafts and Sent Items. The app will not resend this operation automatically."
	default:
		return "The mail service may have accepted this message. Check Sent Items before deciding whether to send another copy."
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
