package provider

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/ews"
	ewsauth "einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/autodiscover"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

// DefaultUserAgent identifies Einfach Mail on EWS and Autodiscover requests.
const DefaultUserAgent = "EinfachMail/1.0"

// Config configures a [Provider]. Settings and Secrets are required.
type Config struct {
	Settings  appaccount.ExchangeEwsAccountSettingsStore
	Secrets   crypto.SecretStore
	UserAgent string
	TLSConfig *tls.Config

	// Optional pluggable authenticators for Bearer / Negotiate schemes.
	NewBearerSource func(ctx context.Context, settings appaccount.ExchangeEwsAccountSettings, password []byte) (ewsauth.TokenSource, error)
	NewNegotiate    func(username string, password []byte) (ewsauth.ConnectionAuthenticator, error)

	// Optional Autodiscover overrides (primarily for synthetic tests).
	DiscoveryResolver autodiscover.Resolver
	DiscoveryHTTP     *http.Client
	DiscoveryPoster   func(endpoint *url.URL) (autodiscover.Poster, error)
}

// OperationSupport describes which EWS protocol capabilities are active for a
// negotiated Exchange schema version.
type OperationSupport struct {
	Version                    wire.Version
	NativeMarkAsJunk           bool
	NativeMarkAllItemsAsRead   bool
	UpdateSuppressReadReceipts bool
	DeleteSuppressReadReceipts bool
	ReturnNewItemIDs           bool
	ItemPreviewAndFlag         bool
	EmptyFolder                bool
	GetUserPhoto               bool
	TimeZoneContext            bool
	QueryStringSearch          bool
}

// OperationSupportFor returns the protocol capability flags for version v.
func OperationSupportFor(v wire.Version) OperationSupport {
	return OperationSupport{
		Version:                    v,
		NativeMarkAsJunk:           v >= wire.Exchange2013,
		NativeMarkAllItemsAsRead:   v >= wire.Exchange2013,
		UpdateSuppressReadReceipts: v >= wire.Exchange2013SP1,
		DeleteSuppressReadReceipts: v >= wire.Exchange2013,
		ReturnNewItemIDs:           v >= wire.Exchange2010SP1,
		ItemPreviewAndFlag:         v >= wire.Exchange2013,
		EmptyFolder:                v >= wire.Exchange2010,
		GetUserPhoto:               v >= wire.Exchange2013,
		TimeZoneContext:            v >= wire.Exchange2010,
		QueryStringSearch:          v >= wire.Exchange2013,
	}
}

// CapabilitiesForVersion computes per-operation mail and calendar capabilities
// for a negotiated Exchange server version per docs/ews-design.md §4.
//
// Exchange 2007 SP1+ supports folder CRUD, read-state, MAPI 0x1090 follow-up
// flags, move/copy/delete, MIME send/reply/forward, calendar view and
// standalone writes, plus MarkAsJunk (native on 2013+, MoveItem fallback below)
// and MarkFolderRead (MarkAllItemsAsRead on 2013+, batched fallback below).
// Permanent delete is DeleteItem HardDelete, which Exchange 2007 SP1 supports.
// Emptying Deleted Items is EmptyFolder, which Microsoft lists under Exchange 2010,
// so Exchange 2007 SP1 hides it instead of emulating it with FindItem and DeleteItem.
// Server search (FindItem with QueryString) needs Exchange 2013 and later.
func CapabilitiesForVersion(v wire.Version) domainaccount.Capabilities {
	if v < wire.Exchange2007SP1 {
		return domainaccount.ReadOnlyMailCapabilities()
	}
	actions := []domainaccount.MailAction{
		domainaccount.MailActionSetReadState,
		domainaccount.MailActionSetFollowUpFlagStatus,
		domainaccount.MailActionSend,
		domainaccount.MailActionReply,
		domainaccount.MailActionReplyAll,
		domainaccount.MailActionForward,
		domainaccount.MailActionMove,
		domainaccount.MailActionDelete,
		domainaccount.MailActionSetJunkStatus,
		domainaccount.MailActionCopy,
		domainaccount.MailActionMarkFolderRead,
		domainaccount.MailActionCreateFolder,
		domainaccount.MailActionRenameFolder,
		domainaccount.MailActionMoveFolder,
		domainaccount.MailActionPermanentDelete,
		domainaccount.MailActionSaveDraft,
		domainaccount.MailActionSendAttachments,
		domainaccount.MailActionSendHTML,
	}
	if v >= wire.Exchange2007SP1 {
		actions = append(actions, domainaccount.MailActionDeleteFolder)
	}
	if OperationSupportFor(v).EmptyFolder {
		actions = append(actions, domainaccount.MailActionEmptyDeletedItems, domainaccount.MailActionEmptyFolder)
	}
	if OperationSupportFor(v).QueryStringSearch {
		actions = append(actions, domainaccount.MailActionSearchServer)
	}
	mail := domainaccount.NewMailCapabilities(actions...)
	return domainaccount.NewCapabilities(mail, domainaccount.TimedCalendarCapabilities())
}

