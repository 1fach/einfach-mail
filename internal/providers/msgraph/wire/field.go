// Package wire defines Microsoft Graph v1.0 JSON request/response payloads,
// sparse-field decoders, pagination traversal, and boundary mappers into internal/domain.
package wire

import (
	"bytes"
	"encoding/json"
	"errors"

	"einfach-mail/internal/domain/account"
)

// FieldState distinguishes an omitted JSON property, an explicit JSON null, and a present value.
type FieldState uint8

const (
	// FieldMissing means the JSON key was absent from the payload.
	FieldMissing FieldState = iota
	// FieldNull means the JSON key was present with an explicit null value.
	FieldNull
	// FieldValue means the JSON key was present with a decoded non-null value.
	FieldValue
)

// Field decodes a sparse Graph JSON property while preserving missing vs explicit null semantics.
type Field[T any] struct {
	State FieldState
	Value T
}

// UnmarshalJSON implements json.Unmarshaler to separate explicit JSON null from omitted keys.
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

// IsMissing reports whether the field was omitted from the JSON object.
func (f Field[T]) IsMissing() bool {
	return f.State == FieldMissing
}

// IsNull reports whether the field was explicitly set to JSON null.
func (f Field[T]) IsNull() bool {
	return f.State == FieldNull
}

// Get returns the decoded value and true when the field was present and non-null.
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

// UnmarshalJSON requires @removed (when non-null) to be a JSON object.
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

// GraphMailActions returns the exact MailAction set advertised for Microsoft Graph accounts.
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

// GraphAccountCapabilities returns the capability set for a connected Microsoft Graph profile.
func GraphAccountCapabilities() account.Capabilities {
	return account.NewCapabilities(
		account.NewMailCapabilities(GraphMailActions()...),
		account.FullCalendarCapabilities(),
	).WithWritePermissionReview()
}
