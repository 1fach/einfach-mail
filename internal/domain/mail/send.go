package mail

import (
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/shared"
)

var ErrSendPhaseTransition = errors.New("the send operation is not in the required phase")

// SendOperationID identifies one send attempt locally. It is not a provider
// idempotency key.
type SendOperationID struct{ uuid shared.UUID }

func NewSendOperationID() SendOperationID {
	return SendOperationID{uuid: shared.NewRandomUUID()}
}

func SendOperationIDFromUUID(uuid shared.UUID) SendOperationID {
	return SendOperationID{uuid: uuid}
}

func (id SendOperationID) UUID() shared.UUID { return id.uuid }

func (id SendOperationID) String() string { return "SendOperationID(" + id.uuid.String() + ")" }

type SendAttempt struct {
	OperationID SendOperationID
	CreatedAt   time.Time
}

// SendTargetKind is the kind of message a pending send produces.
type SendTargetKind int

const (
	SendTargetNewMessage SendTargetKind = iota + 1
	SendTargetReply
	SendTargetReplyAll
	SendTargetForward
	// SendTargetSavedDraft is a draft in the server's Drafts folder, sent in place.
	SendTargetSavedDraft
)

func (k SendTargetKind) String() string {
	switch k {
	case SendTargetNewMessage:
		return "NewMessage"
	case SendTargetReply:
		return "Reply"
	case SendTargetReplyAll:
		return "ReplyAll"
	case SendTargetForward:
		return "Forward"
	case SendTargetSavedDraft:
		return "SavedDraft"
	default:
		return fmt.Sprintf("SendTargetKind(%d)", int(k))
	}
}

// usesDraft reports whether the send creates a provider draft and then sends it.
func (k SendTargetKind) usesDraft() bool {
	return k == SendTargetReplyAll || k == SendTargetForward
}

// SendTarget is what is kept about one unresolved send. It never holds a body.
type SendTarget struct {
	kind       SendTargetKind
	recipients []Recipient
	subject    shared.Option[string]
	source     ReplySource
}

func (t SendTarget) Kind() SendTargetKind { return t.kind }

func (t SendTarget) Recipient() shared.Option[Recipient] {
	if t.kind != SendTargetNewMessage {
		return shared.None[Recipient]()
	}
	return shared.Some(t.recipients[0])
}

// Recipients returns a copy of the recipients this target retains.
//
// Replies retain none because the provider selects them. Reply-alls retain none
// because their recipients are shown to the user and held only in memory. A
// saved draft retains every To, Cc, and Bcc address it was sent to.
func (t SendTarget) Recipients() []Recipient {
	return append([]Recipient{}, t.recipients...)
}

func (t SendTarget) Subject() shared.Option[string] { return t.subject }

func (t SendTarget) ReplySource() shared.Option[ReplySource] {
	if t.kind == SendTargetNewMessage || t.kind == SendTargetSavedDraft {
		return shared.None[ReplySource]()
	}
	return shared.Some(t.source)
}

func (t SendTarget) acceptsRecoveredPhase(phase SendPhase) bool {
	switch phase.kind {
	case PhaseSingleRequestMayHaveDispatched:
		return t.kind == SendTargetNewMessage || t.kind == SendTargetReply
	case PhaseCreateMayHaveDispatched, PhaseDraftReady:
		return t.kind.usesDraft()
	case PhaseSendMayHaveDispatched:
		if t.kind == SendTargetSavedDraft {
			return phase.draftID.Value() != ""
		}
		return t.kind.usesDraft()
	default:
		return false
	}
}

func (t SendTarget) String() string {
	return "SendTarget::" + t.kind.String() + "(" + shared.Redacted + ")"
}

func (t SendTarget) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

type SendPhaseKind int

const (
	PhaseSingleRequestMayHaveDispatched SendPhaseKind = iota + 1
	PhaseCreateMayHaveDispatched
	// PhaseDraftReady means the provider returned a draft ID and the cache
	// committed it.
	PhaseDraftReady
	PhaseSendMayHaveDispatched
)

func (k SendPhaseKind) String() string {
	switch k {
	case PhaseSingleRequestMayHaveDispatched:
		return "SingleRequestMayHaveDispatched"
	case PhaseCreateMayHaveDispatched:
		return "CreateMayHaveDispatched"
	case PhaseDraftReady:
		return "DraftReady"
	case PhaseSendMayHaveDispatched:
		return "SendMayHaveDispatched"
	default:
		return fmt.Sprintf("SendPhaseKind(%d)", int(k))
	}
}

type SendPhase struct {
	kind    SendPhaseKind
	draftID shared.MessageID
}

func SingleRequestMayHaveDispatched() SendPhase {
	return SendPhase{kind: PhaseSingleRequestMayHaveDispatched}
}

func CreateMayHaveDispatched() SendPhase {
	return SendPhase{kind: PhaseCreateMayHaveDispatched}
}

func DraftReady(draftID shared.MessageID) SendPhase {
	return SendPhase{kind: PhaseDraftReady, draftID: draftID}
}

func SendMayHaveDispatched(draftID shared.MessageID) SendPhase {
	return SendPhase{kind: PhaseSendMayHaveDispatched, draftID: draftID}
}

func (p SendPhase) Kind() SendPhaseKind { return p.kind }

func (p SendPhase) DraftID() shared.Option[shared.MessageID] {
	if p.kind == PhaseDraftReady || p.kind == PhaseSendMayHaveDispatched {
		return shared.Some(p.draftID)
	}
	return shared.None[shared.MessageID]()
}

