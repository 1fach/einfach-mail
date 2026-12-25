package provider

import (
	"context"
	"time"

	domainmail "einfach-mail/internal/domain/mail"
)

// RememberedChangeKey returns the ChangeKey the active session remembers for
// an item, or "" when it remembers none.
func (p *Provider) RememberedChangeKey(itemID string) string {
	p.mu.RLock()
	session := p.active
	p.mu.RUnlock()
	if session == nil {
		return ""
	}
	return session.itemChangeKey(itemID)
}

func BuildMultipartMixedMIMEForTest(from, subject, inReplyTo, body string, attachments []domainmail.OutgoingAttachment) []byte {
	return buildComposeMIME(mimeComposeParams{
		From:      from,
		To:        []string{"bob@example.test"},
		Subject:   subject,
		InReplyTo: inReplyTo,
		Body:      body,
	}, attachments)
}

func BuildHTMLComposeMIMEForTest(from, subject, plain, htmlFragment string, isHTML bool, attachments []domainmail.OutgoingAttachment) []byte {
	return buildComposeMIME(mimeComposeParams{
		From:     from,
		To:       []string{"bob@example.test"},
		Subject:  subject,
		Body:     plain,
		HTMLBody: htmlFragment,
		IsHTML:   isHTML,
	}, attachments)
}

func MapSendResponseErrorForTest(err error) error { return mapSendResponseError(err) }

// EndRecipientLookupsWith replaces the window that ends the legacy address
// lookups of one opened message. It must be set before the provider is used.
func (p *Provider) EndRecipientLookupsWith(window func(context.Context) (context.Context, context.CancelFunc)) {
	p.lookupWindow = window
}

// RecipientLookupWindowLeft reports how long the default window leaves the
// legacy address lookups of one opened message, or -1 when it has no deadline.
func (p *Provider) RecipientLookupWindowLeft(ctx context.Context) time.Duration {
	window, stop := p.recipientLookupContext(ctx)
	defer stop()
	deadline, ok := window.Deadline()
	if !ok {
		return -1
	}
	return time.Until(deadline)
}
