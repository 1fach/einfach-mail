// Package provider implements the clean-room Exchange Web Services (EWS)
// application ports over Wave 2's ews, auth, autodiscover, transport, and wire
// packages in accordance with docs/ews-design.md.
package provider

import (
	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
)

var (
	_ appaccount.AccountProvider   = (*Provider)(nil)
	_ appaccount.SessionProvider   = (*Provider)(nil)
	_ appmail.MailProvider         = (*Provider)(nil)
	_ appcalendar.CalendarProvider = (*Provider)(nil)
)
