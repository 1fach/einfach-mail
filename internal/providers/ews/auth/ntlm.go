package auth

import (
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // NTLMv2 (MS-NLMP) is defined over HMAC-MD5.
	"crypto/rand"
	"crypto/rc4" //nolint:gosec // MS-NLMP key exchange is defined over RC4.
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // NTOWF is MD4 by protocol definition.
)

// NTLM flag bits (MS-NLMP 2.2.2.5).
const (
	flagUnicode          uint32 = 0x00000001
	flagRequestTarget    uint32 = 0x00000004
	flagNTLM             uint32 = 0x00000200
	flagAlwaysSign       uint32 = 0x00008000
	flagExtendedSecurity uint32 = 0x00080000
	flagTargetInfo       uint32 = 0x00800000
	flagVersion          uint32 = 0x02000000
	flag128              uint32 = 0x20000000
	flagKeyExchange      uint32 = 0x40000000
	flag56               uint32 = 0x80000000

	clientFlags = flagUnicode | flagRequestTarget | flagNTLM | flagAlwaysSign |
		flagExtendedSecurity | flagTargetInfo | flagVersion | flag128 | flagKeyExchange | flag56
)

// AV_PAIR identifiers (MS-NLMP 2.2.2.1).
const (
	avIDEOL             uint16 = 0x0000
	avIDFlags           uint16 = 0x0006
	avIDTimestamp       uint16 = 0x0007
	avIDTargetName      uint16 = 0x0009
	avIDChannelBindings uint16 = 0x000A

	avFlagMICProvided uint32 = 0x00000002
)

// AUTHENTICATE_MESSAGE layout: 64-byte fixed header, 8-byte Version, 16-byte MIC.
const (
	authenticateHeaderLen = 64
	micOffset             = authenticateHeaderLen + 8
	micLen                = 16
	authenticatePayload   = micOffset + micLen
	challengeMinLen       = 48
	negotiateLen          = 40
	maxAvPairs            = 64
	filetimeUnixOffset    = 116444736000000000
)

var (
	ntlmSignature = []byte("NTLMSSP\x00")
	// clientVersion reports Windows 10.0, NTLM revision 15; it is informational.
	clientVersion = []byte{10, 0, 0, 0, 0, 0, 0, 15}
	// ErrMalformedChallenge reports an unusable NTLM CHALLENGE_MESSAGE.
	ErrMalformedChallenge = errors.New("malformed ntlm challenge message")
)

// NTLM authenticates with NTLMv2 and Extended Protection: every
// AUTHENTICATE_MESSAGE carries MsvAvTargetName, MsvAvChannelBindings,
// MsvAvFlags (MIC provided), and the MIC. Only the NTOWFv2 key is retained;
// the plaintext password is not kept.
type NTLM struct {
	user    string
	domain  string
	ntowfv2 []byte
}

var _ ConnectionAuthenticator = (*NTLM)(nil)

// NewNTLM parses `DOMAIN\user`, `user@upn`, or bare `user` and derives the
// NTOWFv2 key. The caller may zero password after the call.
func NewNTLM(username string, password []byte) (*NTLM, error) {
	user, domain := splitUsername(username)
	if user == "" {
		return nil, errors.New("ntlm: empty username")
	}
	return &NTLM{user: user, domain: domain, ntowfv2: ntowfv2Key(user, domain, password)}, nil
}

