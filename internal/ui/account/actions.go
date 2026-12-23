package account

import (
	"context"
	"strings"

	appaccount "einfach-mail/internal/application/account"
	domainshared "einfach-mail/internal/domain/shared"
)

// StartRestore initiates an asynchronous restore of any saved account.
func (v *View) StartRestore() {
	if v.services.Workflow == nil || v.busy {
		return
	}
	workflow := v.services.Workflow
	v.commit(func() {
		v.busy = true
		v.status = Status{Kind: StatusRestoring}
		v.cacheRemovalError = nil
		if v.hooks.OnRestoreStarted != nil {
			v.hooks.OnRestoreStarted()
		}
	})
	go func() {
		acc, found, err := workflow.RestoreAccount(context.Background())
		v.postUI(func() {
			v.busy = false
			switch {
			case err != nil:
				v.status = Status{
					Kind:                 StatusFailed,
					Error:                err,
					SavedCredentialState: CredentialMayExist,
				}
			case found:
				v.ewsForm = nil
				v.status = Status{Kind: StatusConnected, Account: &acc}
			default:
				v.status = Status{Kind: StatusDisconnected}
			}
		})
	}()
}

// ConnectMicrosoft365 begins an OAuth PKCE Microsoft 365 sign-in.
func (v *View) ConnectMicrosoft365() {
	v.commit(func() { v.beginConnect(appaccount.Microsoft365ConnectionRequest()) })
}

// CancelConnect requests cancellation of an in-flight sign-in.
func (v *View) CancelConnect() {
	if v.status.Kind != StatusConnecting || v.status.Cancellation == nil {
		return
	}
	v.commit(func() {
		v.status.Cancellation.Cancel()
		v.status = Status{
			Kind:         StatusCancellingConnect,
			Cancellation: v.status.Cancellation,
		}
	})
}

// OpenEwsForm opens the Exchange Server EWS configuration form when disconnected.
func (v *View) OpenEwsForm() {
	if v.busy || !v.allowsConnect() {
		return
	}
	v.commit(func() {
		v.ewsFormSession++
		v.ewsForm = newEwsFormState(v.ewsFormSession)
	})
}

// CancelEwsForm cancels any active connection/discovery and closes the EWS form,
// wiping the password field from state.
func (v *View) CancelEwsForm() { v.commit(v.cancelEwsForm) }

func (v *View) cancelEwsForm() {
	if v.status.Kind == StatusConnecting {
		v.CancelConnect()
		return
	}
	if v.status.Kind == StatusCancellingConnect {
		return
	}
	if v.ewsForm != nil && v.ewsForm.DiscoveryStatus == DiscoveryConfirmation && v.ewsForm.Confirmation != nil {
		v.CancelEwsDiscovery()
	}
	v.cancelDiscoveryInFlight()
	v.wipeAndCloseEwsForm()
}

func (v *View) wipeAndCloseEwsForm() {
	if v.ewsForm != nil {
		v.ewsForm.Password = ""
		v.ewsForm.inputs.password.Set("")
		v.ewsForm.PendingEndpoint = ""
		v.ewsForm.DiscoveredEndpoint = ""
		v.ewsForm.approvedOrigins = nil
		v.ewsForm.secretSession++
		v.ewsForm = nil
	}
}

func (v *View) cancelDiscoveryInFlight() {
	v.discoveryGen++
	if v.discoveryCancel != nil {
		v.discoveryCancel()
		v.discoveryCancel = nil
	}
	v.busy = false
}

// ConnectEws connects with the manual endpoint under Advanced when one is
// entered, and otherwise discovers the EWS endpoint from the mailbox and the
// optional mail server before connecting.
func (v *View) ConnectEws() { v.commit(v.connectEws) }

func (v *View) connectEws() {
	f := v.ewsForm
	if f == nil || v.busy || !v.allowsConnect() || f.DiscoveryStatus.isBusy() || f.DiscoveryStatus.isConfirming() {
		return
	}
	f.DiscoveryStatus = DiscoveryIdle
	f.DiscoveryError = ""
	if strings.TrimSpace(f.ManualEndpoint) != "" {
		v.connectWithEndpoint(f.ManualEndpoint)
		return
	}
	v.startEwsAutodiscovery()
}

