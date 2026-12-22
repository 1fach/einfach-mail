package provider_test

import (
	"errors"
	"net/http"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

func TestCapabilitiesForVersion_FolderDeleteAndEmptyFollowTheirOperations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		version         wire.Version
		wantDelete      bool
		wantEmptyFolder bool
	}{
		{wire.Exchange2007SP1, true, false},
		{wire.Exchange2010, true, true},
		{wire.Exchange2010SP1, true, true},
		{wire.Exchange2013SP1, true, true},
	}
	for _, tc := range tests {
		mail := provider.CapabilitiesForVersion(tc.version).Mail()
		if got := mail.Supports(domainaccount.MailActionDeleteFolder); got != tc.wantDelete {
			t.Errorf("version %v DeleteFolder = %v, want %v", tc.version, got, tc.wantDelete)
		}
		if got := mail.Supports(domainaccount.MailActionEmptyFolder); got != tc.wantEmptyFolder {
			t.Errorf("version %v EmptyFolder = %v, want %v", tc.version, got, tc.wantEmptyFolder)
		}
	}
}

func deleteFolderResponse(class, code string) string {
	return `<m:DeleteFolderResponse><m:ResponseMessages>` +
		`<m:DeleteFolderResponseMessage ResponseClass="` + class + `"><m:ResponseCode>` + code + `</m:ResponseCode></m:DeleteFolderResponseMessage>` +
		`</m:ResponseMessages></m:DeleteFolderResponse>`
}

// folderWriteScenario runs one write of the named EWS action against a
// synthetic server and returns the bodies it received for that action.
func folderWriteScenario(
	t *testing.T,
	prof serverProfile,
	action string,
	respond func(srv *syntheticEWS) (int, string),
	call func(prov *provider.Provider, accountID domainshared.AccountID) error,
) (error, []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, prof, false, func(got, reqVersion, body string) (int, string) {
		if got != action {
			return base(got, reqVersion, body)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		return respond(srv)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	err := call(prov, accountID)
	mu.Lock()
	defer mu.Unlock()
	return err, append([]string(nil), bodies...)
}

func TestDeleteFolder_SendsOneRecoverableDelete(t *testing.T) {
	t.Parallel()
	err, bodies := folderWriteScenario(t, profile2013SP1, "DeleteFolder",
		func(srv *syntheticEWS) (int, string) {
			return http.StatusOK, srv.envelope(deleteFolderResponse("Success", "NoError"))
		},
		func(prov *provider.Provider, accountID domainshared.AccountID) error {
			return prov.DeleteFolder(t.Context(), accountID, domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "child-id")))
		})
	if err != nil {
		t.Fatalf("DeleteFolder() error = %v", err)
	}
	if len(bodies) != 1 {
		t.Fatalf("DeleteFolder requests = %d, want 1", len(bodies))
	}
	if !containsAll(bodies[0], `DeleteType="MoveToDeletedItems"`, `Id="child-id"`) {
		t.Fatalf("DeleteFolder is not a MoveToDeletedItems of the folder: %s", bodies[0])
	}
	for _, forbidden := range []string{"HardDelete", "SoftDelete"} {
		if containsAll(bodies[0], forbidden) {
			t.Fatalf("a folder delete must stay recoverable, got %s: %s", forbidden, bodies[0])
		}
	}
}

func TestDeleteFolder_Exchange2007SP1IsSupported(t *testing.T) {
	t.Parallel()
	err, bodies := folderWriteScenario(t, profile2007SP1, "DeleteFolder",
		func(srv *syntheticEWS) (int, string) {
			return http.StatusOK, srv.envelope(deleteFolderResponse("Success", "NoError"))
		},
		func(prov *provider.Provider, accountID domainshared.AccountID) error {
			return prov.DeleteFolder(t.Context(), accountID, domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "child-id")))
		})
	if err != nil || len(bodies) != 1 {
		t.Fatalf("DeleteFolder on 2007 SP1: err = %v, requests = %d, want nil and 1", err, len(bodies))
	}
}

