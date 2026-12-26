package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	appaccount "einfach-mail/internal/application/account"
	domainshared "einfach-mail/internal/domain/shared"
	persistaccount "einfach-mail/internal/persistence/account"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
	ewsprovider "einfach-mail/internal/providers/ews/provider"
	msgraphconfig "einfach-mail/internal/providers/msgraph/config"
	msgraphprovider "einfach-mail/internal/providers/msgraph/provider"
	"einfach-mail/internal/providers/router"
	"einfach-mail/internal/providers/runtime"
	uiaccount "einfach-mail/internal/ui/account"
	uicalendar "einfach-mail/internal/ui/calendar"
	"einfach-mail/internal/ui/components"
	uicontacts "einfach-mail/internal/ui/contacts"
	uimail "einfach-mail/internal/ui/mail"
	"einfach-mail/internal/ui/workspace"
)

const (
	envEntraClientID     = "EINFACH_MAIL_ENTRA_CLIENT_ID"
	envEntraCallbackPort = "EINFACH_MAIL_ENTRA_CALLBACK_PORT"

	defaultEntraClientID     = "1723f229-0817-4154-912b-f356a6f9b400"
	defaultEntraCallbackPort = "43123"

	defaultWindowWidth  = 1200
	defaultWindowHeight = 800
	minWindowWidth      = 560
	minWindowHeight     = 480
)

type productionOptions struct {
	LookupEnv              func(string) (string, bool)
	Secrets                crypto.SecretStore
	DataRoot               string
	EwsSettingsPath        string
	AppearanceSettingsPath string
	OnVibrancyChange       func(bool)
	SkipInitialRestore     bool
	HTMLRenderer           uimail.HTMLRenderer
	// A nil Notifier shows no notifications.
	Notifier uimail.DesktopNotifier
	// A nil AttachmentFiles disables file operations.
	AttachmentFiles uimail.AttachmentFiles
	WindowControls  workspace.WindowControls
	// A nil PopoutHost leaves out Pop out.
	PopoutHost uimail.PopoutWindowHost
	Updates    *desktopUpdates
}

func configureGraphProvider(
	lookup func(string) (string, bool),
	deps msgraphprovider.Dependencies,
) (*msgraphprovider.Provider, uiaccount.SetupIssue, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	rawClientID, hasClientID := lookup(envEntraClientID)
	if !hasClientID {
		rawClientID = defaultEntraClientID
	}
	clientID, err := domainshared.ParseUUID(strings.TrimSpace(rawClientID))
	if err != nil {
		p, uncfgErr := msgraphprovider.NewUnconfigured(deps)
		return p, uiaccount.SetupIssueInvalidClientID, uncfgErr
	}

	rawPort, hasPort := lookup(envEntraCallbackPort)
	if !hasPort {
		rawPort = defaultEntraCallbackPort
	}
	callbackPort, err := msgraphconfig.ParseRequiredCallbackPortEnv(strings.TrimSpace(rawPort), true)
	if err != nil {
		p, uncfgErr := msgraphprovider.NewUnconfigured(deps)
		return p, uiaccount.SetupIssueInvalidCallbackPort, uncfgErr
	}

	cfg, err := msgraphconfig.NewDesktopClientConfig(clientID, callbackPort, msgraphconfig.MicrosoftEndpoints())
	if err != nil {
		p, uncfgErr := msgraphprovider.NewUnconfigured(deps)
		return p, uiaccount.SetupIssueInvalidClientID, uncfgErr
	}
	p, err := msgraphprovider.New(cfg, deps)
	if err != nil {
		return nil, uiaccount.SetupIssueNone, err
	}
	return p, uiaccount.SetupIssueNone, nil
}

func openEwsSettingsStore(overridePath string) (*persistaccount.ExchangeEwsAccountSettingsStore, error) {
	if overridePath != "" {
		return persistaccount.NewExchangeEwsAccountSettingsStoreAtPath(overridePath)
	}
	return persistaccount.NewExchangeEwsAccountSettingsStore()
}

