package mail

import (
	"context"

	domainmail "einfach-mail/internal/domain/mail"
)

// LoadSignature returns the account's signature, empty when none is saved.
func (w *MailWorkflow) LoadSignature(ctx context.Context) (domainmail.Signature, error) {
	return w.cache.LoadSignature(ctx, w.accountID)
}

// SaveSignature replaces the account's signature; the empty signature removes
// it. The signature lives only in the local encrypted cache. It is not a
// provider write, so it needs no reservation or recovery marker: the user's
// own sends carry it as ordinary body text.
func (w *MailWorkflow) SaveSignature(ctx context.Context, signature domainmail.Signature) error {
	return w.cache.SaveSignature(ctx, w.accountID, signature)
}