// Provider implements [appaccount.AccountProvider] and [appaccount.SessionProvider]
// over the EWS transport and wire packages, plus typed Contacts/GAL lookup methods.
// It is safe for concurrent use.
type Provider struct {
	cfg   Config
	creds ewsauth.CredentialStore

	opMu sync.Mutex

	mu        sync.RWMutex
	active    *accountSession
	discovery *pendingDiscovery
}

// NewProvider validates cfg and returns an EWS provider.
func NewProvider(cfg Config) (*Provider, error) {
	if cfg.Settings == nil {
		return nil, appaccount.ErrEwsSettingsUnavailable
	}
	if cfg.Secrets == nil {
		return nil, appshared.ErrCredentialStoreUnavailable
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = DefaultUserAgent
	}
	return &Provider{
		cfg:   cfg,
		creds: ewsauth.NewCredentialStore(cfg.Secrets),
	}, nil
}

// Close releases active transport connections and any paused Autodiscover run.
func (p *Provider) Close() {
	p.mu.Lock()
	session := p.active
	p.active = nil
	disc := p.discovery
	p.discovery = nil
	p.mu.Unlock()

	if disc != nil {
		disc.stop()
	}
	if session != nil {
		session.close()
	}
}

// OperationSupport returns the negotiated protocol capabilities for the active
// session, or ErrSignInRequired when disconnected.
func (p *Provider) OperationSupport(ctx context.Context) (OperationSupport, error) {
	session, err := p.requireAnySession()
	if err != nil {
		return OperationSupport{}, err
	}
	v, err := session.ews.EnsureVersion(ctx)
	if err != nil {
		return OperationSupport{}, mapSessionReadError(err)
	}
	return OperationSupportFor(v), nil
}

// accountSession holds the transport, negotiated SOAP session, and bounded
// per-account caches for one active EWS account.
type accountSession struct {
	profile  domainaccount.Profile
	settings appaccount.ExchangeEwsAccountSettings
	client   *transport.Client
	ews      *ews.Session

	stateMu          sync.Mutex
	folderSyncState  string
	folders          map[string]wire.Folder
	folderChangeKeys map[string]string
	itemChangeKeys   map[string]string
	wellKnownFolders map[domainmail.FolderKind]domainshared.FolderID
	mailboxRootID    domainshared.FolderID
	exToSMTP         map[string]string
}

func newAccountSession(
	profile domainaccount.Profile,
	settings appaccount.ExchangeEwsAccountSettings,
	client *transport.Client,
	soap *ews.Session,
) *accountSession {
	return &accountSession{
		profile:          profile,
		settings:         settings,
		client:           client,
		ews:              soap,
		folders:          map[string]wire.Folder{},
		folderChangeKeys: map[string]string{},
		itemChangeKeys:   map[string]string{},
		wellKnownFolders: map[domainmail.FolderKind]domainshared.FolderID{},
		exToSMTP:         map[string]string{},
	}
}

func (s *accountSession) close() {
	if s.client != nil {
		s.client.Close()
	}
}

