// Package ntlmtest is an independent NTLMv2 + Extended Protection acceptor
// for tests. It re-derives every value from MS-NLMP instead of reusing the
// client code, so a passing verification proves the client's wire bytes.
package ntlmtest

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // MS-NLMP.
	"crypto/rc4" //nolint:gosec // MS-NLMP.
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // MS-NLMP NTOWF.
)

// AV_PAIR identifiers checked by [Server.Verify].
const (
	AvTimestamp       = 0x0007
	AvFlags           = 0x0006
	AvTargetName      = 0x0009
	AvChannelBindings = 0x000A
	avNbDomainName    = 0x0002
	avNbComputerName  = 0x0001
	flagKeyExchange   = 0x40000000
	micOffset         = 72
)

// Server issues CHALLENGE_MESSAGEs and verifies AUTHENTICATE_MESSAGEs.
type Server struct {
	User     string
	Domain   string
	Password string
	// SPN is the expected MsvAvTargetName, e.g. "HTTP/127.0.0.1:8443".
	SPN string
	// EndPoint is the expected RFC 5929 application data.
	EndPoint []byte
	// ServerChallenge is the 8-byte challenge; zero bytes when unset.
	ServerChallenge [8]byte
}

// Authenticate is a decoded, verified AUTHENTICATE_MESSAGE.
type Authenticate struct {
	User   string
	Domain string
	MIC    []byte
	Pairs  map[uint16][]byte
}

// EndPointSHA256 returns "tls-server-end-point:" || SHA-256(cert) for
// certificates signed with SHA-256 (the httptest default).
func EndPointSHA256(cert *x509.Certificate) []byte {
	sum := sha256.Sum256(cert.Raw)
	return append([]byte("tls-server-end-point:"), sum[:]...)
}

