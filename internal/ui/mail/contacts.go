package mail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const contactsDeniedNotice = "Recipient suggestions need the Contacts.Read permission. " +
	"Review permissions in Accounts to turn them on. Sending is not affected."

// setContacts replaces the recipient suggestions with the ones the cached
// contacts offer.
func (v *View) setContacts(contacts []domainmail.Contact) {
	suggestions := domainmail.ContactSuggestions(contacts)
	v.contactSuggestions = make([]components.RecipientSuggestion, 0, len(suggestions))
	for _, suggestion := range suggestions {
		v.contactSuggestions = append(v.contactSuggestions, components.RecipientSuggestion{
			DisplayName: suggestion.DisplayName,
			Address:     suggestion.Address,
		})
	}
}

// applyContactsReport takes the contacts a finished sync cached and records
// whether it was denied them. Contacts belong to the account, not to a folder,
// so they apply even when the folder snapshot is dropped because the user moved
// to another folder meanwhile. A sync that failed before it reached the contacts
// says nothing, so the last answer stays.
func (v *View) applyContactsReport(report appmail.SyncReport, syncErr error, snapshot mailSnapshot) {
	if snapshot.contactsLoaded {
		v.setContacts(snapshot.contacts)
	}
	if syncErr != nil {
		return
	}
	v.contactsAccessDenied = report.ContactsAccessDenied
}

// buildContactsNotice says, without blocking anything, why a composer has no
// recipient suggestions, when the account was denied its contacts.
func (v *View) buildContactsNotice() {
	if !v.contactsAccessDenied || len(v.contactSuggestions) > 0 {
		return
	}
	// TODO(mygo 1.0): .TextColor(theme.Of().TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(contactsDeniedNotice).Key("mail-contacts-notice").
		Style(s.FontSize(theme.Caption()), s.TextColor(theme.Of().TextMuted))
}
