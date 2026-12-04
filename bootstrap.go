package main

import (
	"fmt"
	"os"
	"strings"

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
	uimail "einfach-mail/internal/ui/mail"
	"einfach-mail/internal/ui/workspace"
)

const (
	envEntraClientID     = "EINFACH_MAIL_ENTRA_CLIENT_ID"
	envEntraCallbackPort = "EINFACH_MAIL_ENTRA_CALLBACK_PORT"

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
		p, err := msgraphprovider.NewUnconfigured(deps)
		return p, uiaccount.SetupIssueMissingClientID, err
	}
	clientID, err := domainshared.ParseUUID(strings.TrimSpace(rawClientID))
	if err != nil {
		p, uncfgErr := msgraphprovider.NewUnconfigured(deps)
		return p, uiaccount.SetupIssueInvalidClientID, uncfgErr
	}

	rawPort, hasPort := lookup(envEntraCallbackPort)
	if !hasPort {
		p, uncfgErr := msgraphprovider.NewUnconfigured(deps)
		return p, uiaccount.SetupIssueMissingCallbackPort, uncfgErr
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
	workflow := appaccount.NewAccountWorkflow(accountRouter)
	sessionFactory := appaccount.NewAccountSessionFactory(accountRouter, cacheFactory)
	settingsStore := newAppearanceSettingsAdapter(opts.AppearanceSettingsPath)

	ws := workspace.NewWorkspace(workspace.Options{
		Workflow:               workflow,
		SessionFactory:         sessionFactory,
		Microsoft365SetupIssue: setupIssue,
		SettingsStore:          settingsStore,
		MailViewFactory:        mailViewFactory,
		CalendarViewFactory:    calendarViewFactory,
		OnVibrancyChange:       opts.OnVibrancyChange,
		SkipInitialRestore:     opts.SkipInitialRestore,
	})

	cleanup := func() {
		_ = coord.Close()
	}
	return ws, cleanup, nil
}

func buildPreviewWorkspace(cfg previewConfig, onVibrancyChange func(bool)) *workspace.Workspace {
	return workspace.NewPreviewWorkspace(workspace.PreviewOptions{
		Scenario:            cfg.Scenario,
		InitialDestination:  cfg.InitialDestination,
		InitialSettings:     cfg.InitialSettings,
		MailViewFactory:     mailViewFactory,
		CalendarViewFactory: calendarViewFactory,
		OnVibrancyChange:    onVibrancyChange,
	})
}

func mailViewFactory(args workspace.FeatureViewArgs) workspace.FeaturePane {
	return uimail.NewView(uimail.Options{
		Account:           args.Account,
		Workflow:          args.Session.Mail(),
		RequestPermission: args.RequestPermission,
		PostUI:            args.PostUI,
	})
}

func calendarViewFactory(args workspace.FeatureViewArgs) workspace.FeaturePane {
	return uicalendar.NewView(uicalendar.Options{
		Account:           args.Account,
		Workflow:          args.Session.Calendar(),
		RequestPermission: args.RequestPermission,
		PostUI:            args.PostUI,
	})
}
