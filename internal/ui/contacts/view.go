package contacts

import (
	"context"
	"slices"
	"sync"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
)

// Options wires the view to the account's session and to its host.
type Options struct {
	Account appaccount.ConnectedAccount
	// Workflow reads the cached contacts. Nil shows an empty address book.
	Workflow *appmail.MailWorkflow
	// PostUI runs a function on the main thread, outside any view body. Nil
	// posts to the window that shows the view.
	PostUI func(func())
	// BuildSidebarToggle's button sits in the list header. Nil leaves the
	// header without one.
	BuildSidebarToggle func()
	// CloseDrawer closes the drawer that may hold the navigation, before an
	// action there changes the list. Nil does nothing.
	CloseDrawer func()
	// OnComposeTo asks the host for a new message to address. Nil leaves New
	// mail out.
	OnComposeTo func(address string)
}

type loadState int

const (
	contactsLoading loadState = iota
	contactsReady
	contactsFailed
	// contactsUnsupported means the account cannot read contacts, so the cache
	// is never read.
	contactsUnsupported
)

// View is the Address Book. Its plain fields change only on the main thread
// through commit, and bindings read them through live or derive.
type View struct {
	opts Options

	rev components.Revision

	state loadState
	// contacts are sorted. shown are those the search keeps, and entries lay
	// shown out with its letter headers.
	contacts []domainmail.Contact
	shown    []domainmail.Contact
	entries  []entry
	// places is the position of each shown contact among the shown ones.
	places map[string]int
	byID   map[string]domainmail.Contact

	// query is the search text. search is what the field edits, and follows it.
	query  string
	search *ui.Signal[string]

	selectedID string
	// compactDetail shows the selected contact instead of the list when the
	// window has room for one pane only.
	compactDetail bool
	// jumpIndex is the entry the list scrolls to, once jumpAsked changes.
	jumpIndex int
	jumpAsked uint64

	ctx    context.Context
	cancel context.CancelFunc

	// navMode is how the sidebar shows, set once by BuildContent.
	navMode func() components.NavigationMode

	rowFocus  components.FocusGroup[string]
	backFocus components.FocusTarget

	// mu guards what background work shares with the view: the waiting
	// results, the window they are posted to and whether Close ran.
	mu      sync.Mutex
	closed  bool
	results []func()
	window  *ui.Context
}

// NewView starts reading the cached contacts at once, unless the account
// cannot read contacts.
func NewView(opts Options) *View {
	ctx, cancel := context.WithCancel(context.Background())
	v := &View{
		opts:   opts,
		search: ui.NewSignal(""),
		ctx:    ctx,
		cancel: cancel,
		places: map[string]int{},
		byID:   map[string]domainmail.Contact{},
	}
	switch {
	case !v.canReadContacts():
		v.state = contactsUnsupported
	case opts.Workflow == nil:
		v.state = contactsReady
	default:
		v.startLoad()
	}
	return v
}

func (v *View) mailCaps() domainaccount.MailCapabilities {
	return v.opts.Account.Profile.Capabilities().Mail()
}

func (v *View) canReadContacts() bool {
	return v.mailCaps().Supports(domainaccount.MailActionReadContacts)
}

func (v *View) canSend() bool {
	return v.mailCaps().Supports(domainaccount.MailActionSend)
}

// OwnsSidebarToggle reports that the list header builds the sidebar toggle, so
// the title bar leaves it out.
func (v *View) OwnsSidebarToggle() bool { return v.opts.BuildSidebarToggle != nil }

// CanNavigateAway is always true: the view writes nothing.
func (v *View) CanNavigateAway() bool { return true }

// SetAccount gives the view the same account with the capabilities a permission
// review changed. An account with another identifier is not taken.
func (v *View) SetAccount(account appaccount.ConnectedAccount) {
	v.commit(func() {
		if account.Profile.ID() == v.opts.Account.Profile.ID() {
			v.opts.Account = account
		}
	})
}

// Close drops the results of reads still running.
func (v *View) Close() {
	v.mu.Lock()
	v.closed = true
	v.results = nil
	v.mu.Unlock()
	v.cancel()
}

// startLoad reads the cache off the main thread. Call it from NewView or a
// commit. A read starts only at the start or after a failed one, so at most one
// is ever in flight.
func (v *View) startLoad() {
	v.state = contactsLoading
	workflow, ctx := v.opts.Workflow, v.ctx
	go func() {
		contacts, err := workflow.ListContacts(ctx)
		v.postUI(func() { v.finishLoad(contacts, err) })
	}()
}

