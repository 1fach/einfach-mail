// Package mail owns the mail provider and cache ports, the display-time
// email HTML sanitizer, and the account-scoped mail workflows: sync,
// cached reading, message actions, folder management, and sends with
// durable pending-send markers.
//
// Message bodies, addresses, subjects, and provider identifiers are private
// values; every type here that holds one redacts it from fmt output.
package mail
