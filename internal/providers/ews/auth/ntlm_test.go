package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"math/big"
	"testing"
	"time"

	"einfach-mail/internal/providers/ews/auth/ntlmtest"
)

func selfSignedCert(t *testing.T, alg x509.SignatureAlgorithm, key any, pub any) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:       big.NewInt(1),
		Subject:            pkix.Name{CommonName: "mail.example.test"},
		NotBefore:          time.Now().Add(-time.Hour),
		NotAfter:           time.Now().Add(time.Hour),
		SignatureAlgorithm: alg,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	return cert
}

func ecdsaCert(t *testing.T) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return selfSignedCert(t, x509.ECDSAWithSHA256, key, &key.PublicKey)
}

func TestSplitUsername(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in, user, domain string
	}{
		{name: "down-level", in: `CONTOSO\alice`, user: "alice", domain: "CONTOSO"},
		{name: "upn", in: "alice@contoso.test", user: "alice@contoso.test"},
		{name: "bare", in: " alice ", user: "alice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			user, domain := splitUsername(tt.in)
			if user != tt.user || domain != tt.domain {
				t.Fatalf("splitUsername(%q) = (%q, %q), want (%q, %q)", tt.in, user, domain, tt.user, tt.domain)
			}
		})
	}
}

func TestNTLMHandshake_EmitsFullEPA(t *testing.T) {
	t.Parallel()
	cert := ecdsaCert(t)
	ntlm, err := NewNTLM(`EXAMPLE\synthetic`, []byte("synthetic-password"))
	if err != nil {
		t.Fatal(err)
	}
	spn := ServicePrincipalName("Mail.Example.test:443")
	hs, err := ntlm.NewHandshake(Target{SPN: spn, TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}})
	if err != nil {
		t.Fatal(err)
	}
	server := &ntlmtest.Server{
		User: "synthetic", Domain: "EXAMPLE", Password: "synthetic-password",
		SPN:             "HTTP/mail.example.test",
		EndPoint:        ntlmtest.EndPointSHA256(cert),
		ServerChallenge: [8]byte{1, 2, 3, 4, 5, 6, 7, 8},
	}

	negotiate, err := hs.Initial()
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(negotiate[12:])&flagNTLM == 0 {
		t.Fatal("negotiate message lacks NTLM flag")
	}
	challenge := server.Challenge()
	authenticate, err := hs.Respond(challenge)
	if err != nil {
		t.Fatal(err)
	}

	got, err := server.Verify(negotiate, challenge, authenticate)
	if err != nil {
		t.Fatalf("server verification: %v", err)
	}
	for _, id := range []uint16{ntlmtest.AvTargetName, ntlmtest.AvChannelBindings, ntlmtest.AvFlags, ntlmtest.AvTimestamp} {
		if _, ok := got.Pairs[id]; !ok {
			t.Errorf("AV_PAIR 0x%04X missing from AUTHENTICATE_MESSAGE", id)
		}
	}
	if bytes.Equal(got.MIC, make([]byte, 16)) {
		t.Fatal("MIC is all zero")
	}
	lm := authenticate[binary.LittleEndian.Uint32(authenticate[16:]):][:24]
	if !bytes.Equal(lm, make([]byte, 24)) {
		t.Fatal("LmChallengeResponse must be Z(24) when the server sends MsvAvTimestamp")
	}
}

func TestNTLMHandshake_RejectsWrongBinding(t *testing.T) {
	t.Parallel()
	cert, other := ecdsaCert(t), ecdsaCert(t)
	ntlm, err := NewNTLM("synthetic@example.test", []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	hs, err := ntlm.NewHandshake(Target{SPN: "HTTP/mail.example.test", TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}})
	if err != nil {
		t.Fatal(err)
	}
	server := &ntlmtest.Server{User: "synthetic@example.test", Password: "pw", SPN: "HTTP/mail.example.test", EndPoint: ntlmtest.EndPointSHA256(other)}
	negotiate, _ := hs.Initial()
	challenge := server.Challenge()
	authenticate, err := hs.Respond(challenge)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Verify(negotiate, challenge, authenticate); err == nil {
		t.Fatal("verification must fail when the channel binding names another certificate")
	}
}

func TestNTLM_NewHandshakeRequiresTLS(t *testing.T) {
	t.Parallel()
	ntlm, err := NewNTLM("u", []byte("p"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ntlm.NewHandshake(Target{SPN: "HTTP/h"}); err != ErrInsecureTransport {
		t.Fatalf("err = %v, want ErrInsecureTransport", err)
	}
}

func TestNTLMHandshake_MalformedChallenge(t *testing.T) {
	t.Parallel()
	cert := ecdsaCert(t)
	ntlm, _ := NewNTLM("u", []byte("p"))
	valid := (&ntlmtest.Server{}).Challenge()
	outOfBounds := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(outOfBounds[44:], 4096)
	noUnicode := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(noUnicode[20:], 0x00000200)
	truncatedPair := append([]byte(nil), valid[:56]...)
	truncatedPair = append(truncatedPair, 0x02, 0x00, 0xFF, 0x00)
	binary.LittleEndian.PutUint16(truncatedPair[40:], 4)

	tests := []struct {
		name string
		msg  []byte
	}{
		{name: "short", msg: []byte("NTLMSSP\x00")},
		{name: "wrong type", msg: append([]byte("NTLMSSP\x00\x01\x00\x00\x00"), make([]byte, 40)...)},
		{name: "target info out of bounds", msg: outOfBounds},
		{name: "no unicode", msg: noUnicode},
		{name: "truncated av pair", msg: truncatedPair},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hs, err := ntlm.NewHandshake(Target{SPN: "HTTP/h", TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := hs.Initial(); err != nil {
				t.Fatal(err)
			}
			if _, err := hs.Respond(tt.msg); err == nil {
				t.Fatal("Respond accepted a malformed challenge")
			}
		})
	}
}

func TestServicePrincipalName(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"Mail.Example.test":      "HTTP/mail.example.test",
		"mail.example.test:443":  "HTTP/mail.example.test",
		"mail.example.test:8443": "HTTP/mail.example.test:8443",
	}
	for in, want := range tests {
		if got := ServicePrincipalName(in); got != want {
			t.Errorf("ServicePrincipalName(%q) = %q, want %q", in, got, want)
		}
	}
}
