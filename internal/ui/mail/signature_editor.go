package mail

import (
	"context"
	"errors"

	"sync/atomic"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	signatureHelpText = "Added to the message when you write a new message, reply, reply all or forward, " +
		"where you can edit or delete it. It is stored only in this account's encrypted cache on this device, " +
		"never on the mail server. Signing out removes it with the cache."
	signatureSavedMessage      = "Signature saved."
	signatureRemovedMessage    = "Signature removed."
	signatureSaveFailedMessage = "The signature could not be saved. Nothing was changed."
	signatureLoadFailedMessage = "The saved signature could not be loaded, so it cannot be changed right now."
	signatureTooLongMessage    = "The signature is too long. Shorten it to save."
	signatureInvalidMessage    = "The signature contains characters that cannot be used. Remove them to save."
	signatureLoadingMessage    = "Loading signature…"
	signatureFieldPlaceholder  = "Your name, role and contact details"
	signatureFieldHeight       = 120
	signatureNoticeKey         = "signature-status"
	signatureCounterFormat     = "%d of %d characters"
)

type signatureStatus int

const (
	signatureLoading signatureStatus = iota
	signatureReady
	signatureSaving
	signatureLoadFailed
)

type signatureNotice int

const (
	signatureNoNotice signatureNotice = iota
	signatureSaved
	signatureRemoved
	signatureSaveFailed
)

// SignatureEditorOptions configures a SignatureEditor.
type SignatureEditorOptions struct {
	// Workflow stores the signature in the account's encrypted cache.
	Workflow *appmail.MailWorkflow
	// PostUI runs fn on the UI thread; background results arrive through it.
	PostUI func(fn func())
}

// SignatureEditor is the Settings card that edits one account's plain-text
// signature. The text is edited freely and stored only on an explicit save.
// Its methods run on the UI thread.
type SignatureEditor struct {
	opts   SignatureEditorOptions
	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool

	status signatureStatus
	saved  domainmail.Signature
	draft  string

	notice      signatureNotice
	noticeDraft string
}

// NewSignatureEditor returns an editor and starts reading the saved signature.
func NewSignatureEditor(opts SignatureEditorOptions) *SignatureEditor {
	ctx, cancel := context.WithCancel(context.Background())
	e := &SignatureEditor{opts: opts, ctx: ctx, cancel: cancel}
	workflow := opts.Workflow
	go func() {
		signature, err := workflow.LoadSignature(ctx)
		e.post(func() {
			if err != nil {
				e.status = signatureLoadFailed
				return
			}
			e.saved, e.draft, e.status = signature, signature.Text(), signatureReady
		})
	}()
	return e
}

// Close drops background results that have not arrived yet.
func (e *SignatureEditor) Close() {
	e.closed.Store(true)
	e.cancel()
}

func (e *SignatureEditor) post(fn func()) {
	e.opts.PostUI(func() {
		if e.closed.Load() {
			return
		}
		fn()
	})
}

// loaded reports whether the saved signature finished loading, or failed to.
func (e *SignatureEditor) loaded() bool { return e.status != signatureLoading }

// Build renders the signature card.
func (e *SignatureEditor) Build() {
	parsed, parseErr := domainmail.ParseSignature(e.draft)
	editable := e.status == signatureReady || e.status == signatureSaving
	dirty := parseErr == nil && parsed.Text() != e.saved.Text()
	pad := func(build func()) func() {
		return func() {
			ui.Column().Key("body").Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceS)).Children(build)
		}
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "signature",
		Label: "Email signature",
		Rows: []components.InsetRow{
			{ID: "header", Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:          "row",
					Title:       "Email signature",
					Description: signatureHelpText,
				})
			}},
			{ID: "field", Build: pad(func() { e.buildField(editable) })},
			{ID: "status", Build: pad(func() { e.buildStatus(parsed, parseErr) })},
			{ID: "save", Build: pad(func() {
				ui.PrimaryButton("Save signature").Key("signature-save").
					Disabled(e.status != signatureReady || !dirty).
					OnClick(e.save)
			})},
		},
	})
}

func (e *SignatureEditor) buildField(editable bool) {
	ui.Field("Signature", func() {
		// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep e.draft in a *ui.Signal and pass it
		ui.TextArea(&e.draft).
			Placeholder(signatureFieldPlaceholder).Key("signature-input").
			Label("Signature").
			Style(s.Height(signatureFieldHeight)).
			Disabled(!editable)
	})
}

func (e *SignatureEditor) buildStatus(parsed domainmail.Signature, parseErr error) {
	p := theme.Of()
	count := utf8.RuneCountInString(e.draft)
	if parseErr == nil {
		count = utf8.RuneCountInString(parsed.Text())
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case e.status == signatureLoading:
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(signatureLoadingMessage).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
		return
	case e.status == signatureLoadFailed:
		e.buildNotice(signatureLoadFailedMessage, theme.ToneError)
		return
	}
	// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Textf(signatureCounterFormat, count, domainmail.MaxSignatureRunes).
		Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
	switch {
	case errors.Is(parseErr, domainmail.ErrSignatureTooLong):
		e.buildNotice(signatureTooLongMessage, theme.ToneError)
	case parseErr != nil:
		e.buildNotice(signatureInvalidMessage, theme.ToneError)
	case e.notice != signatureNoNotice && e.noticeDraft == e.draft:
		switch e.notice {
		case signatureSaved:
			e.buildNotice(signatureSavedMessage, theme.ToneSuccess)
		case signatureRemoved:
			e.buildNotice(signatureRemovedMessage, theme.ToneSuccess)
		case signatureSaveFailed:
			e.buildNotice(signatureSaveFailedMessage, theme.ToneError)
		}
	}
}

func (e *SignatureEditor) buildNotice(message string, tone theme.Tone) {
	components.InfoBar(components.InfoBarSpec{
		ID:              signatureNoticeKey,
		Tone:            tone,
		Message:         message,
		Alert:           tone == theme.ToneError,
		AccessibleLabel: message,
	})
}

// save stores the validated draft. An empty draft removes the signature.
func (e *SignatureEditor) save() {
	if e.status != signatureReady {
		return
	}
	draft := e.draft
	signature, err := domainmail.ParseSignature(draft)
	if err != nil {
		return
	}
	e.status = signatureSaving
	e.notice = signatureNoNotice
	workflow, ctx := e.opts.Workflow, e.ctx
	go func() {
		saveErr := workflow.SaveSignature(ctx, signature)
		e.post(func() {
			e.status = signatureReady
			e.noticeDraft = draft
			if saveErr != nil {
				e.notice = signatureSaveFailed
				return
			}
			e.saved = signature
			e.notice = signatureSaved
			if signature.IsEmpty() {
				e.notice = signatureRemoved
			}
			if e.draft == draft {
				e.draft = signature.Text()
				e.noticeDraft = e.draft
			}
		})
	}()
}