func (s *accountSession) rememberFolder(f wire.Folder) {
	if f.FolderID.ID == "" {
		return
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if f.FolderID.ChangeKey != "" {
		s.folderChangeKeys[f.FolderID.ID] = f.FolderID.ChangeKey
	}
}

// forgetFolder drops what the session remembers of a deleted folder.
func (s *accountSession) forgetFolder(id string) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	delete(s.folderChangeKeys, id)
	delete(s.folders, id)
}

func (s *accountSession) folderChangeKey(id string) string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.folderChangeKeys[id]
}

func (s *accountSession) rememberItemID(id wire.ItemID) {
	if id.ID == "" || id.ChangeKey == "" {
		return
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.itemChangeKeys[id.ID] = id.ChangeKey
}

func (s *accountSession) itemChangeKey(id string) string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.itemChangeKeys[id]
}

func (p *Provider) requireSession(accountID domainshared.AccountID) (*accountSession, error) {
	p.mu.RLock()
	session := p.active
	p.mu.RUnlock()
	if session == nil {
		return nil, appshared.ErrSignInRequired
	}
	if session.profile.ID() != accountID {
		return nil, appshared.ErrAccountMismatch
	}
	return session, nil
}

func (p *Provider) requireAnySession() (*accountSession, error) {
	p.mu.RLock()
	session := p.active
	p.mu.RUnlock()
	if session == nil {
		return nil, appshared.ErrSignInRequired
	}
	return session, nil
}

// mapCommonError translates transport, wire, auth, and context errors into
// application shared categories. Write callers check OutcomeUnknown separately.
func mapCommonError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var throttled *transport.ThrottledError
	if errors.As(err, &throttled) {
		retryAfter := domainshared.None[time.Duration]()
		if throttled.RetryAfter > 0 {
			retryAfter = domainshared.Some(throttled.RetryAfter)
		}
		return &appshared.RateLimitedError{RetryAfter: retryAfter}
	}
	if errors.Is(err, wire.ErrUnsupportedVersion) {
		return fmt.Errorf("%w: %w", appshared.ErrUnsupportedOperation, err)
	}
	if errors.Is(err, transport.ErrResponseTooLarge) {
		return fmt.Errorf("%w: %w", appshared.ErrResourceLimitExceeded, err)
	}
	if errors.Is(err, wire.ErrMalformedResponse) {
		return fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
	}
	if isAuthError(err) {
		return fmt.Errorf("%w: %w", appshared.ErrSignInRequired, err)
	}
	if isAccessDeniedCode(err) {
		return fmt.Errorf("%w: %w", appshared.ErrAccessDenied, err)
	}
	var status *ews.StatusError
	if errors.As(err, &status) {
		switch {
		case status.StatusCode == http.StatusForbidden:
			return fmt.Errorf("%w: %w", appshared.ErrAccessDenied, err)
		case status.StatusCode >= http.StatusInternalServerError:
			return fmt.Errorf("%w: %w", appshared.ErrServiceUnavailable, err)
		default:
			return fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
		}
	}
	var netErr net.Error
	var urlErr *url.Error
	if errors.As(err, &netErr) || errors.As(err, &urlErr) {
		return fmt.Errorf("%w: %w", appshared.ErrServiceUnavailable, err)
	}
	var re *wire.ResponseError
	var fault *wire.SoapFault
	if errors.As(err, &re) || errors.As(err, &fault) {
		return fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
	}
	return fmt.Errorf("%w: %w", appshared.ErrServiceUnavailable, err)
}

func mapSessionReadError(err error) error {
	return mapCommonError(err)
}

func isAuthError(err error) bool {
	return errors.Is(err, ewsauth.ErrAuthFailed) ||
		errors.Is(err, ewsauth.ErrPasswordExpired) ||
		errors.Is(err, ewsauth.ErrGrantRevoked) ||
		errors.Is(err, ewsauth.ErrInsecureTransport)
}

func isAccessDeniedCode(err error) bool {
	return wire.HasCode(
		err,
		"ErrorAccessDenied",
		"ErrorSendAsDenied",
		"ErrorInsufficientPrivilege",
		"ErrorAccountDisabled",
		"ErrorReadEventsDenied",
		"ErrorMailboxConfiguration",
	)
}
