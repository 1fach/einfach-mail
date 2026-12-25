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
// session when it knows it and otherwise from one ResolveNames call. A call
// spends the budget whether it succeeds or fails. Once the budget is spent or
// the window has ended it returns false without a call, because a request that
// starts on an ended context still reaches the transport, where it can close
// an authenticated connection. A call that outlives the window fails with the
// window's context.
func (l *recipientLookups) smtpAddress(ex string) (string, bool) {
	if smtp, cached := l.session.cachedEXAddress(ex); cached {
		return smtp, smtp != ""
	}
	if l.remaining == 0 || l.ctx.Err() != nil {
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

// address returns the address of mailbox for the domain to accept or reject.
// A raw address counts only for routing type SMTP or none, and not when it
// starts like a legacy Exchange name. A legacy Exchange address goes through
// the lookup. Every other routing type gives no address, so the entry keeps its
// name. An address that cannot be learned is never replaced by what the server
// sent.
func (l *recipientLookups) address(mailbox wire.Mailbox) string {
	switch strings.ToUpper(strings.TrimSpace(mailbox.RoutingType)) {
	case "", "SMTP":
		address := wire.StripSMTPPrefix(mailbox.EmailAddress)
		if looksLikeLegacyName(address) {
			return ""
		}
		return address
	case "EX":
		raw := strings.TrimSpace(mailbox.EmailAddress)
		if raw == "" {
			return ""
		}
		smtp, _ := l.smtpAddress(raw)
		return smtp
	default:
		return ""
	}
}

// looksLikeLegacyName reports an Exchange distinguished name, "/o=Org/ou=...".
func looksLikeLegacyName(address string) bool {
	return len(address) >= 3 && strings.EqualFold(address[:3], "/o=")
}
