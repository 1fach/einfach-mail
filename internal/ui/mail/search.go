package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	defaultSearchDebounce = 250 * time.Millisecond
	// minServerSearchRunes is the shortest query worth a server request.
	minServerSearchRunes = 2

	searchFieldLabel   = "Search messages"
	searchLandmark     = "Message search"
	searchClearLabel   = "Clear search"
	searchMoreLabel    = "Show more results"
	notOnDeviceText    = "Not on this device"
	notOnDeviceReason  = "Sync this message first: it is not on this device"
	searchNoMatches    = "No messages match your search."
	searchTooLong      = "Search is limited to 128 characters."
	searchInvalid      = "Search text contains characters that cannot be used."
	searchLocalRunning = "Searching this device (last 90 days)…"
	searchServerBusy   = "Showing results from this device. Searching the server…"
	searchFailedText   = "Search failed. Try again."
	searchCappedText   = "Showing the first 200 results. Refine your search to narrow them."
	searchLocalOnly    = "Older mail on the server is not searched for this account."
	searchNeedsTwo     = "Type at least 2 characters to search the server."
)

type searchPhase int

const (
	searchIdle searchPhase = iota
	searchRunningLocal
	searchRunningServer
	searchDone
	searchLocalFailed
	searchServerFailed
)

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// searchState is the message search of the selected folder. The field text is
// private user input: it lives only here and in the run's SearchQuery, and no
// notice, log or error repeats it.
type searchState struct {
	// text is bound to the search field.
	text     string
	field    ui.Handle
	lastText string

	// gen identifies the current run. Every callback that carries an older
	// value is dropped, whatever the cache or provider answered.
	gen         uint64
	debounceGen uint64
	timer       *time.Timer
	cancel      context.CancelFunc
	// ctx is the run's context. Paging uses it, so whatever ends the run also
	// ends a page request.
	ctx context.Context

	// active is a query in play; shown is results replacing the folder list.
	active      bool
	shown       bool
	phase       searchPhase
	query       domainmail.SearchQuery
	problem     error
	serverRun   bool
	loadingMore bool
	next        domainshared.Option[appmail.SearchCursor]
	// dropped holds the messages a write removed from the folder while this
	// search was on screen. A server page, in flight or later, must not bring
	// them back. Only clearing the search forgets them.
	dropped map[domainshared.MessageID]bool

	cached   []appmail.SearchHit
	server   []appmail.SearchHit
	hits     []appmail.SearchHit
	messages []domainmail.Message
	uncached map[domainshared.MessageID]bool
}

