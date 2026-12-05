package router_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/config"
	msgraphprovider "einfach-mail/internal/providers/msgraph/provider"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/router"
)

var _ router.Provider = (*fakeBackend)(nil)

type fakeBackend struct {
	applicationtest.CallLog
	*applicationtest.MailProvider
	*applicationtest.CalendarProvider

	kind         appaccount.ProviderKind
	accountID    shared.AccountID
	capabilities domainaccount.Capabilities
	savedID      shared.Option[shared.AccountID]
	savedIDErr   error
	connectErr   error
	restoreErr   error
	reauthErr    error
	signOutErr   error
	discoveryRes appaccount.ExchangeEwsDiscoveryResult
	discoveryErr error
}

func newFakeBackend(kind appaccount.ProviderKind, id shared.AccountID, caps domainaccount.Capabilities) *fakeBackend {
	mailProv := applicationtest.NewMailProvider()
	mailProv.Capabilities = caps.Mail()
	calProv := applicationtest.NewCalendarProvider()
	calProv.Capabilities = caps.Calendar()
	if kind == appaccount.ProviderExchangeEws {
		calProv.Strategy = appcalendar.SyncBySnapshot
	}
	return &fakeBackend{
		MailProvider:     mailProv,
		CalendarProvider: calProv,
		kind:             kind,
		accountID:        id,
		capabilities:     caps,
	}
}

func (f *fakeBackend) connectedAccount() appaccount.ConnectedAccount {
	profile := applicationtest.Must(domainaccount.NewProfile(
		f.accountID,
		domainaccount.Identity{DisplayName: "Synthetic User", MailboxAddress: "user@example.test"},
		f.capabilities,
	))
	return appaccount.ConnectedAccount{Profile: profile, ProviderKind: f.kind}
}

func (f *fakeBackend) RestoreAccount(context.Context) (appaccount.ConnectedAccount, bool, error) {
	f.CallLog.Record("RestoreAccount")
	if f.restoreErr != nil {
		return appaccount.ConnectedAccount{}, false, f.restoreErr
	}
	if _, ok := f.savedID.Get(); !ok {
		return appaccount.ConnectedAccount{}, false, nil
	}
	return f.connectedAccount(), true, nil
}

func (f *fakeBackend) SavedCredentialAccountID(context.Context) (shared.AccountID, bool, error) {
	f.CallLog.Record("SavedCredentialAccountID")
	if f.savedIDErr != nil {
		return shared.AccountID{}, false, f.savedIDErr
	}
	id, ok := f.savedID.Get()
	return id, ok, nil
}

func (f *fakeBackend) ConnectAccount(
	context.Context,
	appaccount.ConnectionRequest,
	*appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	f.CallLog.Record("ConnectAccount")
	if f.connectErr != nil {
		return appaccount.ConnectedAccount{}, f.connectErr
	}
	f.savedID = shared.Some(f.accountID)
	return f.connectedAccount(), nil
}

func (f *fakeBackend) DiscoverExchangeEwsEndpoint(
	context.Context,
	appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	f.CallLog.Record("DiscoverExchangeEwsEndpoint")
	return f.discoveryRes, f.discoveryErr
}

func (f *fakeBackend) ReauthorizeAccount(
	context.Context,
	shared.AccountID,
	appaccount.PermissionRequest,
	*appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	f.CallLog.Record("ReauthorizeAccount")
	if f.reauthErr != nil {
		return appaccount.ConnectedAccount{}, f.reauthErr
	}
	return f.connectedAccount(), nil
}

func (f *fakeBackend) SignOut(context.Context) error {
	f.CallLog.Record("SignOut")
	if f.signOutErr != nil {
		return f.signOutErr
	}
	f.savedID = shared.None[shared.AccountID]()
	return nil
}

func ewsRequest(t *testing.T) appaccount.ConnectionRequest {
	t.Helper()
	settings, err := appaccount.NewExchangeEwsAccountSettings(
		"https://mail.example.test/EWS/Exchange.asmx",
		"user@example.test",
		"",
		appaccount.EwsAuthBearer,
	)
	if err != nil {
		t.Fatalf("NewExchangeEwsAccountSettings: %v", err)
	}
	input, err := appaccount.NewExchangeEwsConnectionInput(settings, "")
	if err != nil {
		t.Fatalf("NewExchangeEwsConnectionInput: %v", err)
	}
	return appaccount.ExchangeEwsConnectionRequest(input)
}

