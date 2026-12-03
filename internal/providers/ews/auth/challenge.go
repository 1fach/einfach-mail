package auth

import (
	"net/http"
	"strings"
)

// Challenge is one RFC 7235 authentication challenge.
type Challenge struct {
	Scheme Scheme
	// Token68 carries the opaque token, for example an NTLM CHALLENGE_MESSAGE.
	Token68 string
	// Params holds auth-params with lowercase names.
	Params map[string]string
}

// ParseChallenges parses every WWW-Authenticate header line of h, including
// comma-folded multi-challenge lines such as `Negotiate, NTLM, Basic realm="x"`.
func ParseChallenges(h http.Header) []Challenge {
	challenges := []Challenge{}
	for _, line := range h.Values("WWW-Authenticate") {
		challenges = append(challenges, parseChallengeLine(line)...)
	}
	return challenges
}

// Strongest returns the strongest challenge whose scheme is in supported.
func Strongest(challenges []Challenge, supported ...Scheme) (Challenge, bool) {
	var best Challenge
	found := false
	for _, ch := range challenges {
		if !containsScheme(supported, ch.Scheme) {
			continue
		}
		if !found || ch.Scheme.Strength() > best.Scheme.Strength() {
			best, found = ch, true
		}
	}
	return best, found
}

// Find returns the first challenge for scheme.
func Find(challenges []Challenge, scheme Scheme) (Challenge, bool) {
	for _, ch := range challenges {
		if ch.Scheme == scheme {
			return ch, true
		}
	}
	return Challenge{}, false
}

func containsScheme(schemes []Scheme, s Scheme) bool {
	for _, candidate := range schemes {
		if candidate == s {
			return true
		}
	}
	return false
}

// parseChallengeLine splits one header value on top-level commas. An element
// that begins with a bare token (not followed by "=") starts a new challenge;
// any other element is an auth-param of the current challenge.
func parseChallengeLine(line string) []Challenge {
	challenges := []Challenge{}
	for _, element := range splitTopLevel(line) {
		element = strings.TrimSpace(element)
		if element == "" {
			continue
		}
		name, rest, startsChallenge := cutScheme(element)
		if startsChallenge {
			ch := Challenge{Scheme: canonicalScheme(name), Params: map[string]string{}}
			addChallengeData(&ch, rest)
			challenges = append(challenges, ch)
			continue
		}
		if len(challenges) > 0 {
			addParam(&challenges[len(challenges)-1], element)
		}
	}
	return challenges
}

// cutScheme reports whether element starts with an auth-scheme token.
func cutScheme(element string) (scheme, rest string, ok bool) {
	end := strings.IndexFunc(element, func(r rune) bool { return !isTokenChar(r) })
	if end == 0 {
		return "", "", false
	}
	if end < 0 {
		return element, "", true
	}
	if element[end] != ' ' && element[end] != '\t' {
		return "", "", false
	}
	return element[:end], strings.TrimSpace(element[end:]), true
}

func addChallengeData(ch *Challenge, rest string) {
	if rest == "" {
		return
	}
	if isToken68(rest) {
		ch.Token68 = rest
		return
	}
	addParam(ch, rest)
}

func addParam(ch *Challenge, element string) {
	name, value, ok := strings.Cut(element, "=")
	if !ok {
		return
	}
	value = strings.TrimSpace(value)
	if unquoted, isQuoted := unquote(value); isQuoted {
		value = unquoted
	}
	ch.Params[strings.ToLower(strings.TrimSpace(name))] = value
}

func canonicalScheme(name string) Scheme {
	for _, known := range []Scheme{SchemeBearer, SchemeNegotiate, SchemeNTLM, SchemeBasic} {
		if strings.EqualFold(name, string(known)) {
			return known
		}
	}
	return Scheme(name)
}

// splitTopLevel splits on commas outside quoted strings.
func splitTopLevel(line string) []string {
	parts := []string{}
	var current strings.Builder
	inQuotes, escaped := false, false
	for _, r := range line {
		switch {
		case escaped:
			escaped = false
		case inQuotes && r == '\\':
			escaped = true
		case r == '"':
			inQuotes = !inQuotes
		case r == ',' && !inQuotes:
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	return append(parts, current.String())
}

func unquote(value string) (string, bool) {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return value, false
	}
	var out strings.Builder
	escaped := false
	for _, r := range value[1 : len(value)-1] {
		if !escaped && r == '\\' {
			escaped = true
			continue
		}
		escaped = false
		out.WriteRune(r)
	}
	return out.String(), true
}

// isToken68 matches 1*( ALPHA / DIGIT / "-" / "." / "_" / "~" / "+" / "/" ) *"=".
func isToken68(value string) bool {
	body := strings.TrimRight(value, "=")
	if body == "" {
		return false
	}
	for _, r := range body {
		isAlnum := r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		if !isAlnum && !strings.ContainsRune("-._~+/", r) {
			return false
		}
	}
	return true
}

// isTokenChar matches RFC 7230 tchar.
func isTokenChar(r rune) bool {
	if r >= 0x80 || r <= ' ' {
		return false
	}
	return !strings.ContainsRune("\"(),/:;<=>?@[\\]{}", r)
}
