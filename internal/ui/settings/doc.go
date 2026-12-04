// Package settings owns the appearance preferences model, persistence port,
// and Settings view for Einfach Mail.
//
// It lets users choose System, Light, or Dark theme appearance and toggle
// experimental translucent navigation, applying changes live without a restart
// and surfacing save failures in a high-contrast error bar. The host mounts the
// Accounts section through [View.SetAccountsSection], so Settings lists
// Accounts, Appearance, and Experimental without importing the account feature.
package settings
