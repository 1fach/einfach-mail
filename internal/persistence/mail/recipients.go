package mail

import (
	"encoding/json"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// recipientsDocument is the JSON a message row keeps in recipients_json next to
// its body. A name is already sanitized and an address already parsed, so the
// decoder accepts only text that encoding the decoded value reproduces.
type recipientsDocument struct {
	To       []addresseeDocument `json:"to"`
	Cc       []addresseeDocument `json:"cc"`
	Bcc      []addresseeDocument `json:"bcc"`
	Unlisted int                 `json:"unlisted"`
}

type addresseeDocument struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

func marshalRecipients(recipients domainmail.MessageRecipients) (string, error) {
	encoded, err := json.Marshal(recipientsDocument{
		To:       addresseeDocuments(recipients.To()),
		Cc:       addresseeDocuments(recipients.Cc()),
		Bcc:      addresseeDocuments(recipients.Bcc()),
		Unlisted: recipients.Unlisted(),
	})
	if err != nil {
		return "", appshared.ErrCacheInvalidData
	}
	return string(encoded), nil
}

func addresseeDocuments(addressees []domainmail.Addressee) []addresseeDocument {
	documents := make([]addresseeDocument, 0, len(addressees))
	for _, addressee := range addressees {
		document := addresseeDocument{Name: addressee.Name()}
		if address, ok := addressee.Address().Get(); ok {
			document.Address = address.Value()
		}
		documents = append(documents, document)
	}
	return documents
}

// decodeRecipients accepts only the text marshalRecipients produces. Unknown
// keys, trailing data, an entry list over the cap, an entry the domain would
// not keep and any other text that does not round trip report false.
func decodeRecipients(encoded string) (domainmail.MessageRecipients, bool) {
	var document recipientsDocument
	if err := json.Unmarshal([]byte(encoded), &document); err != nil {
		return domainmail.MessageRecipients{}, false
	}
	recipients, err := domainmail.RestoreMessageRecipients(
		recipientEntries(document.To),
		recipientEntries(document.Cc),
		recipientEntries(document.Bcc),
		document.Unlisted,
	)
	if err != nil {
		return domainmail.MessageRecipients{}, false
	}
	canonical, err := marshalRecipients(recipients)
	return recipients, err == nil && canonical == encoded
}

func recipientEntries(documents []addresseeDocument) []domainmail.RecipientEntry {
	entries := make([]domainmail.RecipientEntry, 0, len(documents))
	for _, document := range documents {
		entries = append(entries, domainmail.RecipientEntry{Name: document.Name, Address: document.Address})
	}
	return entries
}

// decodeMessageContent returns None when the row holds no usable content. The
// recipients are only a cache of what the server holds, and a later change to
// the sanitizer, the address parser or the encoder must not strand a message.
// So a body whose recipients are missing or do not decode counts as never
// opened: the next online open fetches both and replaces them. The body alone
// is never returned. A body type that does not decode, or recipients stored
// without a body, are appshared.ErrCacheInvalidData.
func decodeMessageContent(stored storedContent) (domainshared.Option[domainmail.MessageContent], error) {
	none := domainshared.None[domainmail.MessageContent]()
	body, err := decodeMessageBody(stored.bodyType, stored.bodyContent)
	if err != nil {
		return none, err
	}
	storedBody, hasBody := body.Get()
	if !hasBody {
		if stored.recipientsJSON.Valid {
			return none, appshared.ErrCacheInvalidData
		}
		return none, nil
	}
	if !stored.recipientsJSON.Valid {
		return none, nil
	}
	recipients, ok := decodeRecipients(stored.recipientsJSON.String)
	if !ok {
		return none, nil
	}
	return domainshared.Some(domainmail.NewMessageContent(storedBody, recipients)), nil
}
