package auth

import (
	"net/http"
	"testing"
)

func TestParseChallenges(t *testing.T) {
	t.Parallel()
	h := http.Header{}
	h.Add("WWW-Authenticate", `Negotiate, NTLM TlRMTVNTUAACAAAA==, Basic realm="mail, example", charset="UTF-8"`)
	h.Add("WWW-Authenticate", `Bearer authorization_uri="https://login.example.test/x", error="invalid_token"`)

	got := ParseChallenges(h)
	if len(got) != 4 {
		t.Fatalf("got %d challenges, want 4: %+v", len(got), got)
	}
	if got[0].Scheme != SchemeNegotiate || got[0].Token68 != "" {
		t.Errorf("challenge 0 = %+v", got[0])
	}
	if got[1].Scheme != SchemeNTLM || got[1].Token68 != "TlRMTVNTUAACAAAA==" {
		t.Errorf("challenge 1 = %+v", got[1])
	}
	if got[2].Scheme != SchemeBasic || got[2].Params["realm"] != "mail, example" || got[2].Params["charset"] != "UTF-8" {
		t.Errorf("challenge 2 = %+v", got[2])
	}
	if got[3].Scheme != SchemeBearer || got[3].Params["error"] != "invalid_token" {
		t.Errorf("challenge 3 = %+v", got[3])
	}
}

func TestParseChallenges_CaseInsensitiveScheme(t *testing.T) {
	t.Parallel()
	h := http.Header{"Www-Authenticate": {"ntlm", "basic realm=x"}}
	got := ParseChallenges(h)
	if len(got) != 2 || got[0].Scheme != SchemeNTLM || got[1].Scheme != SchemeBasic || got[1].Params["realm"] != "x" {
		t.Fatalf("got %+v", got)
	}
}

func TestStrongest(t *testing.T) {
	t.Parallel()
	challenges := []Challenge{{Scheme: SchemeBasic}, {Scheme: SchemeNTLM}, {Scheme: SchemeNegotiate}, {Scheme: "Digest"}}
	tests := []struct {
		name      string
		supported []Scheme
		want      Scheme
		found     bool
	}{
		{name: "negotiate wins", supported: []Scheme{SchemeBasic, SchemeNTLM, SchemeNegotiate}, want: SchemeNegotiate, found: true},
		{name: "ntlm over basic", supported: []Scheme{SchemeBasic, SchemeNTLM}, want: SchemeNTLM, found: true},
		{name: "bearer unsupported by server", supported: []Scheme{SchemeBearer}, found: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := Strongest(challenges, tt.supported...)
			if found != tt.found || (found && got.Scheme != tt.want) {
				t.Fatalf("Strongest = (%v, %v), want (%v, %v)", got.Scheme, found, tt.want, tt.found)
			}
		})
	}
}
