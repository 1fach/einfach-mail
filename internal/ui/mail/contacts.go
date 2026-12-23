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

// applyContactsReport applies contacts even when the folder snapshot is dropped
// because the user moved to another folder, since they belong to the account. A
// sync that failed before it reached the contacts says nothing, so the last
// answer stays.
func (v *View) applyContactsReport(report appmail.SyncReport, syncErr error, snapshot mailSnapshot) {
	if snapshot.contactsLoaded {
		v.setContacts(snapshot.contacts)
	}
	if syncErr != nil {
		return
	}
	v.contactsAccessDenied = report.ContactsAccessDenied
}

func (v *View) buildContactsNotice() {
	v.show(func() bool { return v.contactsAccessDenied && len(v.contactSuggestions) == 0 }, func() {
		ui.Text(contactsDeniedNotice).Key("mail-contacts-notice").
			Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted))
	})
}
