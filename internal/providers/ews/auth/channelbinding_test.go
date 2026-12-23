package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/md5" //nolint:gosec // Test re-derives MS-NLMP.
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"testing"
)

// craftedCert builds certificate DER whose outer signatureAlgorithm is
// algorithm. The crypto/x509 package cannot create these (PSS defaults, SHA-224).
func craftedCert(t *testing.T, algorithm pkix.AlgorithmIdentifier) *x509.Certificate {
	t.Helper()
	der, err := asn1.Marshal(struct {
		TBS       asn1.RawValue
		Algorithm pkix.AlgorithmIdentifier
		Signature asn1.BitString
	}{
		TBS:       asn1.RawValue{FullBytes: []byte{0x30, 0x00}},
		Algorithm: algorithm,
		Signature: asn1.BitString{Bytes: []byte{0}, BitLength: 8},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &x509.Certificate{Raw: der, SignatureAlgorithm: x509.UnknownSignatureAlgorithm}
}

func pssParams(t *testing.T, hashOID asn1.ObjectIdentifier, salt int) asn1.RawValue {
	t.Helper()
	type params struct {
		Hash pkix.AlgorithmIdentifier `asn1:"explicit,tag:0"`
		Salt int                      `asn1:"explicit,tag:2"`
	}
	der, err := asn1.Marshal(params{Hash: pkix.AlgorithmIdentifier{Algorithm: hashOID}, Salt: salt})
	if err != nil {
		t.Fatal(err)
	}
	return asn1.RawValue{FullBytes: der}
}

func TestTLSServerEndPoint_HashSelection(t *testing.T) {
	t.Parallel()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edPub, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	emptySeq := asn1.RawValue{FullBytes: []byte{0x30, 0x00}}

	tests := []struct {
		name string
		cert *x509.Certificate
		sum  func([]byte) []byte
	}{
		{name: "sha1 rsa upgrades to sha256", cert: selfSignedCert(t, x509.SHA1WithRSA, rsaKey, &rsaKey.PublicKey), sum: sum256},
		{name: "sha256 rsa", cert: selfSignedCert(t, x509.SHA256WithRSA, rsaKey, &rsaKey.PublicKey), sum: sum256},
		{name: "ecdsa sha384", cert: selfSignedCert(t, x509.ECDSAWithSHA384, ecKey, &ecKey.PublicKey), sum: sum384},
		{name: "rsa-pss sha512", cert: selfSignedCert(t, x509.SHA512WithRSAPSS, rsaKey, &rsaKey.PublicKey), sum: sum512},
		{name: "ed25519 binds sha512", cert: selfSignedCert(t, x509.PureEd25519, edKey, edPub), sum: sum512},
		{
			name: "rsa-pss default params (sha1) upgrades to sha256",
			cert: craftedCert(t, pkix.AlgorithmIdentifier{Algorithm: oidRSASSAPSS, Parameters: emptySeq}),
			sum:  sum256,
		},
		{
			name: "rsa-pss sha384 with non-canonical salt",
			cert: craftedCert(t, pkix.AlgorithmIdentifier{Algorithm: oidRSASSAPSS, Parameters: pssParams(t, oidSHA384, 20)}),
			sum:  sum384,
		},
		{
			name: "sha224 with rsa",
			cert: craftedCert(t, pkix.AlgorithmIdentifier{Algorithm: oidSHA224WithRSA}),
			sum:  func(b []byte) []byte { s := sha256.Sum224(b); return s[:] },
		},
		{
			name: "ed448 binds sha256",
			cert: craftedCert(t, pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 3, 101, 113}}),
			sum:  sum256,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := TLSServerEndPoint(tt.cert)
			if err != nil {
				t.Fatal(err)
			}
			want := append([]byte("tls-server-end-point:"), tt.sum(tt.cert.Raw)...)
			if !bytes.Equal(got, want) {
				t.Fatalf("TLSServerEndPoint mismatch:\n got %x\nwant %x", got, want)
			}
		})
	}
}

func TestChannelBindingHash_Layout(t *testing.T) {
	t.Parallel()
	data := []byte("tls-server-end-point:abc")
	want := make([]byte, 16)
	want = binary.LittleEndian.AppendUint32(want, uint32(len(data)))
	sum := md5.Sum(append(want, data...)) //nolint:gosec // MS-NLMP.
	if got := channelBindingHash(data); !bytes.Equal(got, sum[:]) {
		t.Fatalf("channelBindingHash = %x, want %x", got, sum)
	}
}

func TestTLSServerEndPoint_MissingCertificate(t *testing.T) {
	t.Parallel()
	if _, err := TLSServerEndPoint(nil); err == nil {
		t.Fatal("nil certificate must fail")
	}
}

func sum256(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
func sum384(b []byte) []byte { s := sha512.Sum384(b); return s[:] }
func sum512(b []byte) []byte { s := sha512.Sum512(b); return s[:] }
