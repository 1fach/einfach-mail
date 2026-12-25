package provider

import (
	"context"
	"strings"
	"time"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/providers/ews/wire"
)

const (
	// maxNewRecipientLookups bounds the ResolveNames calls one opened message
	// may make. An address the session already knows costs none.
	maxNewRecipientLookups = 5
	// recipientLookupWindow bounds the time all of those calls may take. It
	// runs from the moment the recipients are mapped, after the body is read.
	recipientLookupWindow = time.Second
)

// recipientLookupContext returns the context that ends the lookups of one
// opened message. Tests replace the window to end it without waiting.
func (p *Provider) recipientLookupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if p.lookupWindow != nil {
		return p.lookupWindow(ctx)
	}
	return context.WithTimeout(ctx, recipientLookupWindow)
}

// recipientLookups spends the lookup budget of one opened message.
type recipientLookups struct {
	provider  *Provider
	session   *accountSession
	ctx       context.Context
	remaining int
}

// smtpAddress returns the SMTP address of a legacy Exchange address, from the
// session when it knows it and otherwise from one ResolveNames call. When the
// budget is spent it returns false without calling the server, and a call that
// outlives the window fails with the window's context.
func (l *recipientLookups) smtpAddress(ex string) (string, bool) {
	if smtp, cached := l.session.cachedEXAddress(ex); cached {
		return smtp, smtp != ""
	}
	if l.remaining == 0 {
		return "", false
	}
	l.remaining--
	return l.provider.resolveEXAddress(l.ctx, l.session, ex)
}

// mapRecipients reads the To, Cc and Bcc recipients of an item. It never fails:
// an entry whose address cannot be learned keeps its name, and the domain
// counts an entry that has neither.
func (p *Provider) mapRecipients(ctx context.Context, session *accountSession, it wire.Item) domainmail.MessageRecipients {
	lookupCtx, stop := p.recipientLookupContext(ctx)
	defer stop()
	lookups := &recipientLookups{provider: p, session: session, ctx: lookupCtx, remaining: maxNewRecipientLookups}
	return domainmail.NewMessageRecipients(
		lookups.entries(it.ToRecipients),
		lookups.entries(it.CcRecipients),
		lookups.entries(it.BccRecipients),
	)
}

func (l *recipientLookups) entries(mailboxes []wire.Mailbox) []domainmail.RecipientEntry {
	entries := make([]domainmail.RecipientEntry, len(mailboxes))
	for i, mailbox := range mailboxes {
		entries[i] = domainmail.RecipientEntry{Name: mailbox.Name, Address: l.address(mailbox)}
	}
	return entries
}

// address returns the SMTP address of mailbox, or what the server sent when it
// is not a legacy Exchange address, for the domain to accept or reject. A
// legacy address that cannot be resolved gives none, so it is never shown.
func (l *recipientLookups) address(mailbox wire.Mailbox) string {
	if smtp, ok := mailbox.SMTPAddress(); ok {
		return smtp
	}
	raw := strings.TrimSpace(mailbox.EmailAddress)
	if !strings.EqualFold(strings.TrimSpace(mailbox.RoutingType), "EX") {
		return raw
	}
	if raw == "" {
		return ""
	}
	smtp, _ := l.smtpAddress(raw)
	return smtp
}