// splitUsername splits `DOMAIN\user` into (user, DOMAIN). A UPN or bare name
// is returned unchanged with an empty domain.
func splitUsername(username string) (user, domain string) {
	username = strings.TrimSpace(username)
	if d, u, ok := strings.Cut(username, `\`); ok {
		return u, d
	}
	return username, ""
}

// ntowfv2Key is HMAC-MD5(MD4(UTF-16LE(password)), UTF-16LE(upper(user) + domain)).
func ntowfv2Key(user, domain string, password []byte) []byte {
	encodedPassword := utf16LE(string(password))
	nt := md4.New()
	nt.Write(encodedPassword)
	ntHash := nt.Sum(nil)
	clear(encodedPassword)
	key := hmacMD5(ntHash, utf16LE(strings.ToUpper(user)+domain))
	clear(ntHash)
	return key
}

// Scheme implements [Authenticator].
func (*NTLM) Scheme() Scheme { return SchemeNTLM }

// NewHandshake implements [ConnectionAuthenticator]. It requires TLS so that
// the channel binding can be computed from the pinned connection.
func (n *NTLM) NewHandshake(target Target) (Handshake, error) {
	if target.TLS == nil || len(target.TLS.PeerCertificates) == 0 {
		return nil, ErrInsecureTransport
	}
	if target.SPN == "" {
		return nil, errors.New("ntlm: empty service principal name")
	}
	endPoint, err := TLSServerEndPoint(target.TLS.PeerCertificates[0])
	if err != nil {
		return nil, err
	}
	return &ntlmHandshake{
		cred:            n,
		spn:             target.SPN,
		channelBindings: channelBindingHash(endPoint),
	}, nil
}

type ntlmHandshake struct {
	cred            *NTLM
	spn             string
	channelBindings []byte
	negotiate       []byte
}

// Initial returns the NEGOTIATE_MESSAGE.
func (h *ntlmHandshake) Initial() ([]byte, error) {
	msg := make([]byte, negotiateLen)
	copy(msg, ntlmSignature)
	binary.LittleEndian.PutUint32(msg[8:], 1)
	binary.LittleEndian.PutUint32(msg[12:], clientFlags)
	putEmptyField(msg[16:], negotiateLen)
	putEmptyField(msg[24:], negotiateLen)
	copy(msg[32:], clientVersion)
	h.negotiate = msg
	return msg, nil
}

// Respond consumes the CHALLENGE_MESSAGE and returns the AUTHENTICATE_MESSAGE.
func (h *ntlmHandshake) Respond(serverToken []byte) ([]byte, error) {
	if h.negotiate == nil {
		return nil, errors.New("ntlm: challenge before negotiate")
	}
	challenge, err := parseChallenge(serverToken)
	if err != nil {
		return nil, err
	}
	return h.authenticate(serverToken, challenge)
}

type ntlmChallenge struct {
	flags           uint32
	serverChallenge []byte
	pairs           []avPair
}

// avPair is one MS-NLMP AV_PAIR.
type avPair struct {
	ID    uint16
	Value []byte
}

func parseChallenge(msg []byte) (ntlmChallenge, error) {
	if len(msg) < challengeMinLen || subtle.ConstantTimeCompare(msg[:8], ntlmSignature) != 1 ||
		binary.LittleEndian.Uint32(msg[8:]) != 2 {
		return ntlmChallenge{}, ErrMalformedChallenge
	}
	c := ntlmChallenge{
		flags:           binary.LittleEndian.Uint32(msg[20:]),
		serverChallenge: append([]byte(nil), msg[24:32]...),
	}
	if c.flags&flagUnicode == 0 {
		return ntlmChallenge{}, fmt.Errorf("%w: server does not offer unicode", ErrMalformedChallenge)
	}
	info, err := payloadField(msg, 40)
	if err != nil {
		return ntlmChallenge{}, err
	}
	c.pairs, err = parseAvPairs(info)
	return c, err
}

// parseAvPairs decodes an AV_PAIR list up to MsvAvEOL.
func parseAvPairs(data []byte) ([]avPair, error) {
	pairs := []avPair{}
	for len(data) >= 4 {
		id := binary.LittleEndian.Uint16(data)
		size := int(binary.LittleEndian.Uint16(data[2:]))
		if id == avIDEOL {
			return pairs, nil
		}
		if len(data) < 4+size || len(pairs) == maxAvPairs {
			return nil, fmt.Errorf("%w: av_pair overflow", ErrMalformedChallenge)
		}
		pairs = append(pairs, avPair{ID: id, Value: append([]byte(nil), data[4:4+size]...)})
		data = data[4+size:]
	}
	if len(data) != 0 {
		return nil, fmt.Errorf("%w: truncated av_pair", ErrMalformedChallenge)
	}
	return pairs, nil
}

func (h *ntlmHandshake) authenticate(challengeMsg []byte, c ntlmChallenge) ([]byte, error) {
	flags := c.flags & clientFlags
	clientChallenge := make([]byte, 8)
	if _, err := rand.Read(clientChallenge); err != nil {
		return nil, fmt.Errorf("ntlm client challenge: %w", err)
	}
	timestamp, serverTimestamp := h.timestamp(c.pairs)
	pairs := h.epaPairs(c.pairs)

	temp := ntlmv2Temp(timestamp, clientChallenge, pairs)
	ntProof := hmacMD5(h.cred.ntowfv2, c.serverChallenge, temp)
	ntResponse := append(append([]byte{}, ntProof...), temp...)
	sessionBaseKey := hmacMD5(h.cred.ntowfv2, ntProof)
	defer clear(sessionBaseKey)

	lmResponse := make([]byte, 24)
	if !serverTimestamp {
		lmResponse = append(hmacMD5(h.cred.ntowfv2, c.serverChallenge, clientChallenge), clientChallenge...)
	}

	exportedKey, encryptedKey, err := exchangeKey(flags, sessionBaseKey)
	if err != nil {
		return nil, err
	}
	defer clear(exportedKey)

	msg := h.marshalAuthenticate(flags, authenticateFields{
		lm:           lmResponse,
		nt:           ntResponse,
		domain:       utf16LE(h.cred.domain),
		user:         utf16LE(h.cred.user),
		encryptedKey: encryptedKey,
	})
	mic := hmacMD5(exportedKey, h.negotiate, challengeMsg, msg)
	copy(msg[micOffset:], mic)
	return msg, nil
}

// timestamp returns the server MsvAvTimestamp when present, else now.
func (h *ntlmHandshake) timestamp(pairs []avPair) ([]byte, bool) {
	for _, p := range pairs {
		if p.ID == avIDTimestamp && len(p.Value) == 8 {
			return p.Value, true
		}
	}
	ts := make([]byte, 8)
	binary.LittleEndian.PutUint64(ts, uint64(time.Now().UnixNano()/100+filetimeUnixOffset))
	return ts, false
}

// epaPairs copies the server AV_PAIRs and sets MsvAvFlags (MIC provided),
// MsvAvTargetName ("HTTP/<host>" in UTF-16LE), and MsvAvChannelBindings.
func (h *ntlmHandshake) epaPairs(server []avPair) []avPair {
	var avFlags uint32
	pairs := make([]avPair, 0, len(server)+3)
	for _, p := range server {
		switch p.ID {
		case avIDFlags:
			if len(p.Value) == 4 {
				avFlags = binary.LittleEndian.Uint32(p.Value)
			}
		case avIDTargetName, avIDChannelBindings:
		default:
			pairs = append(pairs, p)
		}
	}
	flagValue := make([]byte, 4)
	binary.LittleEndian.PutUint32(flagValue, avFlags|avFlagMICProvided)
	return append(pairs,
		avPair{ID: avIDFlags, Value: flagValue},
		avPair{ID: avIDTargetName, Value: utf16LE(h.spn)},
		avPair{ID: avIDChannelBindings, Value: h.channelBindings},
	)
}

// marshalAvPairs encodes pairs followed by MsvAvEOL.
func marshalAvPairs(pairs []avPair) []byte {
	out := []byte{}
	for _, p := range pairs {
		out = binary.LittleEndian.AppendUint16(out, p.ID)
		out = binary.LittleEndian.AppendUint16(out, uint16(len(p.Value)))
		out = append(out, p.Value...)
	}
	return append(out, 0, 0, 0, 0)
}

// ntlmv2Temp builds the NTLMv2_CLIENT_CHALLENGE (MS-NLMP 2.2.2.7).
func ntlmv2Temp(timestamp, clientChallenge []byte, pairs []avPair) []byte {
	temp := []byte{1, 1, 0, 0, 0, 0, 0, 0}
	temp = append(temp, timestamp...)
	temp = append(temp, clientChallenge...)
	temp = append(temp, 0, 0, 0, 0)
	temp = append(temp, marshalAvPairs(pairs)...)
	return append(temp, 0, 0, 0, 0)
}

// exchangeKey returns the ExportedSessionKey and, under KEY_EXCH, the
// RC4-encrypted random session key (MS-NLMP 3.1.5.1.2).
func exchangeKey(flags uint32, keyExchangeKey []byte) (exported, encrypted []byte, err error) {
	if flags&flagKeyExchange == 0 {
		return append([]byte(nil), keyExchangeKey...), nil, nil
	}
	exported = make([]byte, 16)
	if _, err := rand.Read(exported); err != nil {
		return nil, nil, fmt.Errorf("ntlm session key: %w", err)
	}
	cipher, err := rc4.NewCipher(keyExchangeKey) //nolint:gosec // Protocol-mandated.
	if err != nil {
		return nil, nil, fmt.Errorf("ntlm key exchange: %w", err)
	}
	encrypted = make([]byte, 16)
	cipher.XORKeyStream(encrypted, exported)
	return exported, encrypted, nil
}

type authenticateFields struct {
	lm, nt, domain, user, encryptedKey []byte
}

// marshalAuthenticate lays out the AUTHENTICATE_MESSAGE with a zero MIC.
func (h *ntlmHandshake) marshalAuthenticate(flags uint32, f authenticateFields) []byte {
	msg := make([]byte, authenticatePayload)
	copy(msg, ntlmSignature)
	binary.LittleEndian.PutUint32(msg[8:], 3)
	offset := authenticatePayload
	place := func(fieldAt int, value []byte) {
		putField(msg[fieldAt:], len(value), offset)
		offset += len(value)
	}
	place(28, f.domain)
	place(36, f.user)
	place(44, nil)
	place(12, f.lm)
	place(20, f.nt)
	place(52, f.encryptedKey)
	binary.LittleEndian.PutUint32(msg[60:], flags)
	if flags&flagVersion != 0 {
		copy(msg[64:], clientVersion)
	}
	for _, part := range [][]byte{f.domain, f.user, f.lm, f.nt, f.encryptedKey} {
		msg = append(msg, part...)
	}
	return msg
}

func putField(dst []byte, length, offset int) {
	binary.LittleEndian.PutUint16(dst, uint16(length))
	binary.LittleEndian.PutUint16(dst[2:], uint16(length))
	binary.LittleEndian.PutUint32(dst[4:], uint32(offset))
}

func putEmptyField(dst []byte, offset int) { putField(dst, 0, offset) }

// payloadField returns the bytes referenced by the 8-byte field descriptor
// at fieldAt, bounds-checked against msg.
func payloadField(msg []byte, fieldAt int) ([]byte, error) {
	if len(msg) < fieldAt+8 {
		return nil, ErrMalformedChallenge
	}
	length := int(binary.LittleEndian.Uint16(msg[fieldAt:]))
	offset := int(binary.LittleEndian.Uint32(msg[fieldAt+4:]))
	if length == 0 {
		return nil, nil
	}
	if offset < 0 || offset > len(msg) || length > len(msg)-offset {
		return nil, fmt.Errorf("%w: field out of bounds", ErrMalformedChallenge)
	}
	return msg[offset : offset+length], nil
}

func hmacMD5(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(md5.New, key)
	for _, p := range parts {
		mac.Write(p)
	}
	return mac.Sum(nil)
}

func utf16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 0, 2*len(units))
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}
