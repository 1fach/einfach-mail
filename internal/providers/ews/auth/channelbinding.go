package auth

import (
	"crypto"
	"crypto/md5" //nolint:gosec // MS-NLMP mandates MD5 for the channel-binding hash.
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
)

const tlsServerEndPointPrefix = "tls-server-end-point:"

var (
	oidRSASSAPSS       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 10}
	oidSHA224WithRSA   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 14}
	oidECDSAWithSHA224 = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 1}
	oidSHA224          = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 4}
	oidSHA384          = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512          = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
)

// TLSServerEndPoint returns the RFC 5929 tls-server-end-point application
// data ("tls-server-end-point:" || hash(certificate)) for the server leaf.
func TLSServerEndPoint(leaf *x509.Certificate) ([]byte, error) {
	if leaf == nil || len(leaf.Raw) == 0 {
		return nil, errors.New("channel binding: missing server certificate")
	}
	h, err := endPointHash(leaf)
	if err != nil {
		return nil, err
	}
	h.Write(leaf.Raw)
	return append([]byte(tlsServerEndPointPrefix), h.Sum(nil)...), nil
}

// channelBindingHash is MsvAvChannelBindings: MD5 of the RFC 2744
// gss_channel_bindings_struct with zero initiator/acceptor addresses
// (16 zero bytes), a little-endian application-data length, and the data.
func channelBindingHash(applicationData []byte) []byte {
	buf := make([]byte, 20, 20+len(applicationData))
	binary.LittleEndian.PutUint32(buf[16:], uint32(len(applicationData)))
	buf = append(buf, applicationData...)
	sum := md5.Sum(buf) //nolint:gosec // MS-NLMP 2.2.2.1 MsvAvChannelBindings.
	return sum[:]
}

// endPointHash picks the RFC 5929 hash: the certificate signature's digest,
// upgrading MD5 and SHA-1 to SHA-256. Ed25519 binds with SHA-512 (its internal
// digest). Ed448 and other digest-less algorithms bind with SHA-256.
func endPointHash(leaf *x509.Certificate) (hash.Hash, error) {
	switch leaf.SignatureAlgorithm {
	case x509.MD5WithRSA, x509.SHA1WithRSA, x509.DSAWithSHA1, x509.ECDSAWithSHA1,
		x509.SHA256WithRSA, x509.DSAWithSHA256, x509.ECDSAWithSHA256, x509.SHA256WithRSAPSS:
		return sha256.New(), nil
	case x509.SHA384WithRSA, x509.ECDSAWithSHA384, x509.SHA384WithRSAPSS:
		return sha512.New384(), nil
	case x509.SHA512WithRSA, x509.ECDSAWithSHA512, x509.SHA512WithRSAPSS:
		return sha512.New(), nil
	case x509.PureEd25519:
		return sha512.New(), nil
	default:
		return hashFromRawAlgorithm(leaf.Raw)
	}
}

// hashFromRawAlgorithm handles algorithms crypto/x509 reports as unknown:
// RSASSA-PSS with non-canonical parameters (an omitted hash defaults to
// SHA-1, which binds as SHA-256), SHA-224 signatures, and Ed448.
func hashFromRawAlgorithm(der []byte) (hash.Hash, error) {
	var cert struct {
		TBS       asn1.RawValue
		Algorithm pkix.AlgorithmIdentifier
		Signature asn1.BitString
	}
	if _, err := asn1.Unmarshal(der, &cert); err != nil {
		return nil, fmt.Errorf("channel binding: parse certificate: %w", err)
	}
	switch oid := cert.Algorithm.Algorithm; {
	case oid.Equal(oidRSASSAPSS):
		return pssHash(cert.Algorithm.Parameters.FullBytes)
	case oid.Equal(oidSHA224WithRSA), oid.Equal(oidECDSAWithSHA224):
		return sha256.New224(), nil
	default: // Ed448 and other digest-less or unknown algorithms.
		return sha256.New(), nil
	}
}

func pssHash(params []byte) (hash.Hash, error) {
	var pss struct {
		Hash pkix.AlgorithmIdentifier `asn1:"explicit,tag:0,optional"`
		MGF  asn1.RawValue            `asn1:"explicit,tag:1,optional"`
		Salt int                      `asn1:"explicit,tag:2,optional"`
		Tail int                      `asn1:"explicit,tag:3,optional"`
	}
	if len(params) > 0 {
		if _, err := asn1.Unmarshal(params, &pss); err != nil {
			return nil, fmt.Errorf("channel binding: parse rsassa-pss parameters: %w", err)
		}
	}
	digest := crypto.SHA256
	switch oid := pss.Hash.Algorithm; {
	case oid.Equal(oidSHA224):
		digest = crypto.SHA224
	case oid.Equal(oidSHA384):
		digest = crypto.SHA384
	case oid.Equal(oidSHA512):
		digest = crypto.SHA512
	}
	return digest.New(), nil
}
