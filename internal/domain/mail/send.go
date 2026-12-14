package mail

import (
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/shared"
)

// ErrSendPhaseTransition reports a phase change the operation's target or current phase forbids.
var ErrSendPhaseTransition = errors.New("the send operation is not in the required phase")

// SendOperationID is a local identifier for one send attempt. It is not a
// provider idempotency key.
type SendOperationID struct{ uuid shared.UUID }

// NewSendOperationID creates a random identifier for one local send attempt.
func NewSendOperationID() SendOperationID {
	return SendOperationID{uuid: shared.NewRandomUUID()}
}

// SendOperationIDFromUUID restores an identifier validated by the persistence boundary.
func SendOperationIDFromUUID(uuid shared.UUID) SendOperationID {
	return SendOperationID{uuid: uuid}
}

// UUID returns the UUID used by the local cache.
func (id SendOperationID) UUID() shared.UUID { return id.uuid }

func (id SendOperationID) String() string { return "SendOperationID(" + id.uuid.String() + ")" }

// SendAttempt identifies one local send attempt and when the app staged it.
type SendAttempt struct {
	OperationID SendOperationID
	CreatedAt   time.Time
}

// SendTargetKind is the kind of message a pending send produces.
type SendTargetKind int

const (
	// SendTargetNewMessage is a new message addressed to one recipient.
	SendTargetNewMessage SendTargetKind = iota + 1
	// SendTargetReply is a reply tied to its original cached message.
	SendTargetReply
	// SendTargetReplyAll is a reply-all tied to its original cached message.
	SendTargetReplyAll
	// SendTargetForward is a forward tied to its original cached message.
	SendTargetForward
	// SendTargetSavedDraft is a draft that already exists in the server's
	// Drafts folder and is sent in place.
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

// usesDraft reports whether the target sends through a provider draft:
// create the draft, then send it.
func (k SendTargetKind) usesDraft() bool {
	return k == SendTargetReplyAll || k == SendTargetForward
}

// SendTarget holds the body-free target details retained for one unresolved send.
type SendTarget struct {
	kind       SendTargetKind
	recipients []Recipient
	subject    shared.Option[string]
	source     ReplySource
}

// Kind returns the kind of message this target produces.
func (t SendTarget) Kind() SendTargetKind { return t.kind }

// Recipient returns the new-message recipient. Replies and forwards have none.
func (t SendTarget) Recipient() shared.Option[Recipient] {
	if t.kind != SendTargetNewMessage {
		return shared.None[Recipient]()
	}
	return shared.Some(t.recipients[0])
}

// Recipients returns a copy of every validated recipient this target retains.
//
// Replies retain none because the provider selects them. Reply-alls retain
// none because their recipients are shown to the user and held only in memory.
// A saved draft retains every To, Cc and Bcc address it was sent to.
func (t SendTarget) Recipients() []Recipient {
	return append([]Recipient{}, t.recipients...)
}

// Subject returns the retained subject, when one is available.
func (t SendTarget) Subject() shared.Option[string] { return t.subject }

// ReplySource returns the source message of a reply, reply-all, or forward.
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

// Format prints the redacted form for every verb.
func (t SendTarget) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// SendPhaseKind is the persisted point reached by one send-like operation.
type SendPhaseKind int

const (
	// PhaseSingleRequestMayHaveDispatched means the single request may have reached the provider.
	PhaseSingleRequestMayHaveDispatched SendPhaseKind = iota + 1
	// PhaseCreateMayHaveDispatched means a draft creation request may have reached the provider.
	PhaseCreateMayHaveDispatched
	// PhaseDraftReady means the provider returned a draft ID and the cache committed it.
	PhaseDraftReady
	// PhaseSendMayHaveDispatched means the draft send request may have reached the provider.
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

// SendPhase is the persisted point reached by one send-like operation, with
// the provider draft ID once one is known.
type SendPhase struct {
	kind    SendPhaseKind
	draftID shared.MessageID
}

// SingleRequestMayHaveDispatched returns the phase of a single send or reply request.
func SingleRequestMayHaveDispatched() SendPhase {
	return SendPhase{kind: PhaseSingleRequestMayHaveDispatched}
}

// CreateMayHaveDispatched returns the phase of a draft creation request.
func CreateMayHaveDispatched() SendPhase {
	return SendPhase{kind: PhaseCreateMayHaveDispatched}
}

// DraftReady returns the phase after the cache committed the provider's draft ID.
func DraftReady(draftID shared.MessageID) SendPhase {
	return SendPhase{kind: PhaseDraftReady, draftID: draftID}
}

// SendMayHaveDispatched returns the phase of a known draft's send request.
func SendMayHaveDispatched(draftID shared.MessageID) SendPhase {
	return SendPhase{kind: PhaseSendMayHaveDispatched, draftID: draftID}
}

// Kind returns the point the operation reached.
func (p SendPhase) Kind() SendPhaseKind { return p.kind }

// DraftID returns the provider draft ID once the phase has one.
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

// Format prints the redacted form for every verb.
func (p SendPhase) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// PendingSend is an unresolved send marker kept in the account's encrypted cache.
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

// NewPendingNewMessage creates body-free metadata for a new-message send.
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

// NewPendingReply creates body-free metadata for a reply send, scoped to the source's account.
func NewPendingReply(source ReplySource, attempt SendAttempt, subject shared.Option[string]) PendingSend {
	target := SendTarget{kind: SendTargetReply, subject: subject, source: source}
	return newPendingSend(source.AccountID(), target, attempt, SingleRequestMayHaveDispatched())
}

// NewPendingReplyAll creates body-free metadata for a reply-all draft workflow,
// scoped to the source's account.
func NewPendingReplyAll(source ReplySource, attempt SendAttempt, subject shared.Option[string]) PendingSend {
	target := SendTarget{kind: SendTargetReplyAll, subject: subject, source: source}
	return newPendingSend(source.AccountID(), target, attempt, CreateMayHaveDispatched())
}

// NewPendingForward creates body-free metadata for a forward draft workflow,
// scoped to the source's account.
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

// NewPendingSavedDraft creates body-free metadata for sending a draft that
// already exists in the server's Drafts folder.
//
// The send request is the only request, so the marker starts in the
// send-may-have-dispatched phase and holds the draft ID. It returns
// ErrEmptyRecipients when recipients is empty and shared.ErrEmptyIdentifier
// when draftID is the zero value.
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

// Phase returns the persisted phase of this send-like operation.
func (p PendingSend) Phase() SendPhase { return p.phase }

// WithCreatedDraft returns the marker with a known draft ID after a create response.
//
// It returns ErrSendPhaseTransition unless a reply-all or forward marker is in
// the create phase.
func (p PendingSend) WithCreatedDraft(draftID shared.MessageID) (PendingSend, error) {
	if !p.target.kind.usesDraft() || p.phase.kind != PhaseCreateMayHaveDispatched {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(DraftReady(draftID)), nil
}

// BeforeDraftSend returns the marker to persist immediately before a known
// draft's send request.
//
// It returns ErrSendPhaseTransition unless a reply-all or forward marker is draft-ready.
func (p PendingSend) BeforeDraftSend() (PendingSend, error) {
	if !p.target.kind.usesDraft() || p.phase.kind != PhaseDraftReady {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(SendMayHaveDispatched(p.phase.draftID)), nil
}

// AfterRejectedDraftSend returns the draft-ready marker after the provider
// explicitly rejected the draft send.
//
// It returns ErrSendPhaseTransition unless a reply-all or forward marker is in
// the draft send phase.
func (p PendingSend) AfterRejectedDraftSend() (PendingSend, error) {
	if !p.target.kind.usesDraft() || p.phase.kind != PhaseSendMayHaveDispatched {
		return PendingSend{}, ErrSendPhaseTransition
	}
	return p.withPhase(DraftReady(p.phase.draftID)), nil
}

// WithRecoveredPhase restores a phase decoded from the encrypted cache.
//
// New messages and replies accept only the single-request phase; reply-alls
// and forwards accept only the draft phases; a saved draft accepts only the
// send phase. Any other combination returns
// ErrSendPhaseTransition.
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

// AccountID returns the account that owns this operation.
func (p PendingSend) AccountID() shared.AccountID { return p.accountID }

// OperationID returns the local identifier of this operation.
func (p PendingSend) OperationID() SendOperationID { return p.operationID }

// Target returns the target details kept for reconciliation.
func (p PendingSend) Target() SendTarget { return p.target }

// CreatedAt returns when the app staged this operation, in UTC.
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

// Format prints the redacted form for every verb.
func (p PendingSend) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