func (s *searchState) stopTimer() {
	s.debounceGen++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// restart cancels any run and timer, so that no answer of an earlier run is
// applied. The results already shown stay until the next run replaces them.
func (s *searchState) restart() {
	s.stopTimer()
	s.gen++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.ctx = nil
	s.problem = nil
	s.serverRun, s.loadingMore = false, false
	s.next = domainshared.None[appmail.SearchCursor]()
}

// reset restarts and forgets the query and the results. The field text is left
// alone.
func (s *searchState) reset() {
	s.restart()
	s.active, s.shown, s.phase, s.query = false, false, searchIdle, domainmail.SearchQuery{}
	s.cached, s.server, s.dropped = nil, nil, nil
	s.setHits(nil)
}

func (s *searchState) setHits(hits []appmail.SearchHit) {
	s.hits = hits
	s.messages = make([]domainmail.Message, 0, len(hits))
	s.uncached = make(map[domainshared.MessageID]bool)
	for _, hit := range hits {
		s.messages = append(s.messages, hit.Message)
		if !hit.Cached {
			s.uncached[hit.Message.ID()] = true
		}
	}
}

// patch applies a metadata change a cache-backed write made to the shown
// results. The rows are rebuilt from the cached and server hits, so a later
// page or merge keeps the change.
func (s *searchState) patch(id domainshared.MessageID, patch domainmail.MessageMetadataPatch) {
	for _, hits := range [][]appmail.SearchHit{s.cached, s.server} {
		for i := range hits {
			if hits[i].Message.ID() == id {
				hits[i].Message.ApplyPatch(patch)
			}
		}
	}
	s.rebuild()
}

// drop removes a message a cache-backed write moved out of the folder, and
// remembers it for the rest of the search.
func (s *searchState) drop(id domainshared.MessageID) {
	if s.active {
		if s.dropped == nil {
			s.dropped = make(map[domainshared.MessageID]bool)
		}
		s.dropped[id] = true
	}
	keep := func(hits []appmail.SearchHit) []appmail.SearchHit {
		kept := make([]appmail.SearchHit, 0, len(hits))
		for _, hit := range hits {
			if hit.Message.ID() != id {
				kept = append(kept, hit)
			}
		}
		return kept
	}
	s.cached, s.server = keep(s.cached), keep(s.server)
	s.rebuild()
}

func (s *searchState) rebuild() {
	if s.shown {
		s.setHits(appmail.MergeSearchHits(s.cached, s.server))
	}
}

func (v *View) searchDebounce() time.Duration {
	if v.opts.SearchDebounce > 0 {
		return v.opts.SearchDebounce
	}
	return defaultSearchDebounce
}

// uncachedSearchHit returns the shown search result id names, when it is one
// the cache does not hold. Only such a result opens through OpenSearchHit.
func (v *View) uncachedSearchHit(id domainshared.MessageID) (appmail.SearchHit, bool) {
	if !v.search.shown || !v.search.uncached[id] || v.selectedMessageIsCached(id) {
		return appmail.SearchHit{}, false
	}
	for _, hit := range v.search.hits {
		if hit.Message.ID() == id {
			return hit, true
		}
	}
	return appmail.SearchHit{}, false
}

// listMessages is what the message list shows: search results while a search
// is active, the folder's cached messages otherwise.
func (v *View) listMessages() []domainmail.Message {
	if v.search.shown {
		return v.search.messages
	}
	if v.showingInboxTabs() {
		return v.inboxTabMessages(v.inboxTab)
	}
	return v.messages
}

// searchTextChanged restarts the debounce after the user edits the field.
func (v *View) searchTextChanged() {
	text := v.search.text
	if text == v.search.lastText {
		return
	}
	v.search.lastText = text
	v.search.stopTimer()
	if strings.TrimSpace(text) == "" {
		v.dropSearch()
		return
	}
	gen := v.search.debounceGen
	v.search.timer = time.AfterFunc(v.searchDebounce(), func() {
		v.postUI(func() {
			if gen == v.search.debounceGen {
				v.runSearch()
			}
		})
	})
}

// runSearch starts a search for the field text, now. It cancels the previous
// run, lists cached matches, and then asks the server when the account can.
func (v *View) runSearch() {
	v.search.stopTimer()
	if v.workflow == nil || v.selectedFolder == nil {
		return
	}
	query, err := domainmail.ParseSearchQuery(v.search.text)
	switch {
	case errors.Is(err, domainmail.ErrSearchQueryEmpty):
		v.dropSearch()
		return
	case err != nil:
		v.dropSearch()
		v.search.problem = err
		return
	}

	s := &v.search
	s.restart()
	s.lastText = s.text
	ctx, cancel := context.WithCancel(v.rootCtx)
	s.cancel, s.ctx = cancel, ctx
	s.active, s.phase, s.query = true, searchRunningLocal, query
	s.serverRun = v.mailCaps().Supports(domainaccount.MailActionSearchServer) &&
		utf8.RuneCountInString(query.Text()) >= minServerSearchRunes
	gen := s.gen
	folder, workflow, serverRun := *v.selectedFolder, v.workflow, s.serverRun

	go func() {
		local, localErr := workflow.SearchCached(ctx, folder, query)
		v.postUI(func() {
			if gen != v.search.gen {
				return
			}
			if localErr != nil {
				v.search.phase = searchLocalFailed
				return
			}
			v.search.cached, v.search.server = local, nil
			v.search.shown = true
			v.search.setHits(appmail.MergeSearchHits(local, nil))
			v.search.phase = searchDone
			if serverRun {
				v.search.phase = searchRunningServer
			}
		})
		if localErr != nil || !serverRun || ctx.Err() != nil {
			return
		}
		page, serverErr := workflow.SearchServer(ctx, folder, query, domainshared.None[appmail.SearchCursor]())
		v.postUI(func() { v.finishServerPage(gen, page, serverErr, false) })
	}()
}

// searchMore loads the next server page and appends it.
func (v *View) searchMore() {
	cursor, ok := v.search.next.Get()
	if !ok || v.search.loadingMore || v.search.phase != searchDone || v.workflow == nil || v.selectedFolder == nil {
		return
	}
	v.search.loadingMore = true
	gen, query := v.search.gen, v.search.query
	folder, workflow, ctx := *v.selectedFolder, v.workflow, v.search.ctx
	go func() {
		page, err := workflow.SearchServer(ctx, folder, query, domainshared.Some(cursor))
		v.postUI(func() { v.finishServerPage(gen, page, err, true) })
	}()
}

func (v *View) finishServerPage(gen uint64, page appmail.SearchPage, err error, more bool) {
	s := &v.search
	if gen != s.gen {
		return
	}
	s.loadingMore = false
	if err != nil {
		s.phase = searchServerFailed
		s.next = domainshared.None[appmail.SearchCursor]()
		return
	}
	for _, hit := range page.Hits {
		if !s.dropped[hit.Message.ID()] {
			s.server = append(s.server, hit)
		}
	}
	s.next = page.Next
	s.setHits(appmail.MergeSearchHits(s.cached, s.server))
	if len(s.hits) >= appmail.MaxSearchHits {
		s.next = domainshared.None[appmail.SearchCursor]()
	}
	s.phase = searchDone
}

// refreshSearch re-runs the search over the cache a sync just changed, or
// drops it when the snapshot belongs to another folder.
func (v *View) refreshSearch(folderChanged bool) {
	switch {
	case folderChanged:
		v.clearSearch()
	case v.search.shown:
		v.runSearch()
	}
}

// dropSearch forgets the search and its results, and closes the reader of a
// result the cache lacks: nothing lists that message any more.
func (v *View) dropSearch() {
	v.search.reset()
	id, ok := v.selectedMessageID()
	if !ok || v.selectedMessageIsCached(id) {
		return
	}
	switch v.detail.kind {
	case detailLoading, detailOpened, detailFailed:
		v.openMessageGen++
		v.resetDetail(messageDetailState{kind: detailEmpty})
	}
}

// clearSearch empties the field and returns to the folder list.
func (v *View) clearSearch() {
	v.search.text, v.search.lastText = "", ""
	v.dropSearch()
}

// escapeSearch clears the search and hands focus back to the message list.
func (v *View) escapeSearch() {
	v.clearSearch()
	v.returnToMessageList()
}

// focusSearch moves focus to the field with its text selected.
func (v *View) focusSearch() { v.search.field.SelectAll() }

func resultCount(n int) string {
	if n == 1 {
		return "1 result"
	}
	return fmt.Sprintf("%d results", n)
}

func olderCount(n int) string {
	if n == 1 {
		return "1 older result is only on the server."
	}
	return fmt.Sprintf("%d older results are only on the server.", n)
}

// searchStatusText says where the shown results come from, and what was not
// searched. It never repeats the query.
func (v *View) searchStatusText() string {
	s := &v.search
	if s.problem != nil {
		if errors.Is(s.problem, domainmail.ErrSearchQueryTooLong) {
			return searchTooLong
		}
		return searchInvalid
	}
	cached := len(s.cached)
	switch s.phase {
	case searchRunningLocal:
		return searchLocalRunning
	case searchRunningServer:
		return searchServerBusy
	case searchLocalFailed:
		return searchFailedText
	case searchServerFailed:
		return fmt.Sprintf("Server search failed. Showing %s from the last 90 days on this device.", resultCount(cached))
	case searchDone:
		total := len(s.hits)
		if !s.serverRun {
			notice := searchLocalOnly
			if v.mailCaps().Supports(domainaccount.MailActionSearchServer) {
				notice = searchNeedsTwo
			}
			if total == 0 {
				return "No results on this device in the last 90 days. " + notice
			}
			return fmt.Sprintf("%s from the last 90 days on this device. %s", resultCount(total), notice)
		}
		if older := len(s.uncached); older > 0 {
			return fmt.Sprintf("%s. %s", resultCount(total), olderCount(older))
		}
		if total == 0 {
			return "No results on this device or the server."
		}
		return fmt.Sprintf("%s from this device and the server.", resultCount(total))
	}
	return ""
}

// buildSearchStatus says where the shown results come from, under the header
// strip, and says when the results are capped. It builds nothing without a
// search to describe.
func (v *View) buildSearchStatus(p theme.Palette) {
	status := v.searchStatusText()
	capped := len(v.search.hits) >= appmail.MaxSearchHits
	if status == "" && !capped {
		return
	}
	ui.Column().Key("mail-search-header").Style(style.Padding(theme.SpaceS, theme.SpaceM, 0, theme.SpaceM), style.Gap(theme.SpaceXS)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if status != "" {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(status).Key("mail-search-status").
				Role(ui.RoleStatus).
				Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if capped {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(searchCappedText).Key("mail-search-capped").Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
		}
	})
}

var searchShortcut = components.Shortcut{Mods: ui.Cmd, Key: ui.KeyF}

// buildSearchMoreRow is the paging row below the results.
func (v *View) buildSearchMoreRow() {
	if _, ok := v.search.next.Get(); !ok || v.search.phase != searchDone {
		return
	}
	ui.Button(searchMoreLabel).Key("mail-search-more").
		Disabled(v.search.loadingMore).
		OnClick(v.searchMore)
}
