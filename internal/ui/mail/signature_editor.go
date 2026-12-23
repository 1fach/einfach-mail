package mail

import (
	"context"
	"errors"
	"fmt"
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
// Its methods run on the UI thread. rev tells the bindings that a plain field
// changed; draft is what the field edits.
type SignatureEditor struct {
	opts   SignatureEditorOptions
	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool

	status signatureStatus
	saved  domainmail.Signature
	draft  *ui.Signal[string]
	rev    components.Revision

	notice      signatureNotice
	noticeDraft string
}

// NewSignatureEditor returns an editor and starts reading the saved signature.
func NewSignatureEditor(opts SignatureEditorOptions) *SignatureEditor {
	ctx, cancel := context.WithCancel(context.Background())
	e := &SignatureEditor{opts: opts, ctx: ctx, cancel: cancel, draft: ui.NewSignal("")}
	workflow := opts.Workflow
	go func() {
		signature, err := workflow.LoadSignature(ctx)
		e.post(func() {
			if err != nil {
				e.status = signatureLoadFailed
				return
			}
			e.saved, e.status = signature, signatureReady
			e.draft.Set(signature.Text())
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
		e.rev.Bump()
	})
}

// loaded reports whether the saved signature finished loading, or failed to.
func (e *SignatureEditor) loaded() bool { return e.status != signatureLoading }

// live makes read a function for a binding, which follows the editor.
func (e *SignatureEditor) live(read func() bool) func() bool {
	return func() bool {
		e.rev.Follow()
		return read()
	}
}

// changed reports whether the draft is a valid signature other than the saved one.
func (e *SignatureEditor) changed() bool {
	parsed, err := domainmail.ParseSignature(e.draft.Get())
	return err == nil && parsed.Text() != e.saved.Text()
}

// Build renders the signature card.
func (e *SignatureEditor) Build() {
	pad := func(build func()) func() {
		return func() {
			ui.Column().Key("body").Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceS)).Children(build)
		}
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "signature",
		Label: "Email signature",
		Rows: components.Fixed([]components.InsetRow{
			{ID: "header", Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:          "row",
					Title:       "Email signature",
					Description: components.Fixed(signatureHelpText),
				})
			}},
			{ID: "field", Build: pad(e.buildField)},
			{ID: "status", Build: pad(e.buildStatus)},
			{ID: "save", Build: pad(func() {
				ui.PrimaryButton("Save signature").Key("signature-save").
					Disabled(e.live(func() bool { return e.status != signatureReady || !e.changed() })).
					OnClick(e.save)
			})},
		}),
	})
}

func (e *SignatureEditor) buildField() {
	ui.Field("Signature", func() {
		ui.TextArea(e.draft).
			Placeholder(signatureFieldPlaceholder).Key("signature-input").
			Label("Signature").
			Style(s.Height(signatureFieldHeight)).
			Disabled(e.live(func() bool { return e.status != signatureReady && e.status != signatureSaving }))
	})
}

func (e *SignatureEditor) buildStatus() {
	ui.Show(e.live(func() bool { return e.status == signatureLoading }), func() {
		ui.Text(signatureLoadingMessage).Style(mutedCaption)
	})
	ui.Show(e.live(func() bool { return e.status == signatureReady || e.status == signatureSaving }), func() {
		ui.Text(e.counter).Style(mutedCaption)
	})
	ui.Show(func() bool { return e.noticeBar().Message != "" }, func() {
		components.InfoBar(e.noticeBar)
	})
}

// counter says how much of the longest signature the draft takes.
func (e *SignatureEditor) counter() string {
	draft := e.draft.Get()
	if parsed, err := domainmail.ParseSignature(draft); err == nil {
		draft = parsed.Text()
	}
	return fmt.Sprintf(signatureCounterFormat, utf8.RuneCountInString(draft), domainmail.MaxSignatureRunes)
}

// noticeBar is the bar under the field, which has no message when there is
// nothing to say.
func (e *SignatureEditor) noticeBar() components.InfoBarSpec {
	e.rev.Follow()
	message, tone := e.noticeText()
	return components.InfoBarSpec{
		ID:              signatureNoticeKey,
		Tone:            tone,
		Message:         message,
		Alert:           tone == theme.ToneError,
		AccessibleLabel: message,
	}
}

func (e *SignatureEditor) noticeText() (string, theme.Tone) {
	draft := e.draft.Get()
	_, err := domainmail.ParseSignature(draft)
	switch {
	case e.status == signatureLoading:
		return "", theme.ToneInfo
	case e.status == signatureLoadFailed:
		return signatureLoadFailedMessage, theme.ToneError
	case errors.Is(err, domainmail.ErrSignatureTooLong):
		return signatureTooLongMessage, theme.ToneError
	case err != nil:
		return signatureInvalidMessage, theme.ToneError
	case e.noticeDraft != draft:
		return "", theme.ToneInfo
	}
	switch e.notice {
	case signatureSaved:
		return signatureSavedMessage, theme.ToneSuccess
	case signatureRemoved:
		return signatureRemovedMessage, theme.ToneSuccess
	case signatureSaveFailed:
		return signatureSaveFailedMessage, theme.ToneError
	default:
		return "", theme.ToneInfo
	}
}

// save stores the validated draft. An empty draft removes the signature.
func (e *SignatureEditor) save() {
	if e.status != signatureReady {
		return
	}
	draft := e.draft.Peek()
	signature, err := domainmail.ParseSignature(draft)
	if err != nil {
		return
	}
	e.status = signatureSaving
	e.notice = signatureNoNotice
	e.rev.Bump()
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
			if e.draft.Peek() == draft {
				e.noticeDraft = signature.Text()
				e.draft.Set(e.noticeDraft)
			}
		})
	}()
}