// startEwsAutodiscovery validates the identity and the mail server without any
// network call, then starts Autodiscover forwarding challenge-gated credentials.
func (v *View) startEwsAutodiscovery() {
	f := v.ewsForm
	mailbox := strings.TrimSpace(f.MailboxAddress)
	username := strings.TrimSpace(f.Username)
	if err := appaccount.ValidateExchangeEwsConnectIdentity(mailbox, username, f.Password, f.AuthScheme); err != nil {
		v.failEwsConnect(err)
		return
	}
	seed, seedOrigin, err := appaccount.NormalizeExchangeEwsDiscoverySeed(f.MailServer)
	if err != nil {
		f.DiscoveryStatus = DiscoveryFailed
		f.DiscoveryError = OperationErrorMessage(err)
		return
	}
	at := strings.LastIndex(mailbox, "@")
	if at < 0 || at == len(mailbox)-1 {
		v.failEwsConnect(appaccount.ErrInvalidConnectionDetails)
		return
	}
	domain := strings.ToLower(mailbox[at+1:])
	f.approvedOrigins = map[string]bool{domain: true, "autodiscover." + domain: true}
	if seedOrigin != "" {
		f.approvedOrigins[seedOrigin] = true
	}
	seedURL := ""
	if seed != nil {
		seedURL = seed.String()
	}
	if username != "" && f.Password != "" && f.AuthScheme != appaccount.EwsAuthBearer {
		creds, err := appaccount.NewExchangeEwsDiscoveryCredentials(username, f.Password, f.AuthScheme)
		if err != nil {
			f.DiscoveryStatus = DiscoveryFailed
			f.DiscoveryError = OperationErrorMessage(err)
			return
		}
		v.runEwsDiscovery(appaccount.StartEwsDiscoveryWithCredentials(mailbox, creds).WithSeedURL(seedURL))
		return
	}
	v.runEwsDiscovery(appaccount.StartEwsDiscovery(mailbox).WithSeedURL(seedURL))
}

// connectWithEndpoint validates endpoint and the form identity, then connects.
func (v *View) connectWithEndpoint(endpoint string) {
	f := v.ewsForm
	settings, err := appaccount.NewExchangeEwsAccountSettings(endpoint, f.MailboxAddress, f.Username, f.AuthScheme)
	if err != nil {
		v.failEwsConnect(err)
		return
	}
	input, err := appaccount.NewExchangeEwsConnectionInput(settings, f.Password)
	if err != nil {
		v.failEwsConnect(err)
		return
	}
	v.beginConnect(appaccount.ExchangeEwsConnectionRequest(input))
}

// failEwsConnect reports input that was refused before any network call.
func (v *View) failEwsConnect(err error) {
	v.status = Status{Kind: StatusFailed, Error: err, SavedCredentialState: CredentialAbsent}
}

// ApproveEwsDiscovery continues Autodiscover after the user approves the pending destination URL.
func (v *View) ApproveEwsDiscovery() {
	if v.ewsForm == nil || v.ewsForm.DiscoveryStatus != DiscoveryConfirmation || v.ewsForm.Confirmation == nil {
		return
	}
	v.commit(func() {
		conf := *v.ewsForm.Confirmation
		v.ewsForm.Confirmation = nil
		v.ewsForm.approveOrigin(conf.Destination())
		v.runEwsDiscovery(appaccount.ContinueEwsDiscovery(conf))
	})
}

// ApproveEwsEndpointConfirmation connects to the discovered endpoint the user approved.
func (v *View) ApproveEwsEndpointConfirmation() {
	f := v.ewsForm
	if f == nil || f.DiscoveryStatus != DiscoveryConfirmEndpoint || f.PendingEndpoint == "" {
		return
	}
	v.commit(func() {
		endpoint := f.PendingEndpoint
		f.PendingEndpoint = ""
		f.approveOrigin(endpoint)
		f.DiscoveryStatus = DiscoveryIdle
		v.connectWithEndpoint(endpoint)
	})
}

// CancelEwsEndpointConfirmation declines the discovered endpoint without connecting.
func (v *View) CancelEwsEndpointConfirmation() {
	f := v.ewsForm
	if f == nil || f.DiscoveryStatus != DiscoveryConfirmEndpoint {
		return
	}
	v.commit(func() {
		f.PendingEndpoint = ""
		f.DiscoveryStatus = DiscoveryIdle
	})
}

// CancelEwsDiscovery cancels the pending Autodiscover confirmation without contacting its host.
func (v *View) CancelEwsDiscovery() {
	if v.ewsForm == nil || v.ewsForm.DiscoveryStatus != DiscoveryConfirmation || v.ewsForm.Confirmation == nil {
		return
	}
	v.commit(v.cancelConfirmation)
}

// cancelConfirmation tells the workflow that the destination awaiting approval
// was declined.
func (v *View) cancelConfirmation() {
	conf := *v.ewsForm.Confirmation
	v.ewsForm.Confirmation = nil
	if v.services.Workflow == nil {
		v.ewsForm.DiscoveryStatus = DiscoveryIdle
		return
	}
	workflow := v.services.Workflow
	v.discoveryGen++
	gen := v.discoveryGen
	v.ewsForm.DiscoveryStatus = DiscoveryCancelling
	v.busy = true
	go func() {
		_, _ = workflow.DiscoverExchangeEwsEndpoint(context.Background(), appaccount.CancelEwsDiscovery(conf))
		v.postUI(func() {
			if gen != v.discoveryGen {
				return
			}
			v.busy = false
			if v.ewsForm != nil {
				v.ewsForm.DiscoveryStatus = DiscoveryIdle
			}
		})
	}()
}