func calendarTestFixtures(t *testing.T, accountID shared.AccountID) (
	domaincalendar.ViewReference,
	domaincalendar.EventCreation,
	domaincalendar.Occurrence,
	domaincalendar.VersionedEvent,
	domaincalendar.EventUpdate,
) {
	t.Helper()
	start := time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC)
	end := time.Date(2030, 1, 14, 0, 0, 0, 0, time.UTC)
	vr, _ := domaincalendar.NewViewRange(start, end, domaincalendar.DateOf(start), domaincalendar.DateOf(end))
	view := domaincalendar.NewViewReference(accountID, vr)
	tz, _ := domaincalendar.NewTimeZoneID("UTC")
	ls, _ := domaincalendar.NewLocalDateTime(domaincalendar.DateOf(start), 9, 0, 0)
	le, _ := domaincalendar.NewLocalDateTime(domaincalendar.DateOf(start), 10, 0, 0)
	draft, _ := domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
		Subject: "Meeting", LocalStart: ls, LocalEnd: le, TimeZone: tz,
		Start: time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC),
		End:   time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC),
	})
	creation, _ := domaincalendar.NewEventCreation(view, draft)
	occ := applicationtest.CreatedOccurrence(creation, "evt-1")
	versioned := applicationtest.Versioned(occ)
	updDraft, _ := domaincalendar.NewTimedEventUpdateDraft(
		"Updated",
		time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC),
		time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC),
	)
	update, _ := domaincalendar.NewEventUpdate(versioned, updDraft)
	return view, creation, occ, versioned, update
}

func TestRouter_UnconnectedAndSingleAccountSelection(t *testing.T) {
	t.Parallel()

	graphID := applicationtest.AccountID("graph-1")
	ewsID := applicationtest.AccountID("ews-1")
	graph := newFakeBackend(appaccount.ProviderMicrosoftGraph, graphID, domainaccount.FullAccessCapabilities())
	ews := newFakeBackend(appaccount.ProviderExchangeEws, ewsID, domainaccount.NewCapabilities(
		domainaccount.FullMailCapabilities(),
		domainaccount.ViewOnlyCalendarCapabilities(),
	))

	r := router.NewAccountProviderRouter(graph, ews, true)

	// Unconnected state fails closed.
	if _, err := r.MailCapabilities(context.Background(), graphID); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("MailCapabilities while unconnected = %v, want ErrSignInRequired", err)
	}
	if _, err := r.CalendarCapabilities(context.Background()); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("CalendarCapabilities while unconnected = %v, want ErrSignInRequired", err)
	}
	if _, err := r.ReauthorizeAccount(context.Background(), graphID, appaccount.PermissionCurrent, nil); !errors.Is(err, appaccount.ErrAccountNotConnected) {
		t.Fatalf("ReauthorizeAccount while unconnected = %v, want ErrAccountNotConnected", err)
	}

	// Connect EWS and verify Graph cannot replace active EWS account.
	ews.discoveryRes = appaccount.ExchangeEwsDiscoveryResult{
		Kind:     appaccount.DiscoveryEndpoint,
		Endpoint: "https://mail.example.test/EWS/Exchange.asmx",
	}
	disc, err := r.DiscoverExchangeEwsEndpoint(context.Background(), appaccount.StartEwsDiscovery("user@example.test"))
	if err != nil || disc.Endpoint != ews.discoveryRes.Endpoint {
		t.Fatalf("DiscoverExchangeEwsEndpoint = (%v, %v)", disc, err)
	}

	conn, err := r.ConnectAccount(context.Background(), ewsRequest(t), nil)
	if err != nil || conn.ProviderKind != appaccount.ProviderExchangeEws {
		t.Fatalf("ConnectAccount(EWS) = (%v, %v)", conn, err)
	}
	if kind, ok := r.ActiveProviderKind(); !ok || kind != appaccount.ProviderExchangeEws {
		t.Fatalf("ActiveProviderKind = (%v, %t)", kind, ok)
	}
	if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appaccount.ErrAccountAlreadyConnected) {
		t.Fatalf("ConnectAccount(Graph) while EWS active = %v, want ErrAccountAlreadyConnected", err)
	}
	if graph.CallLog.Count("ConnectAccount") != 0 {
		t.Fatal("refused Graph connect reached Graph backend")
	}

	// Account mismatch is refused before reaching EWS backend.
	if _, err := r.ListFolders(context.Background(), graphID); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("ListFolders(wrong account) = %v, want ErrAccountMismatch", err)
	}
	if ews.MailProvider.Count("ListFolders") != 0 {
		t.Fatal("mismatched account reached EWS backend")
	}

	// SignOut clears active provider and allows Graph connect.
	if err := r.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if _, ok := r.ActiveProviderKind(); ok {
		t.Fatal("ActiveProviderKind still set after SignOut")
	}

	graphConn, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil)
	if err != nil || graphConn.ProviderKind != appaccount.ProviderMicrosoftGraph {
		t.Fatalf("ConnectAccount(Graph) = (%v, %v)", graphConn, err)
	}
}