func (v *View) finishLoad(contacts []domainmail.Contact, err error) {
	if err != nil {
		v.state = contactsFailed
		return
	}
	v.state = contactsReady
	v.contacts = sortContacts(contacts)
	clear(v.byID)
	for _, c := range v.contacts {
		v.byID[c.ID()] = c
	}
	v.refilter()
}

// refilter applies the search to the contacts. A selection the search drops
// moves to the first contact left.
func (v *View) refilter() {
	v.shown = filterContacts(v.contacts, v.query)
	v.entries = groupEntries(v.shown)
	clear(v.places)
	for i, c := range v.shown {
		v.places[c.ID()] = i
	}
	if _, ok := v.places[v.selectedID]; !ok {
		v.selectedID = ""
		if len(v.shown) > 0 {
			v.selectedID = v.shown[0].ID()
		}
		v.compactDetail = false
	}
}

func (v *View) selected() (domainmail.Contact, bool) {
	if v.state != contactsReady {
		return domainmail.Contact{}, false
	}
	c, ok := v.byID[v.selectedID]
	return c, ok && v.selectedID != ""
}

func (v *View) contact(id string) domainmail.Contact { return v.byID[id] }

func (v *View) selectContact(id string) {
	if _, ok := v.places[id]; ok {
		v.selectedID = id
	}
}

func (v *View) openContact(id string) {
	v.selectContact(id)
	v.compactDetail = true
}

func (v *View) closeDetail() { v.compactDetail = false }

func (v *View) setQuery() {
	v.query = v.search.Peek()
	v.refilter()
}

func (v *View) clearSearch() {
	v.query = ""
	v.refilter()
}

// scrollTo asks the list to scroll to an entry.
func (v *View) scrollTo(index int) {
	v.jumpIndex = index
	v.jumpAsked++
}

// showAll clears the search and goes back to the top of the list.
func (v *View) showAll() {
	v.query = ""
	v.refilter()
	v.compactDetail = false
	v.scrollTo(0)
}

// jump selects the first contact of a letter and scrolls to its header.
func (v *View) jump(letter string) {
	i := slices.Index(v.entries, entry{kind: headerEntry, letter: letter})
	if i < 0 {
		return
	}
	v.compactDetail = false
	if next := i + 1; next < len(v.entries) {
		v.selectedID = v.entries[next].id
	}
	v.scrollTo(i)
}

// selectedLetter is the letter group of the selected contact, or empty with none.
func (v *View) selectedLetter() string {
	if c, ok := v.selected(); ok {
		return bucket(c)
	}
	return ""
}

func (v *View) hasLetter(letter string) bool {
	return slices.Contains(v.entries, entry{kind: headerEntry, letter: letter})
}

// navigate moves the selection with the arrow keys and takes the focus there.
func (v *View) navigate(move components.ListNavigation) {
	current := components.NoSelection
	if i, ok := v.places[v.selectedID]; ok {
		current = i
	}
	target, ok := move.Target(current, len(v.shown))
	if !ok {
		return
	}
	id := v.shown[target].ID()
	v.selectContact(id)
	if i := slices.Index(v.entries, entry{kind: contactEntry, id: id}); i >= 0 {
		v.scrollTo(i)
	}
	v.rowFocus.Focus(id)
}

// canCompose is false where the account cannot send, or the host takes no
// address.
func (v *View) canCompose() bool { return v.canSend() && v.opts.OnComposeTo != nil }

// compose hands the address to the host.
func (v *View) compose(address string) {
	if v.canCompose() {
		v.opts.OnComposeTo(address)
	}
}

// copyAddress puts the address on the clipboard and says how it went.
func (v *View) copyAddress(address string) {
	ui.Current().WriteClipboardThen(address, func(err error) {
		if err != nil {
			components.ShowStatusToast(components.StatusToastSpec{Kind: components.StatusError, Message: copyFailedToast})
			return
		}
		components.ShowStatusToast(components.StatusToastSpec{Kind: components.StatusSuccess, Message: copiedToast})
	})
}

func (v *View) retry() {
	if v.state == contactsFailed && v.opts.Workflow != nil {
		v.startLoad()
	}
}
