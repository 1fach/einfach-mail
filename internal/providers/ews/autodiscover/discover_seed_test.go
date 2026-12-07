package autodiscover

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/providers/ews/auth"
)

const seedEWS = "https://mail.example.test/EWS/Exchange.asmx"

func discoverSeed(t *testing.T, w *world, seed string) (Result, error) {
	t.Helper()
	cfg := w.config("user@example.test")
	cfg.SeedURL = seed
	return Discover(t.Context(), cfg)
}

// countingResolver counts SRV lookups.
type countingResolver struct{ calls atomic.Int32 }

func (r *countingResolver) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	r.calls.Add(1)
	return "", nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

func TestDiscoverSeed_TriedFirstAndSkipsDomainAndSRVProbes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["mail.example.test"] = ewsSettings(outlookXMLNS, seedEWS)
	w.https["autodiscover.example.test"] = ewsSettings(outlookXMLNS, "https://wrong.example.test/EWS/Exchange.asmx")
	w.https["example.test"] = ewsSettings(outlookXMLNS, "https://wrong.example.test/EWS/Exchange.asmx")
	w.http["autodiscover.example.test"] = location("https://third.test"+poxPath, http.StatusFound)
	resolver := &countingResolver{}
	cfg := w.config("user@example.test")
	cfg.SeedURL = "https://mail.example.test/owa/"
	cfg.Resolver = resolver

	res, err := Discover(t.Context(), cfg)
	if err != nil || res.EWSURL.String() != seedEWS {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if n := len(w.posted["autodiscover.example.test"]) + len(w.posted["example.test"]); n != 0 {
		t.Fatalf("mailbox-domain hosts probed %d times although the seed succeeded", n)
	}
	if len(w.plainHits) != 0 || resolver.calls.Load() != 0 {
		t.Fatalf("plain-http hits = %v, srv lookups = %d", w.plainHits, resolver.calls.Load())
	}
	if len(w.confirmed) != 0 {
		t.Fatalf("the user's own seed origin must not prompt: %v", w.confirmed)
	}
}

func TestDiscoverSeed_NeverGuessesEWSPathFromHomepage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["mail.example.test"] = ewsSettings(outlookXMLNS, "https://ews.example.test/custom/ews.asmx")
	res, err := discoverSeed(t, w, "https://mail.example.test/owa")
	if err != nil || res.EWSURL.String() != "https://ews.example.test/custom/ews.asmx" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
}

func TestDiscoverSeed_NonDefaultPortIsExactOriginTrust(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["mail.example.test:8443"] = ewsSettings(outlookXMLNS, "https://mail.example.test:8443/EWS/Exchange.asmx")
	res, err := discoverSeed(t, w, "https://mail.example.test:8443/owa")
	if err != nil || res.EWSURL.Host != "mail.example.test:8443" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if len(w.confirmed) != 0 {
		t.Fatalf("the seed's exact origin must not prompt: %v", w.confirmed)
	}
}

func TestDiscoverSeed_DeduplicatesEquivalentMailboxDomainCandidates(t *testing.T) {
	t.Parallel()
	for _, seed := range []string{
		"https://autodiscover.example.test",
		"https://AUTODISCOVER.example.test:443/owa",
		"https://autodiscover.example.test/Autodiscover/Autodiscover.XML",
	} {
		t.Run(seed, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.https["autodiscover.example.test"] = xmlReply(`<Autodiscover xmlns="` + responseNS + `"><Response><Error><ErrorCode>500</ErrorCode><Message>no</Message></Error></Response></Autodiscover>`)
			w.https["example.test"] = ewsSettings(outlookXMLNS, seedEWS)
			res, err := discoverSeed(t, w, seed)
			if err != nil || res.EWSURL.String() != seedEWS {
				t.Fatalf("Discover = %+v, %v", res, err)
			}
			if n := len(w.posted["autodiscover.example.test"]); n != 1 {
				t.Fatalf("autodiscover.example.test probed %d times, want 1", n)
			}
		})
	}
	t.Run("apex", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.https["example.test"] = xmlReply(`<Autodiscover xmlns="` + responseNS + `"><Response><Error><ErrorCode>500</ErrorCode><Message>no</Message></Error></Response></Autodiscover>`)
		w.https["autodiscover.example.test"] = ewsSettings(outlookXMLNS, seedEWS)
		res, err := discoverSeed(t, w, "https://example.test/")
		if err != nil || res.EWSURL.String() != seedEWS {
			t.Fatalf("Discover = %+v, %v", res, err)
		}
		if n := len(w.posted["example.test"]); n != 1 {
			t.Fatalf("example.test probed %d times, want 1", n)
		}
	})
	t.Run("seed with query is a distinct candidate", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.https["example.test"] = xmlReply(`<Autodiscover xmlns="` + responseNS + `"><Response><Error><ErrorCode>500</ErrorCode><Message>no</Message></Error></Response></Autodiscover>`)
		if _, err := discoverSeed(t, w, "https://example.test/autodiscover/autodiscover.xml?tenant=x"); err == nil {
			t.Fatal("expected failure")
		}
		if n := len(w.posted["example.test"]); n != 2 {
			t.Fatalf("example.test probed %d times, want 2 (seed with query + built-in)", n)
		}
	})
}

