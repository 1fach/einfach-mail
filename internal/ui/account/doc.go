// Package account implements the account setup, permission review, and
// active-account management UI driving [appaccount.AccountWorkflow].
//
// It enforces the single-active-account contract (ADR 0060), provides
// Microsoft 365 OAuth PKCE start/cancel/reauthorization and Exchange Server EWS
// configuration with origin-confirmed Autodiscover and manual HTTPS fallback,
// and never exposes credentials or PII in logs or UI messages.
package account