func TestDeleteFolder_ClassifiesOutcomesAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		payload func(srv *syntheticEWS) string
		want    error
	}{
		{"access denied is definite", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(deleteFolderResponse("Error", "ErrorAccessDenied")) }, appshared.ErrAccessDenied},
		{"folder not found is definite", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(deleteFolderResponse("Error", "ErrorFolderNotFound")) }, appmail.ErrFolderNotFound},
		{"timeout may follow an applied delete", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(deleteFolderResponse("Error", "ErrorTimeoutExpired")) }, appmail.ErrFolderWriteOutcomeUnknown},
		{"internal server error may follow an applied delete", http.StatusOK,
			func(s *syntheticEWS) string {
				return s.envelope(deleteFolderResponse("Error", "ErrorInternalServerError"))
			}, appmail.ErrFolderWriteOutcomeUnknown},
		{"gateway error after dispatch is uncertain", http.StatusInternalServerError,
			func(*syntheticEWS) string { return "<html>gateway error</html>" }, appmail.ErrFolderWriteOutcomeUnknown},
		{"service unavailable is uncertain", http.StatusServiceUnavailable,
			func(*syntheticEWS) string { return "<html>busy</html>" }, appmail.ErrFolderWriteOutcomeUnknown},
		{"no folder message is uncertain", http.StatusOK,
			func(s *syntheticEWS) string {
				return s.envelope(`<m:DeleteFolderResponse><m:ResponseMessages/></m:DeleteFolderResponse>`)
			}, appmail.ErrFolderWriteOutcomeUnknown},
		{"several folder messages are uncertain", http.StatusOK,
			func(s *syntheticEWS) string {
				one := `<m:DeleteFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:DeleteFolderResponseMessage>`
				return s.envelope(`<m:DeleteFolderResponse><m:ResponseMessages>` + one + one + `</m:ResponseMessages></m:DeleteFolderResponse>`)
			}, appmail.ErrFolderWriteOutcomeUnknown},
		{"truncated body is uncertain", http.StatusOK,
			func(*syntheticEWS) string { return "<not-soap" }, appmail.ErrFolderWriteOutcomeUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err, bodies := folderWriteScenario(t, profile2013SP1, "DeleteFolder",
				func(srv *syntheticEWS) (int, string) { return tc.status, tc.payload(srv) },
				func(prov *provider.Provider, accountID domainshared.AccountID) error {
					return prov.DeleteFolder(t.Context(), accountID, domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "child-id")))
				})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if len(bodies) != 1 {
				t.Fatalf("DeleteFolder requests = %d, want exactly 1: an uncertain delete is never replayed", len(bodies))
			}
		})
	}
}

func TestDeleteFolder_RefusesAnotherAccountBeforeDispatch(t *testing.T) {
	t.Parallel()
	err, bodies := folderWriteScenario(t, profile2013SP1, "DeleteFolder",
		func(srv *syntheticEWS) (int, string) {
			return http.StatusOK, srv.envelope(deleteFolderResponse("Success", "NoError"))
		},
		func(prov *provider.Provider, accountID domainshared.AccountID) error {
			other := otherAccountID(t)
			return prov.DeleteFolder(t.Context(), accountID, domainmail.NewFolderReference(other, applicationtestFolderID(t, "child-id")))
		})
	if !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("error = %v, want ErrAccountMismatch", err)
	}
	if len(bodies) != 0 {
		t.Fatalf("server received %d DeleteFolder request(s) for a foreign folder", len(bodies))
	}
}

func TestEmptyFolderToDeletedItems_SendsOneRecoverableEmptyWithoutSubfolders(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2010SP1, profile2013RTM, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			var report appmail.EmptyFolderReport
			err, bodies := folderWriteScenario(t, prof, "EmptyFolder",
				func(srv *syntheticEWS) (int, string) {
					return http.StatusOK, srv.envelope(emptyFolderResponse("Success", "NoError"))
				},
				func(prov *provider.Provider, accountID domainshared.AccountID) error {
					var err error
					report, err = prov.EmptyFolderToDeletedItems(t.Context(),
						domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "drafts-id")),
						domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "deleted-id")))
					return err
				})
			if err != nil {
				t.Fatalf("EmptyFolderToDeletedItems() error = %v", err)
			}
			if report.Kind() != appmail.EmptyFolderAll {
				t.Fatalf("report kind = %v, want the whole folder emptied", report.Kind())
			}
			if len(bodies) != 1 {
				t.Fatalf("EmptyFolder requests = %d, want 1", len(bodies))
			}
			if !containsAll(bodies[0], `DeleteType="MoveToDeletedItems"`, `DeleteSubFolders="false"`, `Id="drafts-id"`) {
				t.Fatalf("not a recoverable empty without subfolders: %s", bodies[0])
			}
			if containsAll(bodies[0], "HardDelete") || containsAll(bodies[0], `DeleteSubFolders="true"`) {
				t.Fatalf("an empty to Deleted Items must be recoverable and leave subfolders alone: %s", bodies[0])
			}
		})
	}
}