func TestDiscoverSeed_FailureFallsBackToMailboxDomain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["mail.example.test"] = func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusNotFound) }
	w.https["autodiscover.example.test"] = ewsSettings(outlookXMLNS, "https://fallback.example.test/EWS/Exchange.asmx")
	res, err := discoverSeed(t, w, "https://mail.example.test")
	if err != nil || res.EWSURL.Host != "fallback.example.test" {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if len(w.posted["mail.example.test"]) != 1 {
		t.Fatalf("seed posts = %d", len(w.posted["mail.example.test"]))
	}
}

func TestDiscoverSeed_SeedErrorOutranksFallbackNetworkErrors(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["mail.example.test"] = func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusUnauthorized) }
	_, err := discoverSeed(t, w, "https://mail.example.test")
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, auth.ErrAuthFailed) {
		t.Fatalf("seed 401 must survive fallback DNS errors: %v", err)
	}
}

func TestDiscoverSeed_AnonymousChallengeSurfacesAuthRequiredWithoutCredentials(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var sawAuthorization atomic.Bool
	w.https["mail.example.test"] = func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuthorization.Store(true)
		}
		rw.Header().Add("WWW-Authenticate", "NTLM")
		rw.WriteHeader(http.StatusUnauthorized)
	}
	cfg := w.config("user@example.test")
	cfg.SeedURL = "https://mail.example.test"
	cfg.NewPoster = func(*url.URL) (Poster, error) { return anonymousTestPoster{client: w.tlsClient()}, nil }
	_, err := Discover(t.Context(), cfg)
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("err = %v", err)
	}
	if sawAuthorization.Load() {
		t.Fatal("credentials were sent without a provided credential")
	}
}

func TestDiscoverSeed_RedirectToAnotherOriginNeedsConfirmation(t *testing.T) {
	t.Parallel()
	third := "https://third.test" + poxPath
	tests := []struct {
		name  string
		reply http.HandlerFunc
		want  string
	}{
		{"http 302 other host", location(third, http.StatusFound), "https://third.test"},
		{"http 301 other host", location(third, http.StatusMovedPermanently), "https://third.test"},
		{"http 307 other host", location(third, http.StatusTemporaryRedirect), "https://third.test"},
		{"http 308 other host", location(third, http.StatusPermanentRedirect), "https://third.test"},
		{"http redirect other port", location("https://mail.example.test:8443"+poxPath, http.StatusFound), "https://mail.example.test:8443"},
		{"RedirectUrl other host", redirectURLReply(third), "https://third.test"},
		{"RedirectUrl other port", redirectURLReply("https://mail.example.test:8443" + poxPath), "https://mail.example.test:8443"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.https["mail.example.test"] = tc.reply
			w.https["third.test"] = ewsSettings(outlookXMLNS, "https://third.test/EWS/Exchange.asmx")
			w.https["mail.example.test:8443"] = ewsSettings(outlookXMLNS, "https://third.test/EWS/Exchange.asmx")

			if _, err := discoverSeed(t, w, "https://mail.example.test"); !errors.Is(err, ErrOriginDeclined) {
				t.Fatalf("declined redirect err = %v", err)
			}
			if got := strings.Join(w.confirmed, ","); got != tc.want {
				t.Fatalf("confirmations = %q, want %q", got, tc.want)
			}
			if n := len(w.posted["third.test"]) + len(w.posted["mail.example.test:8443"]); n != 0 {
				t.Fatalf("mailbox address sent to a declined origin %d times", n)
			}

			w.approve[tc.want] = true
			res, err := discoverSeed(t, w, "https://mail.example.test")
			if err != nil || res.EWSURL.Host != "third.test" {
				t.Fatalf("approved redirect: %+v, %v", res, err)
			}
		})
	}
}