func (p SendPhase) String() string {
	if p.DraftID().IsSome() {
		return "SendPhase::" + p.kind.String() + "(" + shared.Redacted + ")"
	}
	return "SendPhase::" + p.kind.String()
}

func (p SendPhase) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// PendingSend is an unresolved send marker in the account's encrypted cache.
//
// It never holds a body. It is persisted before dispatch and kept until the
// server confirms the outcome, so an uncertain send is never replayed.
type PendingSend struct {
	accountID   shared.AccountID
	operationID SendOperationID
	target      SendTarget
	phase       SendPhase
	createdAt   time.Time
}

func NewPendingNewMessage(
	accountID shared.AccountID,
	attempt SendAttempt,
	recipient Recipient,
	subject Subject,
) PendingSend {
	target := SendTarget{
		kind:       SendTargetNewMessage,
		recipients: []Recipient{recipient},
		subject:    shared.Some(subject.text),
	}
	return newPendingSend(accountID, target, attempt, SingleRequestMayHaveDispatched())
}

func NewPendingReply(source ReplySource, attempt SendAttempt, subject shared.Option[string]) PendingSend {
	target := SendTarget{kind: SendTargetReply, subject: subject, source: source}
	return newPendingSend(source.AccountID(), target, attempt, SingleRequestMayHaveDispatched())
}

func NewPendingReplyAll(source ReplySource, attempt SendAttempt, subject shared.Option[string]) PendingSend {
	target := SendTarget{kind: SendTargetReplyAll, subject: subject, source: source}
	return newPendingSend(source.AccountID(), target, attempt, CreateMayHaveDispatched())
}

func NewPendingForward(
	source ReplySource,
	recipients Recipients,
	attempt SendAttempt,
	subject shared.Option[string],
) PendingSend {
	target := SendTarget{
		kind:       SendTargetForward,
		recipients: recipients.List(),
		subject:    subject,
		source:     source,
	}
	return newPendingSend(source.AccountID(), target, attempt, CreateMayHaveDispatched())
}

// NewPendingSavedDraft starts in the send-may-have-dispatched phase, because the
// send is the only request. It returns ErrEmptyRecipients for no recipients and
// shared.ErrEmptyIdentifier for a zero draftID.
func NewPendingSavedDraft(
	accountID shared.AccountID,
	draftID shared.MessageID,
	attempt SendAttempt,
	recipients []Recipient,
	subject shared.Option[string],
) (PendingSend, error) {
	if len(recipients) == 0 {
		return PendingSend{}, ErrEmptyRecipients
	}
	if draftID.Value() == "" {
		return PendingSend{}, shared.ErrEmptyIdentifier
	}
	target := SendTarget{
		kind:       SendTargetSavedDraft,
		recipients: append([]Recipient{}, recipients...),
		subject:    subject,
	}
	return newPendingSend(accountID, target, attempt, SendMayHaveDispatched(draftID)), nil
}

func newPendingSend(
	accountID shared.AccountID,
	target SendTarget,
	attempt SendAttempt,
	phase SendPhase,
) PendingSend {
	return PendingSend{
		accountID:   accountID,
		operationID: attempt.OperationID,
		target:      target,
		phase:       phase,
		createdAt:   attempt.CreatedAt.UTC(),
	}
}

func (p PendingSend) Phase() SendPhase { return p.phase }

// WithCreatedDraft records the draft ID of a create response. It returns
// ErrSendPhaseTransition unless a reply-all or forward is in the create phase.
func (p PendingSend) WithCreatedDraft(draftID shared.MessageID) (PendingSend, error) {
	if !p.target.kind.usesDraft() || p.phase.kind != PhaseCreateMayHaveDispatched {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(DraftReady(draftID)), nil
}

// BeforeDraftSend returns the marker to persist immediately before a draft's
// send request. It returns ErrSendPhaseTransition unless a reply-all or forward
// is draft-ready.
func (p PendingSend) BeforeDraftSend() (PendingSend, error) {
	if !p.target.kind.usesDraft() || p.phase.kind != PhaseDraftReady {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(SendMayHaveDispatched(p.phase.draftID)), nil
}

// AfterRejectedDraftSend returns the draft-ready marker, only for a draft send
// the provider explicitly rejected. It returns ErrSendPhaseTransition unless a
// reply-all or forward is in the draft send phase.
func (p PendingSend) AfterRejectedDraftSend() (PendingSend, error) {
	if !p.target.kind.usesDraft() || p.phase.kind != PhaseSendMayHaveDispatched {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(DraftReady(p.phase.draftID)), nil
}

// WithRecoveredPhase restores a phase decoded from the encrypted cache.
//
// New messages and replies accept only the single-request phase, reply-alls and
// forwards only the draft phases, and a saved draft only the send phase. Other
// combinations return ErrSendPhaseTransition.
func (p PendingSend) WithRecoveredPhase(phase SendPhase) (PendingSend, error) {
	if !p.target.acceptsRecoveredPhase(phase) {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(phase), nil
}

func (p PendingSend) withPhase(phase SendPhase) PendingSend {
	p.phase = phase
	return p
}

func (p PendingSend) AccountID() shared.AccountID { return p.accountID }

func (p PendingSend) OperationID() SendOperationID { return p.operationID }

func (p PendingSend) Target() SendTarget { return p.target }

func (p PendingSend) CreatedAt() time.Time { return p.createdAt }

func (p PendingSend) String() string {
	return fmt.Sprintf(
		"PendingSend{account_id: %v, operation_id: %v, target: %v, phase: %v, created_at: %s}",
		p.accountID,
		p.operationID,
		p.target,
		p.phase,
		p.createdAt.Format(time.RFC3339Nano),
	)
}

func (p PendingSend) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