func (v *View) runEwsDiscovery(req appaccount.ExchangeEwsDiscoveryRequest) {
	if v.services.Workflow == nil || v.ewsForm == nil {
		return
	}
	workflow := v.services.Workflow
	ctx, cancel := context.WithCancel(context.Background())
	v.discoveryGen++
	gen := v.discoveryGen
	v.discoveryCancel = cancel
	v.busy = true
	v.ewsForm.DiscoveryStatus = DiscoverySearching
	go func() {
		defer cancel()
		res, err := workflow.DiscoverExchangeEwsEndpoint(ctx, req)
		v.postUI(func() {
			if gen != v.discoveryGen {
				return
			}
			v.busy = false
			v.discoveryCancel = nil
			v.applyDiscoveryResult(res, err)
		})
	}()
}

func (v *View) applyDiscoveryResult(res appaccount.ExchangeEwsDiscoveryResult, err error) {
	f := v.ewsForm
	if f == nil {
		return
	}
	if err != nil {
		f.failDiscovery(err)
		return
	}
	switch res.Kind {
	case appaccount.DiscoveryEndpoint:
		f.DiscoveredEndpoint = res.Endpoint
		origin, ok := appaccount.ExchangeEwsOriginKey(res.Endpoint)
		switch {
		case !ok:
			f.failDiscovery(appaccount.ErrAutodiscoverFailed)
		case f.approvedOrigins[origin]:
			f.DiscoveryStatus = DiscoveryIdle
			f.DiscoveryError = ""
			v.connectWithEndpoint(res.Endpoint)
		default:
			f.PendingEndpoint = res.Endpoint
			f.DiscoveryStatus = DiscoveryConfirmEndpoint
			f.DiscoveryError = ""
		}
	case appaccount.DiscoveryConfirmationRequired:
		conf := res.Confirmation
		f.Confirmation = &conf
		f.DiscoveryStatus = DiscoveryConfirmation
		f.DiscoveryError = ""
	case appaccount.DiscoveryCancelled:
		f.DiscoveryStatus = DiscoveryIdle
		f.DiscoveryError = ""
	default:
		f.failDiscovery(appaccount.ErrAutodiscoverFailed)
	}
}

func (v *View) allowsConnect() bool {
	return v.status.Kind == StatusDisconnected ||
		(v.status.Kind == StatusFailed && v.status.SavedCredentialState == CredentialAbsent)
}

func (v *View) beginConnect(req appaccount.ConnectionRequest) {
	if v.services.Workflow == nil || v.busy || !v.allowsConnect() {
		return
	}
	workflow := v.services.Workflow
	cancellation := appaccount.NewOperationCancellation()
	v.busy = true
	v.cacheRemovalError = nil
	v.status = Status{
		Kind:         StatusConnecting,
		Cancellation: cancellation,
	}
	go func() {
		acc, err := workflow.ConnectAccount(context.Background(), req, cancellation)
		v.postUI(func() {
			v.busy = false
			if err != nil {
				savedState := savedCredentialAfterError(err)
				if savedState == CredentialMayExist {
					v.wipeAndCloseEwsForm()
				}
				v.status = Status{
					Kind:                 StatusFailed,
					Error:                err,
					SavedCredentialState: savedState,
				}
				return
			}
			v.wipeAndCloseEwsForm()
			v.status = Status{Kind: StatusConnected, Account: &acc}
		})
	}()
}

// PreparePermissionReview opens the incremental permission review prompt for the active account.
func (v *View) PreparePermissionReview(request appaccount.PermissionRequest) {
	profile, ok := v.status.connectedProfile()
	if v.workspaceOpening || !ok {
		return
	}
	if !profile.Capabilities().CanReviewWritePermission() {
		return
	}
	v.commit(func() {
		reqCopy := request
		v.pendingPermissionReview = &reqCopy
	})
}