func TestEmptyFolderToDeletedItems_OldServerSendsNothing(t *testing.T) {
	t.Parallel()
	err, bodies := folderWriteScenario(t, profile2007SP1, "EmptyFolder",
		func(srv *syntheticEWS) (int, string) {
			return http.StatusOK, srv.envelope(emptyFolderResponse("Success", "NoError"))
		},
		func(prov *provider.Provider, accountID domainshared.AccountID) error {
			_, err := prov.EmptyFolderToDeletedItems(t.Context(),
				domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "drafts-id")),
				domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "deleted-id")))
			return err
		})
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
	}
	if len(bodies) != 0 {
		t.Fatalf("an Exchange 2007 server received %d EmptyFolder request(s)", len(bodies))
	}
}

func TestEmptyFolderToDeletedItems_ClassifiesOutcomesAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		payload func(srv *syntheticEWS) string
		want    error
	}{
		{"access denied is definite", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(emptyFolderResponse("Error", "ErrorAccessDenied")) }, appshared.ErrAccessDenied},
		{"folder not found is definite", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(emptyFolderResponse("Error", "ErrorFolderNotFound")) }, appmail.ErrFolderNotFound},
		{"timeout is uncertain", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(emptyFolderResponse("Error", "ErrorTimeoutExpired")) }, appmail.ErrEmptyFolderOutcomeUnknown},
		{"internal server error is uncertain", http.StatusOK,
			func(s *syntheticEWS) string {
				return s.envelope(emptyFolderResponse("Error", "ErrorInternalServerError"))
			}, appmail.ErrEmptyFolderOutcomeUnknown},
		{"gateway error after dispatch is uncertain", http.StatusInternalServerError,
			func(*syntheticEWS) string { return "<html>gateway error</html>" }, appmail.ErrEmptyFolderOutcomeUnknown},
		{"service unavailable is uncertain", http.StatusServiceUnavailable,
			func(*syntheticEWS) string { return "<html>busy</html>" }, appmail.ErrEmptyFolderOutcomeUnknown},
		{"no folder message is uncertain", http.StatusOK,
			func(s *syntheticEWS) string {
				return s.envelope(`<m:EmptyFolderResponse><m:ResponseMessages/></m:EmptyFolderResponse>`)
			}, appmail.ErrEmptyFolderOutcomeUnknown},
		{"truncated body is uncertain", http.StatusOK,
			func(*syntheticEWS) string { return "<not-soap" }, appmail.ErrEmptyFolderOutcomeUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err, bodies := folderWriteScenario(t, profile2016, "EmptyFolder",
				func(srv *syntheticEWS) (int, string) { return tc.status, tc.payload(srv) },
				func(prov *provider.Provider, accountID domainshared.AccountID) error {
					_, err := prov.EmptyFolderToDeletedItems(t.Context(),
						domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "drafts-id")),
						domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "deleted-id")))
					return err
				})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if len(bodies) != 1 {
				t.Fatalf("EmptyFolder requests = %d, want exactly 1: an uncertain empty is never replayed", len(bodies))
			}
		})
	}
}

func TestCreateFolder_UncertainResponsesAreNeverConfirmedOrReplayed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		payload func(srv *syntheticEWS) string
	}{
		{"gateway error", http.StatusInternalServerError, func(*syntheticEWS) string { return "<html>gateway error</html>" }},
		{"timeout", http.StatusOK, func(s *syntheticEWS) string {
			return s.envelope(`<m:CreateFolderResponse><m:ResponseMessages><m:CreateFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorTimeoutExpired</m:ResponseCode></m:CreateFolderResponseMessage></m:ResponseMessages></m:CreateFolderResponse>`)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name, _ := domainmail.NewFolderDisplayName("Receipts")
			err, bodies := folderWriteScenario(t, profile2013SP1, "CreateFolder",
				func(srv *syntheticEWS) (int, string) { return tc.status, tc.payload(srv) },
				func(prov *provider.Provider, accountID domainshared.AccountID) error {
					_, err := prov.CreateFolder(t.Context(), accountID, appmail.FolderCreateRequest{DisplayName: name})
					return err
				})
			if !errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
				t.Fatalf("error = %v, want ErrFolderWriteOutcomeUnknown", err)
			}
			if len(bodies) != 1 {
				t.Fatalf("CreateFolder requests = %d, want exactly 1", len(bodies))
			}
		})
	}
}

func otherAccountID(t *testing.T) domainshared.AccountID {
	t.Helper()
	id, err := domainshared.NewAccountID("other-account")
	if err != nil {
		t.Fatal(err)
	}
	return id
}
