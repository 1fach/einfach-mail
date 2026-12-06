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

func TestCapabilitiesForVersion_PermanentDeleteFollowsDeleteItem(t *testing.T) {
	t.Parallel()
	for _, v := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2010, wire.Exchange2013, wire.Exchange2013SP1} {
		if !provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionPermanentDelete) {
			t.Errorf("version %v must support PermanentDelete: DeleteItem HardDelete is an Exchange2007_SP1 operation", v)
		}
	}
	if provider.CapabilitiesForVersion(wire.Exchange2007SP1 - 1).Mail().Supports(domainaccount.MailActionPermanentDelete) {
		t.Error("a server below the baseline must not support PermanentDelete")
	}
}

// deleteScenario drives one DeleteItem exchange against the synthetic server
// and returns the provider's error and the DeleteItem bodies it received.
func deleteScenario(t *testing.T, prof serverProfile, respond func(srv *syntheticEWS) (int, string)) (error, []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
		if action != "DeleteItem" {
			return base(action, reqVersion, body)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		return respond(srv)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	fid, _ := domainshared.NewFolderID("deleted-id")
	mid, _ := domainshared.NewMessageID("m1")

	err := prov.PermanentDeleteMessage(t.Context(), domainmail.NewFolderReference(accountID, fid), mid)

	mu.Lock()
	defer mu.Unlock()
	return err, append([]string(nil), bodies...)
}

func deleteItemResponse(class, code string) string {
	return `<m:DeleteItemResponse><m:ResponseMessages>` +
		`<m:DeleteItemResponseMessage ResponseClass="` + class + `"><m:ResponseCode>` + code + `</m:ResponseCode></m:DeleteItemResponseMessage>` +
		`</m:ResponseMessages></m:DeleteItemResponse>`
}

func TestPermanentDeleteMessage_SendsOneHardDeleteItemOnEveryServerVersion(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2013RTM, profile2013SP1, profile2016} {
		t.Run(prof.name, func(t *testing.T) {
			t.Parallel()
			err, bodies := deleteScenario(t, prof, func(srv *syntheticEWS) (int, string) {
				return http.StatusOK, srv.envelope(deleteItemResponse("Success", "NoError"))
			})
			if err != nil {
				t.Fatalf("PermanentDeleteMessage() error = %v", err)
			}
			if len(bodies) != 1 {
				t.Fatalf("DeleteItem requests = %d, want 1", len(bodies))
			}
			body := bodies[0]
			if !containsAll(body, `DeleteType="HardDelete"`, `Id="m1"`, `SendMeetingCancellations="SendToNone"`) {
				t.Fatalf("DeleteItem is not a HardDelete of m1: %s", body)
			}
			if strings.Contains(body, "SoftDelete") || strings.Contains(body, "MoveToDeletedItems") {
				t.Fatalf("a permanent delete must not be recoverable: %s", body)
			}
			if gotAttr := strings.Contains(body, `SuppressReadReceipts="true"`); gotAttr != (prof.negotiated >= wire.Exchange2013) {
				t.Fatalf("SuppressReadReceipts present = %t on %s", gotAttr, prof.name)
			}
		})
	}
}

func TestPermanentDeleteMessage_ClassifiesOutcomesAndNeverRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		payload func(srv *syntheticEWS) string
		want    error
	}{
		{"success", http.StatusOK, func(s *syntheticEWS) string { return s.envelope(deleteItemResponse("Success", "NoError")) }, nil},
		{"item not found is a definite failure, never a claimed deletion", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(deleteItemResponse("Error", "ErrorItemNotFound")) }, appmail.ErrMessageChanged},
		{"access denied", http.StatusOK,
			func(s *syntheticEWS) string { return s.envelope(deleteItemResponse("Error", "ErrorAccessDenied")) }, appshared.ErrAccessDenied},
		{"gateway error after dispatch is uncertain", http.StatusInternalServerError,
			func(*syntheticEWS) string { return "<html>gateway error</html>" }, appmail.ErrPermanentDeleteOutcomeUnknown},
		{"no item message is uncertain, never a confirmation", http.StatusOK,
			func(s *syntheticEWS) string {
				return s.envelope(`<m:DeleteItemResponse><m:ResponseMessages/></m:DeleteItemResponse>`)
			}, appmail.ErrPermanentDeleteOutcomeUnknown},
		{"several item messages are uncertain, never a confirmation", http.StatusOK,
			func(s *syntheticEWS) string {
				one := `<m:DeleteItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:DeleteItemResponseMessage>`
				return s.envelope(`<m:DeleteItemResponse><m:ResponseMessages>` + one + one + `</m:ResponseMessages></m:DeleteItemResponse>`)
			}, appmail.ErrPermanentDeleteOutcomeUnknown},
		{"truncated body is uncertain", http.StatusOK,
			func(*syntheticEWS) string { return "<not-soap" }, appmail.ErrPermanentDeleteOutcomeUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err, bodies := deleteScenario(t, profile2016, func(srv *syntheticEWS) (int, string) { return tc.status, tc.payload(srv) })
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if len(bodies) != 1 {
				t.Fatalf("DeleteItem requests = %d, want exactly 1: an uncertain permanent delete is never replayed", len(bodies))
			}
		})
	}
}
