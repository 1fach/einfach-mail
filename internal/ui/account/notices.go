package account

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// notice is one line of status in the card or form it is about.
type notice struct {
	// id keys its row, so a row that stays keeps its place.
	id      string
	tone    theme.Tone
	busy    bool
	message string
}

func (n notice) spec() components.StatusLineSpec {
	return components.StatusLineSpec{
		ID:      "status",
		Tone:    n.tone,
		Busy:    n.busy,
		Message: n.message,
		Alert:   !n.busy && n.tone != theme.ToneInfo,
	}
}

func failure(id, message string) notice {
	return notice{id: id, tone: theme.ToneError, message: message}
}

func progress(id, message string) notice {
	return notice{id: id, tone: theme.ToneInfo, busy: true, message: message}
}

// followNotice is the line of the notice with this id. It is empty once the
// notice is gone, until its row is removed.
func followNotice(read func() []notice, id string) func() components.StatusLineSpec {
	return func() components.StatusLineSpec {
		for _, now := range read() {
			if now.id == id {
				return now.spec()
			}
		}
		return components.StatusLineSpec{ID: "status"}
	}
}

// noticeRows are the rows of a card for its notices. A row's line follows the
// notice with its id, so a message that changes is read again.
func (v *View) noticeRows(read func() []notice) []components.InsetRow {
	var rows []components.InsetRow
	for _, n := range read() {
		line := followNotice(read, n.id)
		rows = append(rows, components.InsetRow{ID: "notice-" + n.id, Build: func() {
			ui.Column().Key("row").Style(s.Padding(theme.SpaceM, theme.SpaceL)).Children(func() {
				components.StatusLine(line)
			})
		}})
	}
	return rows
}

// buildNoticeLines stacks a line for each notice in one row of a card. A line is
// made once per id and then follows its notice.
func (v *View) buildNoticeLines(read func() []notice) {
	ui.For(func() []notice { return read() }, func(n notice) string { return n.id }, func(n notice) {
		components.StatusLine(followNotice(read, n.id))
	})
}

// accountNotices is what the account card says about the account: a removal
// that runs or failed, a cache that could not open or be removed, and what the
// workspace is opening.
func (v *View) accountNotices() []notice {
	v.rev.Follow()
	var notices []notice
	switch v.status.Kind {
	case StatusSigningOut:
		notices = append(notices, progress("removing", "Removing saved sign-in…"))
	case StatusSignOutFailed:
		notices = append(notices, failure("sign-out-failed", OperationErrorMessage(v.status.Error)))
	}
	if v.cacheRemovalError != nil {
		notices = append(notices, failure("cache-removal", CacheRemovalErrorMessage(v.cacheRemovalError)))
	}
	if v.hooks.CacheOpenError != nil {
		if err := v.hooks.CacheOpenError(); err != nil {
			notices = append(notices, failure("cache-open", CacheOpenErrorMessage(err)))
		}
	}
	if v.hooks.OpeningLabel != nil {
		if label := v.hooks.OpeningLabel(); label != "" {
			notices = append(notices, progress("opening", label))
		}
	}
	return notices
}

// permissionNotices is what the Permissions card says about a review that runs
// or failed.
func (v *View) permissionNotices() []notice {
	v.rev.Follow()
	switch v.status.Kind {
	case StatusReauthorizing:
		return []notice{progress("waiting", "Waiting for Microsoft in your browser…")}
	case StatusCancellingReauthorization:
		return []notice{progress("waiting", "Finishing permission review…")}
	case StatusReauthorizationFailed:
		return []notice{failure("failed", ReauthorizationErrorMessage(v.status.Error))}
	default:
		return nil
	}
}

// providerNotices is what a provider's card says about its last attempt. The
// Microsoft 365 card also says why signing in is unavailable.
func (v *View) providerNotices(kind appaccount.ProviderKind) []notice {
	v.rev.Follow()
	var notices []notice
	if kind == appaccount.ProviderMicrosoftGraph {
		if message := v.services.Microsoft365SetupIssue.Message(); message != "" {
			notices = append(notices, notice{id: "setup", tone: theme.ToneWarning, message: message})
		}
	}
	if v.status.Kind == StatusFailed && v.status.SavedCredentialState == CredentialAbsent &&
		v.status.Provider == kind {
		notices = append(notices, failure("failed", OperationErrorMessage(v.status.Error)))
	}
	return notices
}

// formNotice is what the Exchange Server form says above its buttons: the
// search for the server, or the reason a connection was refused.
func (v *View) formNotice(f *EwsFormState) []notice {
	v.rev.Follow()
	switch f.DiscoveryStatus {
	case DiscoverySearching:
		return []notice{progress("form", "Looking for your server…")}
	case DiscoveryCancelling:
		return []notice{progress("form", "Cancelling discovery…")}
	case DiscoveryFailed:
		message := f.DiscoveryError
		if message == "" {
			message = OperationErrorMessage(appaccount.ErrAutodiscoverFailed)
		}
		return []notice{{id: "form", tone: theme.ToneWarning, message: message}}
	}
	if v.status.Kind == StatusFailed && v.status.SavedCredentialState == CredentialAbsent &&
		v.status.Provider == appaccount.ProviderExchangeEws {
		return []notice{failure("form", OperationErrorMessage(v.status.Error))}
	}
	return nil
}