func TestRouter_RestorePrecedenceAndMicrosoft365Availability(t *testing.T) {
	t.Parallel()

	t.Run("microsoft365Available=false blocks Graph connect and reauthorize", func(t *testing.T) {
		t.Parallel()

		graphID := applicationtest.AccountID("graph-1")
		ewsID := applicationtest.AccountID("ews-1")
		graph := newFakeBackend(appaccount.ProviderMicrosoftGraph, graphID, domainaccount.FullAccessCapabilities())
		ews := newFakeBackend(appaccount.ProviderExchangeEws, ewsID, domainaccount.FullAccessCapabilities())

		r := router.NewAccountProviderRouter(graph, ews, false)
		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appshared.ErrServiceUnavailable) {
			t.Fatalf("ConnectAccount(Graph) with m365 disabled = %v, want ErrServiceUnavailable", err)
		}

		// Restore still works for a saved Graph credential, while Reauthorize respects m365 availability.
		graph.savedID = shared.Some(graphID)
		restored, found, err := r.RestoreAccount(context.Background())
		if err != nil || !found || restored.ProviderKind != appaccount.ProviderMicrosoftGraph {
			t.Fatalf("RestoreAccount(Graph) = (%v, %t, %v)", restored, found, err)
		}
		if _, err := r.ReauthorizeAccount(context.Background(), graphID, appaccount.PermissionSendMail, nil); !errors.Is(err, appshared.ErrServiceUnavailable) {
			t.Fatalf("ReauthorizeAccount with m365 disabled = %v, want ErrServiceUnavailable", err)
		}
	})

	t.Run("restore selects EWS first when EWS has saved credential, else Graph", func(t *testing.T) {
		t.Parallel()

		graphID := applicationtest.AccountID("graph-1")
		ewsID := applicationtest.AccountID("ews-1")
		graph := newFakeBackend(appaccount.ProviderMicrosoftGraph, graphID, domainaccount.FullAccessCapabilities())
		ews := newFakeBackend(appaccount.ProviderExchangeEws, ewsID, domainaccount.FullAccessCapabilities())

		ews.savedID = shared.Some(ewsID)
		graph.savedID = shared.Some(graphID)

		r := router.NewAccountProviderRouter(graph, ews, true)
		acc, found, err := r.RestoreAccount(context.Background())
		if err != nil || !found || acc.ProviderKind != appaccount.ProviderExchangeEws {
			t.Fatalf("RestoreAccount = (%v, %t, %v), want EWS", acc, found, err)
		}
		if graph.CallLog.Count("RestoreAccount") != 0 {
			t.Fatal("Graph RestoreAccount called despite saved EWS credential")
		}
	})

	t.Run("rejects mismatched ProviderKind returned by backend", func(t *testing.T) {
		t.Parallel()

		graphID := applicationtest.AccountID("graph-1")
		spoofed := newFakeBackend(appaccount.ProviderExchangeEws, graphID, domainaccount.FullAccessCapabilities())
		r := router.NewAccountProviderRouter(spoofed, nil, true)

		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); !errors.Is(err, appshared.ErrInvalidResponse) {
			t.Fatalf("spoofed ProviderKind err = %v, want ErrInvalidResponse", err)
		}
		if _, ok := r.ActiveProviderKind(); ok {
			t.Fatal("spoofed ProviderKind became active")
		}
	})
}

