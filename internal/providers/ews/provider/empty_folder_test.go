package provider_test

import (
	"errors"
	"net/http"
	"strings"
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

// profile2007SP1 is the oldest server the mail capabilities accept.
var profile2007SP1 = serverProfile{
	name: "Exchange2007_SP1", major: 8, minor: 1, buildMaj: 240, buildMin: 6,
	versionAttr: "Exchange2007_SP1", negotiated: wire.Exchange2007SP1,
}

// EmptyFolder is Exchange 2010 and later: Microsoft's "Deleting items by using
// EWS in Exchange" lists the EmptyFolder operation under Exchange 2010.
func TestCapabilitiesForVersion_EmptyDeletedItemsNeedsExchange2010(t *testing.T) {
	t.Parallel()
	for _, v := range []wire.Version{wire.Exchange2010, wire.Exchange2010SP1, wire.Exchange2013, wire.Exchange2013SP1} {
		if !provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionEmptyDeletedItems) {
			t.Errorf("version %v must support EmptyDeletedItems", v)
		}
	}
	if provider.CapabilitiesForVersion(wire.Exchange2007SP1).Mail().Supports(domainaccount.MailActionEmptyDeletedItems) {
		t.Error("Exchange 2007 SP1 has no EmptyFolder operation: the action must be hidden, not emulated")
	}
	if !provider.CapabilitiesForVersion(wire.Exchange2007SP1).Mail().Supports(domainaccount.MailActionPermanentDelete) {
		t.Error("hiding Empty must not hide the single-message permanent delete")
	}
}

// emptyScenario drives one EmptyFolder exchange and returns the provider's
// report and error and the EmptyFolder bodies the server received.
func emptyScenario(
	t *testing.T,
	prof serverProfile,
	respond func(srv *syntheticEWS) (int, string),
) (appmail.EmptyFolderReport, error, []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
		if action != "EmptyFolder" {
			return base(action, reqVersion, body)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		return respond(srv)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	fid, _ := domainshared.NewFolderID("deleted-id")

	report, err := prov.EmptyFolder(t.Context(), domainmail.NewFolderReference(accountID, fid))

	mu.Lock()
	defer mu.Unlock()
	return report, err, append([]string(nil), bodies...)
}

func emptyFolderResponse(class, code string) string {
	return `<m:EmptyFolderResponse><m:ResponseMessages>` +
		`<m:EmptyFolderResponseMessage ResponseClass="` + class + `"><m:ResponseCode>` + code + `</m:ResponseCode></m:EmptyFolderResponseMessage>` +
		`</m:ResponseMessages></m:EmptyFolderResponse>`
}

func TestEmptyFolder_SendsOneHardDeleteWithoutSubfolders(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2010SP1, profile2013RTM, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			report, err, bodies := emptyScenario(t, prof, func(srv *syntheticEWS) (int, string) {
				return http.StatusOK, srv.envelope(emptyFolderResponse("Success", "NoError"))
			})
			if err != nil {
				t.Fatalf("EmptyFolder() error = %v", err)
			}
			if report.Kind() != appmail.EmptyFolderAll {
				t.Fatalf("report kind = %v, want the whole folder emptied", report.Kind())
			}
			if len(bodies) != 1 {
				t.Fatalf("EmptyFolder requests = %d, want 1", len(bodies))
			}
			body := bodies[0]
			if !containsAll(body, `DeleteType="HardDelete"`, `DeleteSubFolders="false"`, `Id="deleted-id"`) {
				t.Fatalf("EmptyFolder is not a HardDelete of the folder without subfolders: %s", body)
			}
			if strings.Contains(body, "SoftDelete") || strings.Contains(body, "MoveToDeletedItems") || strings.Contains(body, `DeleteSubFolders="true"`) {
				t.Fatalf("an empty must be unrecoverable and leave subfolders alone: %s", body)
			}
		})
	}
}

func TestEmptyFolder_OldServerSendsNothing(t *testing.T) {
	t.Parallel()
	_, err, bodies := emptyScenario(t, profile2007SP1, func(srv *syntheticEWS) (int, string) {
		return http.StatusOK, srv.envelope(emptyFolderResponse("Success", "NoError"))
	})
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
	}
	if len(bodies) != 0 {
		t.Fatalf("an Exchange 2007 server received %d EmptyFolder request(s)", len(bodies))
	}
}

func TestEmptyFolder_ClassifiesOutcomesAndNeverRetries(t *testing.T) {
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
		{"gateway error after dispatch is uncertain", http.StatusInternalServerError,
			func(*syntheticEWS) string { return "<html>gateway error</html>" }, appmail.ErrEmptyFolderOutcomeUnknown},
		{"no folder message is uncertain, never a confirmation", http.StatusOK,
			func(s *syntheticEWS) string {
				return s.envelope(`<m:EmptyFolderResponse><m:ResponseMessages/></m:EmptyFolderResponse>`)
			}, appmail.ErrEmptyFolderOutcomeUnknown},
		{"several folder messages are uncertain", http.StatusOK,
			func(s *syntheticEWS) string {
				one := `<m:EmptyFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:EmptyFolderResponseMessage>`
				return s.envelope(`<m:EmptyFolderResponse><m:ResponseMessages>` + one + one + `</m:ResponseMessages></m:EmptyFolderResponse>`)
			}, appmail.ErrEmptyFolderOutcomeUnknown},
		{"truncated body is uncertain", http.StatusOK,
			func(*syntheticEWS) string { return "<not-soap" }, appmail.ErrEmptyFolderOutcomeUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err, bodies := emptyScenario(t, profile2016, func(srv *syntheticEWS) (int, string) { return tc.status, tc.payload(srv) })
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if len(bodies) != 1 {
				t.Fatalf("EmptyFolder requests = %d, want exactly 1: an uncertain empty is never replayed", len(bodies))
			}
		})
	}
}
