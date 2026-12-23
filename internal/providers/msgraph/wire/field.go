// Package wire defines Microsoft Graph v1.0 JSON request/response payloads,
// sparse-field decoders, pagination traversal, and boundary mappers into internal/domain.
package wire

import (
	"bytes"
	"encoding/json"
	"errors"

	"einfach-mail/internal/domain/account"
)

type FieldState uint8

const (
	FieldMissing FieldState = iota
	FieldNull
	FieldValue
)

// Field decodes a sparse Graph JSON property while preserving missing vs explicit null semantics.
type Field[T any] struct {
	State FieldState
	Value T
}

func (f *Field[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		var zero T
		f.State = FieldNull
		f.Value = zero
		return nil
	}
	var decoded T
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return err
	}
	f.State = FieldValue
	f.Value = decoded
	return nil
}

func (f Field[T]) IsMissing() bool {
	return f.State == FieldMissing
}

func (f Field[T]) IsNull() bool {
	return f.State == FieldNull
}

func (f Field[T]) Get() (T, bool) {
	if f.State != FieldValue {
		var zero T
		return zero, false
	}
	return f.Value, true
}

// Removed represents Graph's @removed delta marker object (e.g., {"reason":"deleted"} or {}).
type Removed struct {
	Reason *string `json:"reason"`
}

func (r *Removed) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("graph @removed marker must be a JSON object")
	}
	type removedAlias Removed
	var decoded removedAlias
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return err
	}
	*r = Removed(decoded)
	return nil
}

func GraphMailActions() []account.MailAction {
	return []account.MailAction{
		account.MailActionSetReadState,
		account.MailActionSetFollowUpFlagStatus,
		account.MailActionSend,
		account.MailActionReply,
		account.MailActionReplyAll,
		account.MailActionForward,
		account.MailActionMove,
		account.MailActionDelete,
		account.MailActionSetJunkStatus,
		account.MailActionCopy,
		account.MailActionMarkFolderRead,
		account.MailActionCreateFolder,
		account.MailActionRenameFolder,
		account.MailActionMoveFolder,
		account.MailActionDeleteFolder,
		account.MailActionEmptyFolder,
		account.MailActionSearchServer,
		account.MailActionPermanentDelete,
		account.MailActionEmptyDeletedItems,
		account.MailActionSetInferenceClassification,
		account.MailActionSetCategories,
		account.MailActionSendFromAlias,
		account.MailActionReadContacts,
		account.MailActionSaveDraft,
		account.MailActionSendAttachments,
		account.MailActionSendHTML,
	}
}

func GraphAccountCapabilities() account.Capabilities {
	return account.NewCapabilities(
		account.NewMailCapabilities(GraphMailActions()...),
		account.FullCalendarCapabilities(),
	).WithWritePermissionReview()
}
