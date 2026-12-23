package shared

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
)

var ErrInvalidUUID = errors.New("value must be a UUID")

// UUID is a 128-bit identifier for one local operation, such as a send or an
// event creation that may need recovery.
type UUID [16]byte

const urnPrefix = "urn:uuid:"

func NewRandomUUID() UUID {
	var id UUID
	// rand.Read never returns an error. It aborts the program instead.
	_, _ = rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

// ParseUUID parses the simple, hyphenated, braced, and URN forms, in either
// letter case. Other input returns ErrInvalidUUID.
func ParseUUID(text string) (UUID, error) {
	switch {
	case len(text) == 32:
		return decodeUUIDHex(text)
	case len(text) == 36:
		return parseHyphenatedUUID(text)
	case len(text) == 38 && text[0] == '{' && text[37] == '}':
		return parseHyphenatedUUID(text[1:37])
	case len(text) == 45 && strings.EqualFold(text[:len(urnPrefix)], urnPrefix):
		return parseHyphenatedUUID(text[len(urnPrefix):])
	default:
		return UUID{}, ErrInvalidUUID
	}
}

func parseHyphenatedUUID(text string) (UUID, error) {
	for _, index := range [...]int{8, 13, 18, 23} {
		if text[index] != '-' {
			return UUID{}, ErrInvalidUUID
		}
	}
	return decodeUUIDHex(text[0:8] + text[9:13] + text[14:18] + text[19:23] + text[24:36])
}

func decodeUUIDHex(text string) (UUID, error) {
	var id UUID
	if _, err := hex.Decode(id[:], []byte(text)); err != nil {
		return UUID{}, ErrInvalidUUID
	}
	return id, nil
}

func (id UUID) String() string {
	var buffer [36]byte
	hex.Encode(buffer[0:8], id[0:4])
	buffer[8] = '-'
	hex.Encode(buffer[9:13], id[4:6])
	buffer[13] = '-'
	hex.Encode(buffer[14:18], id[6:8])
	buffer[18] = '-'
	hex.Encode(buffer[19:23], id[8:10])
	buffer[23] = '-'
	hex.Encode(buffer[24:], id[10:])
	return string(buffer[:])
}
