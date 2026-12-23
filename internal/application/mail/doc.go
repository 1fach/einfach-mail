// Package mail owns the mail ports, the display-time email HTML sanitizer, and
// the account-scoped mail workflows.
//
// Message bodies, addresses, subjects, and provider identifiers are private
// values. Every type here that holds one redacts it from fmt output.
package mail
