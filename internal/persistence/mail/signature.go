package mail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// LoadSignature returns the account's signature, empty when none is saved. The
// text is untrusted cache content: a row that no longer parses is
// ErrCacheInvalidData and never reaches the composer.
func (c *Cache) LoadSignature(ctx context.Context, accountID domainshared.AccountID) (domainmail.Signature, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domainmail.Signature{}, err
	}
	db, err := c.db()
	if err != nil {
		return domainmail.Signature{}, err
	}
	var body string
	err = db.QueryRowContext(ctx, `SELECT body FROM mail_signature WHERE account_id = ?1`, accountID.Value()).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return domainmail.Signature{}, nil
	}
	if err != nil {
		return domainmail.Signature{}, mapStorageError("load signature", err)
	}
	signature, err := domainmail.ParseSignature(body)
	if err != nil || signature.Text() != body {
		return domainmail.Signature{}, fmt.Errorf("stored signature is invalid: %w", appshared.ErrCacheInvalidData)
	}
	return signature, nil
}

// SaveSignature replaces the account's signature. The empty signature deletes
// the row, so a missing row and an empty signature are the same state.
func (c *Cache) SaveSignature(ctx context.Context, accountID domainshared.AccountID, signature domainmail.Signature) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	db, err := c.db()
	if err != nil {
		return err
	}
	if signature.IsEmpty() {
		if _, err := db.ExecContext(ctx, `DELETE FROM mail_signature WHERE account_id = ?1`, accountID.Value()); err != nil {
			return mapStorageError("clear signature", err)
		}
		return nil
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO mail_signature (account_id, body) VALUES (?1, ?2)
		 ON CONFLICT (account_id) DO UPDATE SET body = excluded.body`,
		accountID.Value(), signature.Text(),
	); err != nil {
		return mapStorageError("save signature", err)
	}
	return nil
}
