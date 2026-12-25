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
	signatureHelpText          = "Added when you write, reply or forward, where you can still edit it. Kept only on this device."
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
	// signatureCounterFrom is the length from which the count shows. Far from the
	// limit it would only be noise.
	signatureCounterFrom = 900
	// The counter reads "940 / 1000", and says "940 of 1000 characters" to
	// assistive technology.
	signatureCounterFormat = "%d / %d"
	signatureCounterSpoken = "%d of %d characters"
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

type SignatureEditorOptions struct {
	// Workflow stores the signature in the account's encrypted cache.
	Workflow *appmail.MailWorkflow
	// PostUI runs fn on the UI thread. Background results arrive through it.
	PostUI func(fn func())
}

// SignatureEditor is the Settings card for one account's plain-text signature,
// stored only on an explicit save. Its methods run on the UI thread. rev tells
// the bindings that a plain field changed.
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

func (e *SignatureEditor) loaded() bool { return e.status != signatureLoading }

func (e *SignatureEditor) live(read func() bool) func() bool {
	return func() bool {
		e.rev.Follow()
		return read()
	}
}

func (e *SignatureEditor) changed() bool {
	parsed, err := domainmail.ParseSignature(e.draft.Get())
	return err == nil && parsed.Text() != e.saved.Text()
}

// Build draws the signature as a heading, one help line, the field and a
// footer. The field is the only box, and the footer holds the one status line
// and Save.
func (e *SignatureEditor) Build() {
	p := theme.Of()
	ui.Column().Key("signature").
		Role(ui.RoleGroup).
		Label("Email signature").
		Style(s.Gap(theme.SpaceS)).
		Children(func() {
			ui.Text("Email signature").Style(s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(p.TextMuted))
			ui.Text(signatureHelpText).Style(mutedCaption)
			e.buildField()
			e.buildFooter()
		})
}

func (e *SignatureEditor) buildField() {
	p := theme.Of()
	ui.TextArea(e.draft).
		Placeholder(signatureFieldPlaceholder).Key("signature-input").
		Label("Signature").
		Style(
			s.Height(theme.Length(signatureFieldHeight)),
			s.When(e.live(e.refused), s.BorderColor(p.Danger.Base)),
		).
		Disabled(e.live(func() bool { return e.status != signatureReady && e.status != signatureSaving }))
}

// refused is a draft that cannot be saved, which the field and the counter show
// in red.
func (e *SignatureEditor) refused() bool {
	_, err := domainmail.ParseSignature(e.draft.Get())
	return err != nil
}

func (e *SignatureEditor) buildFooter() {
	ui.Row().Key("footer").
		Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.SpaceM)).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceM), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Show(func() bool { return e.statusLine().Message != "" }, func() {
					components.StatusLine(e.statusLine)
				})
				ui.Show(e.live(e.counterShows), func() {
					ui.Text(e.counter).
						Label(e.spokenCounter).
						Style(mutedCaption, s.NoShrink(true), s.When(e.live(e.refused), s.TextColor(theme.Of().Danger.Base)))
				})
			})
			ui.PrimaryButton("Save").Key("signature-save").
				Label("Save signature").
				Style(s.Height(theme.Length(theme.ControlHeight)), s.Padding(0, theme.Space5), s.FontWeight(s.Semibold)).
				Disabled(e.live(func() bool { return e.status != signatureReady || !e.changed() })).
				OnClick(e.save)
		})
}

func (e *SignatureEditor) counterShows() bool {
	return (e.status == signatureReady || e.status == signatureSaving) && e.length() >= signatureCounterFrom
}

// length counts the characters the signature would have once saved.
func (e *SignatureEditor) length() int {
	draft := e.draft.Get()
	if parsed, err := domainmail.ParseSignature(draft); err == nil {
		draft = parsed.Text()
	}
	return utf8.RuneCountInString(draft)
}

func (e *SignatureEditor) counter() string {
	return fmt.Sprintf(signatureCounterFormat, e.length(), domainmail.MaxSignatureRunes)
}

func (e *SignatureEditor) spokenCounter() string {
	return fmt.Sprintf(signatureCounterSpoken, e.length(), domainmail.MaxSignatureRunes)
}

// statusLine is the one line under the field: the signature loading, saved or
// removed, or the reason it cannot be saved.
func (e *SignatureEditor) statusLine() components.StatusLineSpec {
	e.rev.Follow()
	if e.status == signatureLoading {
		return components.StatusLineSpec{ID: signatureNoticeKey, Tone: theme.ToneInfo, Busy: true, Message: signatureLoadingMessage}
	}
	message, tone := e.noticeText()
	return components.StatusLineSpec{
		ID:      signatureNoticeKey,
		Tone:    tone,
		Message: message,
		Alert:   tone == theme.ToneError,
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