func TestRouter_ExplicitCapabilityGatingBeforeDispatch(t *testing.T) {
	t.Parallel()

	accountID := applicationtest.AccountID("cap-acct")
	folderID, _ := shared.NewFolderID("inbox")
	destFolderID, _ := shared.NewFolderID("archive")
	srcFolder := domainmail.NewFolderReference(accountID, folderID)
	destFolder := domainmail.NewFolderReference(accountID, destFolderID)
	msgID := applicationtest.MessageID("m1")
	recip, _ := domainmail.ParseRecipient("a@example.test")
	subj, _ := domainmail.ParseSubject("Subject")
	draft := domainmail.NewDraft(recip, subj, "Body")
	replySrc := domainmail.NewReplySource(srcFolder, msgID)
	replyDraft := domainmail.NewReplyDraft(replySrc, "Reply")
	replyAllRecipients, _ := domainmail.NewReplyAllRecipients([]domainmail.Recipient{recip}, nil)
	replyAllDraft := domainmail.NewReplyAllDraft(replySrc, replyAllRecipients, domainmail.NewPlainTextBody("All"))
	recips, _ := domainmail.NewRecipients([]domainmail.Recipient{recip})
	fwdDraft := domainmail.NewForwardDraft(replySrc, recips, domainmail.NewPlainTextBody("Fwd"))
	fwdSubmission := fwdDraft.Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("src")))
	folderName, _ := domainmail.NewFolderDisplayName("NewFolder")
	view, creation, occ, versioned, update := calendarTestFixtures(t, accountID)

	t.Run("read-only mail and disabled calendar allow mail reads and refuse all writes and calendar ops", func(t *testing.T) {
		t.Parallel()

		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID, domainaccount.ReadOnlyMailCapabilities())
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatalf("ConnectAccount: %v", err)
		}

		// Mail reads still work.
		if _, err := r.ListFolders(context.Background(), accountID); err != nil {
			t.Fatalf("ListFolders on read-only mail err = %v", err)
		}

		// All mail writes and calendar reads/writes are refused BEFORE hitting backend.
		refused := []struct {
			name string
			fn   func() error
		}{
			{"CreateFolder", func() error {
				_, e := r.CreateFolder(context.Background(), accountID, appmail.FolderCreateRequest{DisplayName: folderName})
				return e
			}},
			{"RenameFolder", func() error {
				_, e := r.RenameFolder(context.Background(), accountID, appmail.FolderRenameRequest{Folder: srcFolder, DisplayName: folderName}, srcFolder)
				return e
			}},
			{"MoveFolder", func() error {
				_, e := r.MoveFolder(context.Background(), accountID, appmail.FolderMoveRequest{Folder: srcFolder, Destination: destFolder})
				return e
			}},
			{"SetMessageReadState", func() error {
				_, e := r.SetMessageReadState(context.Background(), srcFolder, msgID, domainmail.ReadStateRead)
				return e
			}},
			{"MarkFolderRead", func() error { _, e := r.MarkFolderRead(context.Background(), srcFolder); return e }},
			{"SetMessageFollowUpFlagStatus", func() error {
				_, e := r.SetMessageFollowUpFlagStatus(context.Background(), srcFolder, msgID, domainmail.FollowUpFlagged)
				return e
			}},
			{"MoveMessage", func() error { _, e := r.MoveMessage(context.Background(), srcFolder, msgID, destFolder); return e }},
			{"CopyMessage", func() error { _, e := r.CopyMessage(context.Background(), srcFolder, msgID, destFolder); return e }},
			{"SetJunkStatus", func() error {
				_, e := r.SetJunkStatus(context.Background(), srcFolder, msgID, domainmail.JunkStatusJunk, destFolderID)
				return e
			}},
			{"SendMail", func() error { return r.SendMail(context.Background(), accountID, draft) }},
			{"ReplyToMessage", func() error { return r.ReplyToMessage(context.Background(), accountID, replyDraft) }},
			{"ReadForwardSourceText", func() error { _, e := r.ReadForwardSourceText(context.Background(), accountID, replySrc); return e }},
			{"CreateReplyAllDraft", func() error { _, e := r.CreateReplyAllDraft(context.Background(), accountID, replyAllDraft); return e }},
			{"CreateForwardDraft", func() error { _, e := r.CreateForwardDraft(context.Background(), accountID, fwdSubmission); return e }},
			{"SendDraft", func() error { return r.SendDraft(context.Background(), accountID, msgID) }},
			{"CalendarDeltaPage", func() error {
				_, e := r.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]())
				return e
			}},
			{"CalendarViewSnapshot", func() error { _, e := r.CalendarViewSnapshot(context.Background(), view); return e }},
			{"CreateEvent", func() error { _, e := r.CreateEvent(context.Background(), creation); return e }},
			{"RecoverEventCreation", func() error { _, e := r.RecoverEventCreation(context.Background(), creation); return e }},
			{"LoadVersionedEvent", func() error { _, e := r.LoadVersionedEvent(context.Background(), occ); return e }},
			{"UpdateEvent", func() error { _, e := r.UpdateEvent(context.Background(), update); return e }},
			{"DeleteEvent", func() error { return r.DeleteEvent(context.Background(), versioned) }},
		}

		for _, tc := range refused {
			err := tc.fn()
			if !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("%s err = %v, want ErrUnsupportedOperation", tc.name, err)
			}
			if backend.MailProvider.Count(tc.name) != 0 || backend.CalendarProvider.Count(tc.name) != 0 {
				t.Fatalf("%s reached backend despite missing capability", tc.name)
			}
		}
	})

	t.Run("view-only calendar allows view reads and refuses calendar writes before dispatch", func(t *testing.T) {
		t.Parallel()

		ewsCaps := domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.ViewOnlyCalendarCapabilities())
		ews := newFakeBackend(appaccount.ProviderExchangeEws, accountID, ewsCaps)
		r := router.NewAccountProviderRouter(nil, ews, false)
		if _, err := r.ConnectAccount(context.Background(), ewsRequest(t), nil); err != nil {
			t.Fatalf("ConnectAccount: %v", err)
		}

		if _, err := r.CalendarViewSnapshot(context.Background(), view); err != nil {
			t.Fatalf("CalendarViewSnapshot err = %v", err)
		}
		if _, err := r.LoadVersionedEvent(context.Background(), occ); err != nil {
			t.Fatalf("LoadVersionedEvent err = %v", err)
		}

		for _, tc := range []struct {
			name string
			fn   func() error
		}{
			{"CreateEvent", func() error { _, e := r.CreateEvent(context.Background(), creation); return e }},
			{"RecoverEventCreation", func() error { _, e := r.RecoverEventCreation(context.Background(), creation); return e }},
			{"UpdateEvent", func() error { _, e := r.UpdateEvent(context.Background(), update); return e }},
			{"DeleteEvent", func() error { return r.DeleteEvent(context.Background(), versioned) }},
		} {
			if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("%s on view-only calendar err = %v, want ErrUnsupportedOperation", tc.name, err)
			}
			if ews.CalendarProvider.Count(tc.name) != 0 {
				t.Fatalf("%s reached EWS backend on view-only calendar", tc.name)
			}
		}
	})
}

