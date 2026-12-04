package provider_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/providers/ews/auth/ntlmtest"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

type serverProfile struct {
	name          string
	major, minor  int
	buildMaj      int
	buildMin      int
	versionAttr   string
	negotiated    wire.Version
	supportsVault bool // archive folder supported
}

var (
	profile2010RTM = serverProfile{
		name: "Exchange2010", major: 14, minor: 0, buildMaj: 639, buildMin: 21,
		versionAttr: "Exchange2010", negotiated: wire.Exchange2010,
	}
	profile2010SP1 = serverProfile{
		name: "Exchange2010_SP1", major: 14, minor: 1, buildMaj: 218, buildMin: 15,
		versionAttr: "Exchange2010_SP1", negotiated: wire.Exchange2010SP1,
	}
	profile2013RTM = serverProfile{
		name: "Exchange2013_RTM", major: 15, minor: 0, buildMaj: 516, buildMin: 32,
		versionAttr: "Exchange2013", negotiated: wire.Exchange2013, supportsVault: true,
	}
	profile2013SP1 = serverProfile{
		name: "Exchange2013_SP1", major: 15, minor: 0, buildMaj: 847, buildMin: 32,
		versionAttr: "Exchange2013_SP1", negotiated: wire.Exchange2013SP1, supportsVault: true,
	}
	profile2016 = serverProfile{
		name: "Exchange2016_2019", major: 15, minor: 2, buildMaj: 1118, buildMin: 7,
		versionAttr: "V2018_01_08", negotiated: wire.Exchange2013SP1, supportsVault: true,
	}
)

type capturedSOAP struct {
	Action  string
	Version string
	Body    string
}

type syntheticEWS struct {
	t       *testing.T
	profile serverProfile
	tlsSrv  *httptest.Server
	ntlm    *ntlmtest.Handler
	ntlmSrv *ntlmtest.Server
	useNTLM bool

	mu       sync.Mutex
	requests []capturedSOAP
	handler  func(action, reqVersion, body string) (int, string)
}

