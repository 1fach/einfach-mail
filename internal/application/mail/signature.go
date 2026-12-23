package mail

import (
	"context"

	domainmail "einfach-mail/internal/domain/mail"
)

// LoadSignature returns the account's signature, empty when none is saved.
func (w *MailWorkflow) LoadSignature(ctx context.Context) (domainmail.Signature, error) {
	return w.cache.LoadSignature(ctx, w.accountID)
}

// SaveSignature stores the signature only in the local encrypted cache, and the
// empty signature removes it. It is not a provider write, so it needs no
// reservation or recovery marker.
func (w *MailWorkflow) SaveSignature(ctx context.Context, signature domainmail.Signature) error {
	return w.cache.SaveSignature(ctx, w.accountID, signature)
}
