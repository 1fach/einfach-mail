package provider

import domainmail "einfach-mail/internal/domain/mail"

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

// BuildMultipartMixedMIMEForTest exposes the multipart/mixed builder so tests can
// inspect headers and base64 framing without a synthetic server.
func BuildMultipartMixedMIMEForTest(from, subject, inReplyTo, body string, attachments []domainmail.OutgoingAttachment) []byte {
	return buildComposeMIME(mimeComposeParams{
		From:      from,
		To:        []string{"bob@example.test"},
		Subject:   subject,
		InReplyTo: inReplyTo,
		Body:      body,
	}, attachments)
}

// BuildHTMLComposeMIMEForTest exposes the HTML MIME builder so tests can parse
// the multipart structure without a synthetic server.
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

// MapSendResponseErrorForTest exposes the message-level send error mapper.
func MapSendResponseErrorForTest(err error) error { return mapSendResponseError(err) }