func TestDiscoverSeed_RedirectFromNonDefaultPortToDefaultPortNeedsConfirmation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["mail.example.test:8443"] = location("https://mail.example.test"+poxPath, http.StatusFound)
	w.https["mail.example.test"] = ewsSettings(outlookXMLNS, seedEWS)
	if _, err := discoverSeed(t, w, "https://mail.example.test:8443"); !errors.Is(err, ErrOriginDeclined) {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(w.confirmed, ","); got != "https://mail.example.test" {
		t.Fatalf("confirmations = %q", got)
	}
}

func TestDiscoverSeed_RedirectAddrKeepsSeedOriginAndAnonymousRequests(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var sawAuthorization atomic.Bool
	w.https["mail.example.test"] = func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuthorization.Store(true)
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if strings.Contains(string(body), "<EMailAddress>user@example.test<") {
			xmlReply(`<Autodiscover xmlns="`+responseNS+`"><Response`+outlookXMLNS+`><Account><Action>redirectAddr</Action>`+
				`<RedirectAddr>user@tenant.example.test</RedirectAddr></Account></Response></Autodiscover>`)(rw, r)
			return
		}
		ewsSettings(outlookXMLNS, seedEWS)(rw, r)
	}
	cfg := w.config("user@example.test")
	cfg.SeedURL = "https://mail.example.test"
	cfg.NewPoster = func(*url.URL) (Poster, error) { return anonymousTestPoster{client: w.tlsClient()}, nil }
	res, err := Discover(t.Context(), cfg)
	if err != nil || res.Email != "user@tenant.example.test" || res.EWSURL.String() != seedEWS {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
	if len(w.confirmed) != 0 || sawAuthorization.Load() {
		t.Fatalf("confirmations = %v, authorization sent = %v", w.confirmed, sawAuthorization.Load())
	}
	if got := strings.Join(w.posted["mail.example.test"], ","); got != "user@example.test,user@tenant.example.test" {
		t.Fatalf("posted addresses = %s", got)
	}
}

func TestDiscoverSeed_InvalidSeedFailsClosedWithoutAnyNetworkCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["example.test"] = ewsSettings(outlookXMLNS, seedEWS)
	w.https["autodiscover.example.test"] = ewsSettings(outlookXMLNS, seedEWS)
	var posters, confirms atomic.Int32
	resolver := &countingResolver{}
	cfg := w.config("user@example.test")
	cfg.SeedURL = "http://mail.example.test/owa"
	cfg.Resolver = resolver
	cfg.NewPoster = func(*url.URL) (Poster, error) { posters.Add(1); return nil, errors.New("must not be called") }
	cfg.Confirm = func(context.Context, string) (bool, error) { confirms.Add(1); return true, nil }

	if _, err := Discover(t.Context(), cfg); !errors.Is(err, ErrInvalidSeed) || errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if posters.Load() != 0 || confirms.Load() != 0 || resolver.calls.Load() != 0 || len(w.plainHits) != 0 || len(w.posted) != 0 {
		t.Fatalf("network activity: posters=%d confirms=%d srv=%d plain=%v posted=%v",
			posters.Load(), confirms.Load(), resolver.calls.Load(), w.plainHits, w.posted)
	}
}

func TestDiscoverSeed_WhitespaceSeedIsIgnored(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.https["autodiscover.example.test"] = ewsSettings(outlookXMLNS, seedEWS)
	res, err := discoverSeed(t, w, "  \t ")
	if err != nil || res.EWSURL.String() != seedEWS {
		t.Fatalf("Discover = %+v, %v", res, err)
	}
}