func TestRouter_IntegrationWithRealGraphProvider(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/organizations/oauth2/v2.0/token":
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"tok-int","refresh_token":"rt-int"}`))
		case "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"acct-int","displayName":"Router Integration"}`))
		case "/v1.0/me/mailFolders":
			_, _ = w.Write([]byte(`{"value":[{"id":"inbox","displayName":"Inbox","isHidden":false}]}`))
		case "/v1.0/me/mailFolders/inbox/childFolders":
			_, _ = w.Write([]byte(`{"value":[]}`))
		case "/v1.0/me/mailFolders/inbox/messages":
			_, _ = w.Write([]byte(`{"value":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	authURL, _ := url.Parse(srv.URL + "/organizations/oauth2/v2.0/authorize")
	tokenURL, _ := url.Parse(srv.URL + "/organizations/oauth2/v2.0/token")
	meURL, _ := url.Parse(srv.URL + "/v1.0/me")
	clientID, _ := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	cfg, _ := config.NewClientConfig(clientID, config.EphemeralCallbackPort(), config.Endpoints{
		Authorization: authURL, Token: tokenURL, GraphMe: meURL,
	})
	authority, _ := transport.NewLoopbackAuthorityFromProfileEndpoint(meURL)

	secrets := crypto.NewFakeSecretStore()
	credStore, _ := auth.NewCredentialStore(secrets, "")
	acctID, _ := shared.NewAccountID("acct-int")
	rt, _ := auth.NewRefreshToken("rt-seed")
	_ = credStore.Save(auth.VerifiedIdentity(acctID), rt)

	graphProv, err := msgraphprovider.NewWithAuthority(cfg, authority, msgraphprovider.Dependencies{
		Secrets:    secrets,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewWithAuthority: %v", err)
	}
	defer func() { _ = graphProv.Close() }()

	r := router.NewAccountProviderRouter(graphProv, nil, true)
	restored, found, err := r.RestoreAccount(context.Background())
	if err != nil || !found || restored.Profile.ID() != acctID {
		t.Fatalf("RestoreAccount = (%v, %t, %v)", restored, found, err)
	}
	folders, err := r.ListFolders(context.Background(), acctID)
	if err != nil || len(folders) != 1 {
		t.Fatalf("ListFolders = (%v, %v)", folders, err)
	}
	// MarkFolderRead is advertised by GraphMailActions(), so the router dispatches it to the provider.
	inboxID, _ := shared.NewFolderID("inbox")
	inboxRef := domainmail.NewFolderReference(acctID, inboxID)
	report, err := r.MarkFolderRead(context.Background(), inboxRef)
	if err != nil || report.Kind() != appmail.MarkFolderReadNoUnread {
		t.Fatalf("MarkFolderRead via router = (%+v, %v), want no-unread report", report, err)
	}
}