// Challenge builds a CHALLENGE_MESSAGE carrying MsvAvNbDomainName,
// MsvAvNbComputerName, and MsvAvTimestamp.
func (s *Server) Challenge() []byte {
	ts := make([]byte, 8)
	binary.LittleEndian.PutUint64(ts, uint64(time.Now().UnixNano()/100+116444736000000000))
	var info []byte
	for _, p := range []struct {
		id    uint16
		value []byte
	}{
		{avNbDomainName, utf16LE("EXAMPLE")},
		{avNbComputerName, utf16LE("MAILSRV")},
		{AvTimestamp, ts},
	} {
		info = binary.LittleEndian.AppendUint16(info, p.id)
		info = binary.LittleEndian.AppendUint16(info, uint16(len(p.value)))
		info = append(info, p.value...)
	}
	info = append(info, 0, 0, 0, 0)

	msg := make([]byte, 56)
	copy(msg, "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(msg[8:], 2)
	binary.LittleEndian.PutUint32(msg[16:], 56)
	binary.LittleEndian.PutUint32(msg[20:], 0xE2898215)
	copy(msg[24:32], s.ServerChallenge[:])
	binary.LittleEndian.PutUint16(msg[40:], uint16(len(info)))
	binary.LittleEndian.PutUint16(msg[42:], uint16(len(info)))
	binary.LittleEndian.PutUint32(msg[44:], 56)
	return append(msg, info...)
}

// Verify checks the NTLMv2 proof, the EPA AV_PAIRs, and the MIC.
func (s *Server) Verify(negotiate, challenge, authenticate []byte) (Authenticate, error) {
	if len(authenticate) < 88 || !bytes.Equal(authenticate[:8], []byte("NTLMSSP\x00")) ||
		binary.LittleEndian.Uint32(authenticate[8:]) != 3 {
		return Authenticate{}, errors.New("not an authenticate message")
	}
	field := func(at int) ([]byte, error) {
		n := int(binary.LittleEndian.Uint16(authenticate[at:]))
		off := int(binary.LittleEndian.Uint32(authenticate[at+4:]))
		if off+n > len(authenticate) {
			return nil, fmt.Errorf("field at %d out of bounds", at)
		}
		return authenticate[off : off+n], nil
	}
	nt, err := field(20)
	if err != nil {
		return Authenticate{}, err
	}
	domain, _ := field(28)
	user, _ := field(36)
	encryptedKey, _ := field(52)
	flags := binary.LittleEndian.Uint32(authenticate[60:])
	if len(nt) < 16+28+4 {
		return Authenticate{}, errors.New("nt response too short")
	}

	out := Authenticate{User: fromUTF16(user), Domain: fromUTF16(domain), Pairs: map[uint16][]byte{}}
	if out.User != s.User || out.Domain != s.Domain {
		return out, errors.New("unexpected user or domain")
	}
	key := s.ntowfv2()
	proof, temp := nt[:16], nt[16:]
	if !hmac.Equal(proof, hmacMD5(key, s.ServerChallenge[:], temp)) {
		return out, errors.New("ntproofstr mismatch")
	}
	if err := out.readPairs(temp[28:]); err != nil {
		return out, err
	}
	if err := s.checkEPA(out); err != nil {
		return out, err
	}

	exported := hmacMD5(key, proof)
	if flags&flagKeyExchange != 0 {
		decrypted := make([]byte, len(encryptedKey))
		cipher, _ := rc4.NewCipher(exported) //nolint:gosec // MS-NLMP.
		cipher.XORKeyStream(decrypted, encryptedKey)
		exported = decrypted
	}
	out.MIC = append([]byte(nil), authenticate[micOffset:micOffset+16]...)
	zeroed := append([]byte(nil), authenticate...)
	clear(zeroed[micOffset : micOffset+16])
	if !hmac.Equal(out.MIC, hmacMD5(exported, negotiate, challenge, zeroed)) {
		return out, errors.New("mic mismatch")
	}
	return out, nil
}

func (a *Authenticate) readPairs(data []byte) error {
	for len(data) >= 4 {
		id := binary.LittleEndian.Uint16(data)
		n := int(binary.LittleEndian.Uint16(data[2:]))
		if id == 0 {
			return nil
		}
		if len(data) < 4+n {
			return errors.New("truncated av_pair")
		}
		a.Pairs[id] = data[4 : 4+n]
		data = data[4+n:]
	}
	return errors.New("missing MsvAvEOL")
}

func (s *Server) checkEPA(a Authenticate) error {
	target, ok := a.Pairs[AvTargetName]
	if !ok {
		return errors.New("missing MsvAvTargetName")
	}
	if fromUTF16(target) != s.SPN {
		return fmt.Errorf("MsvAvTargetName %q, want %q", fromUTF16(target), s.SPN)
	}
	bindings, ok := a.Pairs[AvChannelBindings]
	if !ok {
		return errors.New("missing MsvAvChannelBindings")
	}
	if !bytes.Equal(bindings, ChannelBindingHash(s.EndPoint)) {
		return errors.New("MsvAvChannelBindings mismatch")
	}
	avFlags, ok := a.Pairs[AvFlags]
	if !ok || len(avFlags) != 4 || binary.LittleEndian.Uint32(avFlags)&0x2 == 0 {
		return errors.New("MsvAvFlags lacks MIC-provided bit")
	}
	return nil
}

// ChannelBindingHash is MD5(gss_channel_bindings_struct) per MS-NLMP.
func ChannelBindingHash(applicationData []byte) []byte {
	buf := make([]byte, 20)
	binary.LittleEndian.PutUint32(buf[16:], uint32(len(applicationData)))
	sum := md5.Sum(append(buf, applicationData...)) //nolint:gosec // MS-NLMP.
	return sum[:]
}

func (s *Server) ntowfv2() []byte {
	h := md4.New()
	h.Write(utf16LE(s.Password))
	return hmacMD5(h.Sum(nil), utf16LE(strings.ToUpper(s.User)+s.Domain))
}

func hmacMD5(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(md5.New, key)
	for _, p := range parts {
		mac.Write(p)
	}
	return mac.Sum(nil)
}

func utf16LE(s string) []byte {
	var out []byte
	for _, u := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func fromUTF16(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}