// ContinuePermissionReview starts the browser-based reauthorization flow for the pending permission.
func (v *View) ContinuePermissionReview() {
	if v.pendingPermissionReview == nil || v.services.Workflow == nil || v.busy {
		return
	}
	req := *v.pendingPermissionReview
	acc, ok := v.status.connectedAccount()
	if !ok {
		return
	}
	if !acc.Profile.Capabilities().CanReviewWritePermission() {
		return
	}
	workflow := v.services.Workflow
	cancellation := appaccount.NewOperationCancellation()
	v.commit(func() {
		v.pendingPermissionReview = nil
		v.busy = true
		v.status = Status{
			Kind:         StatusReauthorizing,
			Account:      &acc,
			Cancellation: cancellation,
		}
	})
	go func() {
		updated, err := workflow.ReauthorizeAccount(context.Background(), acc.Profile.ID(), req, cancellation)
		v.postUI(func() {
			v.busy = false
			if err != nil {
				reqCopy := req
				v.pendingPermissionReview = &reqCopy
				v.status = Status{
					Kind:    StatusReauthorizationFailed,
					Account: &acc,
					Error:   err,
				}
				return
			}
			v.status = Status{Kind: StatusConnected, Account: &updated}
		})
	}()
}

// CancelPermissionReview dismisses the pending permission review prompt.
func (v *View) CancelPermissionReview() {
	v.commit(func() { v.pendingPermissionReview = nil })
}

// CancelReauthorization requests cancellation of an active permission review.
func (v *View) CancelReauthorization() {
	if v.status.Kind != StatusReauthorizing || v.status.Cancellation == nil {
		return
	}
	v.commit(func() {
		v.status.Cancellation.Cancel()
		v.status = Status{
			Kind:         StatusCancellingReauthorization,
			Account:      v.status.Account,
			Cancellation: v.status.Cancellation,
		}
	})
}

// RequestSignOut notifies the owning workspace (if hooked) or runs sign-out directly.
func (v *View) RequestSignOut() {
	if v.hooks.OnSignOutRequest != nil {
		v.hooks.OnSignOutRequest()
		return
	}
	v.SignOut(nil)
}

func (v *View) canSignOut() bool {
	if v.status.savedCredentialState() == CredentialAbsent || v.workspaceOpening || v.busy {
		return false
	}
	switch v.status.Kind {
	case StatusConnecting,
		StatusCancellingConnect,
		StatusReauthorizing,
		StatusCancellingReauthorization,
		StatusSigningOut:
		return false
	default:
		return true
	}
}

type signOutPhase int

const (
	signOutPhaseIdentity signOutPhase = iota
	signOutPhaseCacheRemoval
	signOutPhaseCredentialRemoval
)

type trackedCacheRemover struct {
	inner             appaccount.AccountCacheRemover
	cacheAttempted    bool
	cacheRemoveFailed bool
}

func (t *trackedCacheRemover) RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error {
	t.cacheAttempted = true
	if t.inner == nil {
		t.cacheRemoveFailed = true
		return appaccount.ErrSavedAccountIdentityUnavailable
	}
	err := t.inner.RemoveAccountCache(ctx, accountID)
	if err != nil {
		t.cacheRemoveFailed = true
		return err
	}
	return nil
}

// SignOut removes the saved credential and encrypted cache using session when
// available, retaining the session if any step fails.
func (v *View) SignOut(session appaccount.AccountCacheRemover) {
	if v.services.Workflow == nil || !v.canSignOut() {
		return
	}
	remover := session
	if remover == nil {
		remover = v.services.SessionFactory
	}
	if remover == nil {
		return
	}
	workflow := v.services.Workflow
	prevStatus := v.status
	v.commit(func() {
		v.busy = true
		v.cacheRemovalError = nil
		v.status = Status{
			Kind:    StatusSigningOut,
			Account: prevStatus.Account,
		}
	})
	go func() {
		tracker := &trackedCacheRemover{inner: remover}
		err := workflow.RemoveCacheAndSignOut(context.Background(), tracker)
		phase := signOutPhaseIdentity
		if err != nil {
			switch {
			case !tracker.cacheAttempted:
				phase = signOutPhaseIdentity
			case tracker.cacheRemoveFailed:
				phase = signOutPhaseCacheRemoval
			default:
				phase = signOutPhaseCredentialRemoval
			}
		}
		v.postUI(func() {
			v.busy = false
			v.finishSignOut(prevStatus, phase, err)
		})
	}()
}

func (v *View) finishSignOut(prevStatus Status, phase signOutPhase, err error) {
	disposition := SignOutRetain
	if err == nil {
		v.status = Status{Kind: StatusDisconnected}
		disposition = SignOutRelease
	} else {
		switch phase {
		case signOutPhaseIdentity:
			v.status = Status{
				Kind:                 StatusFailed,
				Error:                err,
				SavedCredentialState: CredentialMayExist,
			}
		case signOutPhaseCacheRemoval:
			v.status = prevStatus
			v.cacheRemovalError = err
		case signOutPhaseCredentialRemoval:
			v.status = Status{
				Kind:    StatusSignOutFailed,
				Account: prevStatus.Account,
				Error:   err,
			}
		}
	}
	if v.hooks.OnSignOutFinished != nil {
		v.hooks.OnSignOutFinished(disposition)
	}
}