func newSyntheticEWS(
	t *testing.T,
	prof serverProfile,
	useNTLM bool,
	handler func(action, reqVersion, body string) (int, string),
) *syntheticEWS {
	t.Helper()
	s := &syntheticEWS{
		t:       t,
		profile: prof,
		useNTLM: useNTLM,
		handler: handler,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/EWS/Exchange.asmx", s.handleSOAP)

	var root http.Handler = mux
	if useNTLM {
		s.ntlmSrv = &ntlmtest.Server{
			User:     "alice",
			Domain:   "EXAMPLE",
			Password: "synthetic-password",
		}
		s.ntlm = &ntlmtest.Handler{
			Server:         s.ntlmSrv,
			Next:           mux,
			FoldChallenges: true,
		}
		root = s.ntlm
	}

	srv := httptest.NewUnstartedServer(root)
	if useNTLM {
		srv.Config.ConnContext = s.ntlm.ConnContext
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s.tlsSrv = srv

	if useNTLM {
		hostPort := strings.TrimPrefix(srv.URL, "https://")
		s.ntlmSrv.SPN = "HTTP/" + strings.ToLower(hostPort)
		s.ntlmSrv.EndPoint = ntlmtest.EndPointSHA256(srv.Certificate())
	}
	return s
}

func (s *syntheticEWS) handleSOAP(w http.ResponseWriter, r *http.Request) {
	if !s.useNTLM {
		user, pass, ok := r.BasicAuth()
		if !ok || user != `EXAMPLE\alice` || pass != "synthetic-password" {
			w.Header().Set("WWW-Authenticate", `Basic realm="EWS"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	action := strings.TrimPrefix(r.Header.Get("SOAPAction"), wire.NSMessages+"/")
	ver := extractRequestVersion(body)

	s.mu.Lock()
	s.requests = append(s.requests, capturedSOAP{Action: action, Version: ver, Body: body})
	fn := s.handler
	s.mu.Unlock()

	status, respBody := fn(action, ver, body)
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, respBody)
}

func (s *syntheticEWS) endpointURL() string {
	return s.tlsSrv.URL + "/EWS/Exchange.asmx"
}

func (s *syntheticEWS) tlsConfig() *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(s.tlsSrv.Certificate())
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

func (s *syntheticEWS) recorded() []capturedSOAP {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]capturedSOAP(nil), s.requests...)
}

func (s *syntheticEWS) versionHeader() string {
	return fmt.Sprintf(
		`<h:ServerVersionInfo xmlns:h="%s" MajorVersion="%d" MinorVersion="%d" MajorBuildNumber="%d" MinorBuildNumber="%d" Version="%s"/>`,
		wire.NSTypes, s.profile.major, s.profile.minor, s.profile.buildMaj, s.profile.buildMin, s.profile.versionAttr,
	)
}

func (s *syntheticEWS) envelope(body string) string {
	return `<?xml version="1.0" encoding="utf-8"?>` +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">` +
		`<s:Header>` + s.versionHeader() + `</s:Header>` +
		`<s:Body xmlns:m="` + wire.NSMessages + `" xmlns:t="` + wire.NSTypes + `">` +
		body +
		`</s:Body></s:Envelope>`
}

func (s *syntheticEWS) soapFault(code string) string {
	return `<?xml version="1.0" encoding="utf-8"?>` +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">` +
		`<s:Body><s:Fault>` +
		`<faultcode xmlns:a="` + wire.NSTypes + `">a:` + code + `</faultcode>` +
		`<faultstring>fault</faultstring>` +
		`<detail><e:ResponseCode xmlns:e="http://schemas.microsoft.com/exchange/services/2006/errors">` + code + `</e:ResponseCode></detail>` +
		`</s:Fault></s:Body></s:Envelope>`
}

func extractRequestVersion(body string) string {
	dec := xml.NewDecoder(strings.NewReader(body))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "RequestServerVersion" {
			for _, attr := range se.Attr {
				if attr.Name.Local == "Version" {
					return attr.Value
				}
			}
		}
	}
}

type memSettingsStore struct {
	mu       sync.Mutex
	has      bool
	settings appaccount.ExchangeEwsAccountSettings
	loadErr  error
	saveErr  error
	delErr   error
}

func (m *memSettingsStore) LoadEwsSettings(context.Context) (appaccount.ExchangeEwsAccountSettings, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return appaccount.ExchangeEwsAccountSettings{}, false, m.loadErr
	}
	return m.settings, m.has, nil
}

func (m *memSettingsStore) SaveEwsSettings(_ context.Context, s appaccount.ExchangeEwsAccountSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.settings = s
	m.has = true
	return nil
}

func (m *memSettingsStore) DeleteEwsSettings(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.delErr != nil {
		return m.delErr
	}
	m.settings = appaccount.ExchangeEwsAccountSettings{}
	m.has = false
	return nil
}

func defaultBootstrapHandler(srv **syntheticEWS) func(action, reqVersion, body string) (int, string) {
	return func(action, reqVersion, body string) (int, string) {
		s := *srv
		switch action {
		case "GetFolder":
			return handleDefaultGetFolder(s, body)
		case "SyncFolderHierarchy":
			return http.StatusOK, s.envelope(
				`<m:SyncFolderHierarchyResponse><m:ResponseMessages>` +
					`<m:SyncFolderHierarchyResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:SyncState>fh-1</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange>` +
					`<m:Changes>` +
					`<t:Create><t:Folder><t:FolderId Id="inbox-id" ChangeKey="ck-in"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Inbox</t:DisplayName><t:UnreadCount>2</t:UnreadCount></t:Folder></t:Create>` +
					`<t:Create><t:Folder><t:FolderId Id="sent-id" ChangeKey="ck-se"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Sent Items</t:DisplayName></t:Folder></t:Create>` +
					`<t:Create><t:Folder><t:FolderId Id="drafts-id" ChangeKey="ck-dr"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Drafts</t:DisplayName></t:Folder></t:Create>` +
					`<t:Create><t:Folder><t:FolderId Id="trash-id" ChangeKey="ck-tr"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Deleted Items</t:DisplayName></t:Folder></t:Create>` +
					`<t:Create><t:Folder><t:FolderId Id="junk-id" ChangeKey="ck-ju"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Junk Email</t:DisplayName></t:Folder></t:Create>` +
					`</m:Changes></m:SyncFolderHierarchyResponseMessage></m:ResponseMessages></m:SyncFolderHierarchyResponse>`,
			)
		default:
			return http.StatusNotFound, ""
		}
	}
}

func handleDefaultGetFolder(s *syntheticEWS, body string) (int, string) {
	if strings.Contains(body, `Id="archive"`) {
		if !s.profile.supportsVault {
			return http.StatusOK, s.envelope(
				`<m:GetFolderResponse><m:ResponseMessages>` +
					`<m:GetFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorFolderNotFound</m:ResponseCode></m:GetFolderResponseMessage>` +
					`</m:ResponseMessages></m:GetFolderResponse>`,
			)
		}
		return http.StatusOK, s.envelope(
			`<m:GetFolderResponse><m:ResponseMessages>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
				`<m:Folders><t:Folder><t:FolderId Id="archive-id" ChangeKey="ck-ar"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Archive</t:DisplayName></t:Folder></m:Folders>` +
				`</m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`,
		)
	}
	if strings.Contains(body, `Id="inbox"`) && strings.Contains(body, `Id="msgfolderroot"`) {
		return http.StatusOK, s.envelope(
			`<m:GetFolderResponse><m:ResponseMessages>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="root-id" ChangeKey="ck-rt"/><t:DisplayName>Top of Information Store</t:DisplayName></t:Folder></m:Folders></m:GetFolderResponseMessage>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="inbox-id" ChangeKey="ck-in"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Inbox</t:DisplayName></t:Folder></m:Folders></m:GetFolderResponseMessage>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="sent-id" ChangeKey="ck-se"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Sent Items</t:DisplayName></t:Folder></m:Folders></m:GetFolderResponseMessage>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="drafts-id" ChangeKey="ck-dr"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Drafts</t:DisplayName></t:Folder></m:Folders></m:GetFolderResponseMessage>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="trash-id" ChangeKey="ck-tr"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Deleted Items</t:DisplayName></t:Folder></m:Folders></m:GetFolderResponseMessage>` +
				`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="junk-id" ChangeKey="ck-ju"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Junk Email</t:DisplayName></t:Folder></m:Folders></m:GetFolderResponseMessage>` +
				`</m:ResponseMessages></m:GetFolderResponse>`,
		)
	}
	return http.StatusOK, s.envelope(
		`<m:GetFolderResponse><m:ResponseMessages>` +
			`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
			`<m:Folders><t:Folder><t:FolderId Id="root-id" ChangeKey="ck-rt"/><t:DisplayName>Top of Information Store</t:DisplayName></t:Folder></m:Folders>` +
			`</m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`,
	)
}

func connectSyntheticProvider(
	t *testing.T,
	srv *syntheticEWS,
	scheme appaccount.EwsAuthScheme,
) (*provider.Provider, *memSettingsStore, *crypto.FakeSecretStore, domainshared.AccountID) {
	t.Helper()
	settingsStore := &memSettingsStore{}
	secretStore := crypto.NewFakeSecretStore()
	prov, err := provider.NewProvider(provider.Config{
		Settings:  settingsStore,
		Secrets:   secretStore,
		TLSConfig: srv.tlsConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(prov.Close)

	settings, err := appaccount.NewExchangeEwsAccountSettings(
		srv.endpointURL(),
		"alice@example.test",
		`EXAMPLE\alice`,
		scheme,
	)
	if err != nil {
		t.Fatal(err)
	}
	input, err := appaccount.NewExchangeEwsConnectionInput(settings, "synthetic-password")
	if err != nil {
		t.Fatal(err)
	}
	acct, err := prov.ConnectAccount(t.Context(), appaccount.ExchangeEwsConnectionRequest(input), nil)
	if err != nil {
		t.Fatalf("ConnectAccount(%s): %v", srv.profile.name, err)
	}
	return prov, settingsStore, secretStore, acct.Profile.ID()
}

func containsAll(s string, needles ...string) bool {
	for _, n := range needles {
		if !bytes.Contains([]byte(s), []byte(n)) {
			return false
		}
	}
	return true
}
