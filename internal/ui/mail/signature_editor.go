package mail

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"unicode/utf8"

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
func (e *SignatureEditor) Build(c *ui.Context) {
	parsed, parseErr := domainmail.ParseSignature(e.draft)
	editable := e.status == signatureReady || e.status == signatureSaving
	dirty := parseErr == nil && parsed.Text() != e.saved.Text()
	pad := func(build func()) func() {
		return func() { ui.Column(c.Key("body")).Padding(theme.SpaceM, theme.SpaceL).Gap(theme.SpaceS).Children(build) }
	}
	components.InsetGroup(c, components.InsetGroupSpec{
		ID:    "signature",
		Label: "Email signature",
		Rows: []components.InsetRow{
			{ID: "header", Build: func() {
				components.PreferenceRow(c, components.PreferenceRowSpec{
					ID:          "row",
					Title:       "Email signature",
					Description: signatureHelpText,
				})
			}},
			{ID: "field", Build: pad(func() { e.buildField(c, editable) })},
			{ID: "status", Build: pad(func() { e.buildStatus(c, parsed, parseErr) })},
			{ID: "save", Build: pad(func() {
				ui.PrimaryButton(c.Key("signature-save"), "Save signature").
					Disabled(e.status != signatureReady || !dirty).
					OnClick(e.save)
			})},
		},
	})
}

func (e *SignatureEditor) buildField(c *ui.Context, editable bool) {
	ui.Field(c, "Signature", func() {
		ui.TextArea(c.Key("signature-input"), &e.draft).
			Placeholder(signatureFieldPlaceholder).
			Label("Signature").
			Height(signatureFieldHeight).
			Disabled(!editable)
	})
}

func (e *SignatureEditor) buildStatus(c *ui.Context, parsed domainmail.Signature, parseErr error) {
	p := theme.Of(c)
	count := utf8.RuneCountInString(e.draft)
	if parseErr == nil {
		count = utf8.RuneCountInString(parsed.Text())
	}
	switch {
	case e.status == signatureLoading:
		ui.Text(c, signatureLoadingMessage).FontSize(theme.Caption(c)).TextColor(p.TextMuted)
		return
	case e.status == signatureLoadFailed:
		e.buildNotice(c, signatureLoadFailedMessage, theme.ToneError)
		return
	}
	ui.Text(c, fmt.Sprintf(signatureCounterFormat, count, domainmail.MaxSignatureRunes)).
		FontSize(theme.Caption(c)).
		TextColor(p.TextMuted)
	switch {
	case errors.Is(parseErr, domainmail.ErrSignatureTooLong):
		e.buildNotice(c, signatureTooLongMessage, theme.ToneError)
	case parseErr != nil:
		e.buildNotice(c, signatureInvalidMessage, theme.ToneError)
	case e.notice != signatureNoNotice && e.noticeDraft == e.draft:
		switch e.notice {
		case signatureSaved:
			e.buildNotice(c, signatureSavedMessage, theme.ToneSuccess)
		case signatureRemoved:
			e.buildNotice(c, signatureRemovedMessage, theme.ToneSuccess)
		case signatureSaveFailed:
			e.buildNotice(c, signatureSaveFailedMessage, theme.ToneError)
		}
	}
}

func (e *SignatureEditor) buildNotice(c *ui.Context, message string, tone theme.Tone) {
	components.InfoBar(c, components.InfoBarSpec{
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