func buildProductionWorkspace(opts productionOptions) (*workspace.Workspace, func(), error) {
	secrets := opts.Secrets
	if secrets == nil {
		secrets = crypto.NewMyGoSecretStore("")
	}
	coord := runtime.NewCoordinator()
	graphProvider, setupIssue, err := configureGraphProvider(opts.LookupEnv, msgraphprovider.Dependencies{
		Secrets:     secrets,
		Coordinator: coord,
	})
	if err != nil {
		_ = coord.Close()
		return nil, nil, fmt.Errorf("configure Microsoft Graph provider: %w", err)
	}
	graphAvailable := setupIssue == uiaccount.SetupIssueNone

	var ewsProv *ewsprovider.Provider
	ewsStore, ewsErr := openEwsSettingsStore(opts.EwsSettingsPath)
	if ewsErr == nil {
		ewsProv, ewsErr = ewsprovider.NewProvider(ewsprovider.Config{
			Settings: ewsStore,
			Secrets:  secrets,
		})
	}
	if ewsErr != nil && setupIssue == uiaccount.SetupIssueNone {
		setupIssue = uiaccount.SetupIssueExchangeSettingsUnavailable
	}

	cacheFactory, err := persistaccount.NewFactoryWithOptions(store.Options{
		DataRoot: opts.DataRoot,
		Secrets:  secrets,
	})
	if err != nil {
		_ = coord.Close()
		return nil, nil, fmt.Errorf("open persistence factory: %w", err)
	}

	var ewsRouterProv router.Provider
	if ewsProv != nil {
		ewsRouterProv = ewsProv
	}
	accountRouter := router.NewAccountProviderRouter(
		graphProvider,
		ewsRouterProv,
		graphAvailable,
	)
	sessionFactory := appaccount.NewAccountSessionFactory(accountRouter, cacheFactory)
	workflow := sessionFactory.NewAccountWorkflow(accountRouter)
	settingsStore := newAppearanceSettingsAdapter(opts.AppearanceSettingsPath)

	ws := workspace.NewWorkspace(workspace.Options{
		Workflow:               workflow,
		SessionFactory:         sessionFactory,
		Microsoft365SetupIssue: setupIssue,
		SettingsStore:          settingsStore,
		MailViewFactory:        newMailViewFactory(opts.HTMLRenderer, opts.Notifier, opts.AttachmentFiles),
		CalendarViewFactory:    newCalendarViewFactory(nil),
		ContactsViewFactory:    newContactsViewFactory(),
		OnVibrancyChange:       opts.OnVibrancyChange,
		SkipInitialRestore:     opts.SkipInitialRestore,
		OnClearNotifications:   clearNotificationsOf(opts.Notifier),
		WindowControls:         opts.WindowControls,
		PopoutHost:             opts.PopoutHost,
	})

	if opts.Updates != nil {
		if err := opts.Updates.connect(ws, sessionFactory); err != nil {
			_ = coord.Close()
			return nil, nil, err
		}
	}
	cleanup := func() {
		_ = coord.Close()
	}
	return ws, cleanup, nil
}

func buildPreviewWorkspace(
	cfg previewConfig,
	onVibrancyChange func(bool),
	htmlRenderer uimail.HTMLRenderer,
	controls workspace.WindowControls,
	popout uimail.PopoutWindowHost,
) *workspace.Workspace {
	return workspace.NewPreviewWorkspace(workspace.PreviewOptions{
		WindowControls:      controls,
		PopoutHost:          popout,
		Scenario:            cfg.Scenario,
		InitialDestination:  cfg.InitialDestination,
		InitialSettings:     cfg.InitialSettings,
		Now:                 cfg.Now,
		MailViewFactory:     newMailViewFactory(htmlRenderer, nil, nil),
		CalendarViewFactory: newCalendarViewFactory(previewClock(cfg.Now)),
		ContactsViewFactory: newContactsViewFactory(),
		OnVibrancyChange:    onVibrancyChange,
	})
}

func newMailViewFactory(
	htmlRenderer uimail.HTMLRenderer,
	notifier uimail.DesktopNotifier,
	attachmentFiles uimail.AttachmentFiles,
) workspace.MailViewFactory {
	return func(args workspace.FeatureViewArgs) workspace.FeaturePane {
		return uimail.NewView(uimail.Options{
			Account:           args.Account,
			Workflow:          args.Session.Mail(),
			RequestPermission: args.RequestPermission,
			PostUI:            args.PostUI,
			HTMLRenderer:      htmlRenderer,
			Notifier:          notifier,
			NotificationMode:  args.NotificationMode,
			AttachmentFiles:   attachmentFiles,
			InitialComposeTo:  args.InitialComposeTo,

			BuildSidebarToggle: args.BuildSidebarToggle,
			CloseDrawer:        args.CloseDrawer,
			Covered:            args.Covered,
			SetUnread:          args.SetUnread,
			PopoutHost:         args.PopoutHost,
			ModalTitleBar:      args.ModalTitleBar,
			ModalShortcuts:     args.ModalShortcuts,
		})
	}
}

func clearNotificationsOf(notifier uimail.DesktopNotifier) func() {
	if notifier == nil {
		return nil
	}
	return notifier.ClearAll
}

// previewClock keeps the calendar's week and current-time line in step with data
// seeded relative to now. A zero now keeps the system clock.
func previewClock(now time.Time) *components.LocalClock {
	if now.IsZero() {
		return nil
	}
	clock := components.ClockAt(time.Local, now)
	return &clock
}

// newContactsViewFactory builds the read-only Address Book on the session's mail
// workflow, whose cache holds the contacts.
func newContactsViewFactory() workspace.ContactsViewFactory {
	return func(args workspace.FeatureViewArgs) workspace.FeaturePane {
		return uicontacts.NewView(uicontacts.Options{
			Account:  args.Account,
			Workflow: args.Session.Mail(),
			PostUI:   args.PostUI,

			BuildSidebarToggle: args.BuildSidebarToggle,
			CloseDrawer:        args.CloseDrawer,
			OnComposeTo:        args.ComposeTo,
		})
	}
}

// newCalendarViewFactory uses the system clock when clock is nil.
func newCalendarViewFactory(clock *components.LocalClock) workspace.CalendarViewFactory {
	return func(args workspace.FeatureViewArgs) workspace.FeaturePane {
		return uicalendar.NewView(uicalendar.Options{
			Account:           args.Account,
			Workflow:          args.Session.Calendar(),
			RequestPermission: args.RequestPermission,
			PostUI:            args.PostUI,
			Clock:             clock,

			BuildSidebarToggle: args.BuildSidebarToggle,
			CloseDrawer:        args.CloseDrawer,
		})
	}
}
