// Package autodiscover finds the EWS endpoint of a mailbox with POX
// Autodiscover (MS-OXDSCLI): concurrent prioritized probing, per-candidate
// error isolation, and explicit confirmation before credentials reach any
// origin outside the mailbox domain.
package autodiscover

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/transport"
)

const (
	poxPath           = "/autodiscover/autodiscover.xml"
	probeTimeout      = 15 * time.Second
	maxProbeBodyBytes = 64 << 10
)

// Discovery errors.
var (
	// ErrNotFound wraps the most informative candidate failure.
	ErrNotFound = errors.New("autodiscover found no ews endpoint")
	// ErrAuthRequired reports that the server rejected unauthenticated discovery.
	ErrAuthRequired = errors.New("autodiscover requires authentication")
	// ErrOriginDeclined reports that the user refused an origin.
	ErrOriginDeclined = errors.New("autodiscover origin not confirmed")
	// errSuperseded stops a candidate once a higher-priority one succeeded.
	errSuperseded = errors.New("autodiscover candidate superseded")
)

// Poster sends authenticated requests to one origin; *transport.Client
// satisfies it.
type Poster interface {
	Do(ctx context.Context, req transport.Request) (*transport.Response, error)
	Close()
}

// Resolver looks up DNS SRV records; *net.Resolver satisfies it.
type Resolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
}

// Config configures [Discover].
type Config struct {
	// Email is the mailbox SMTP address.
	Email string
	// NewPoster builds an authenticated client bound to endpoint's origin. It
	// is called only for approved https origins.
	NewPoster func(endpoint *url.URL) (Poster, error)
	// Confirm asks the user whether credentials may be sent to origin
	// ("https://host[:port]"). Calls are serialized and asked once per host.
	// A nil Confirm declines every origin outside the mailbox domain.
	Confirm func(ctx context.Context, origin string) (bool, error)
	// Resolver defaults to net.DefaultResolver.
	Resolver Resolver
	// HTTP sends the unauthenticated plain-HTTP redirect probes. It must not
	// follow redirects; a default client is built when nil.
	HTTP *http.Client
	// SeedURL is an optional HTTPS Exchange homepage or Autodiscover URL that
	// is tried before the mailbox-domain candidates; see [NormalizeSeedURL].
	SeedURL string
}

// Result is a discovered endpoint.
type Result struct {
	EWSURL *url.URL
	// Email is the mailbox address after any <RedirectAddr>.
	Email string
}

// Discover returns the EWS endpoint of cfg.Email. An optional cfg.SeedURL is
// tried first, and only when it fails are the remaining candidates run
// concurrently, returning the result of the highest-priority one that succeeds:
//
//  1. https://autodiscover.<domain>
//  2. https://<domain>
//  3. an unauthenticated http://autodiscover.<domain> redirect to https
//  4. DNS SRV _autodiscover._tcp.<domain>
//
// A candidate equal to the normalized seed is not probed twice. An invalid
// seed fails with [ErrInvalidSeed] before any network activity.
//
// Credentials go only to the origins of the mailbox domain and of the seed
// unless Confirm approves another origin; confirmation prompts for the
// mailbox-domain candidates are only shown once every higher-priority
// candidate has failed.
func Discover(ctx context.Context, cfg Config) (Result, error) {
	seed, err := NormalizeSeedURL(cfg.SeedURL)
	if err != nil {
		return Result{}, err
	}
	email, domain, err := splitAddress(cfg.Email)
	if err != nil {
		return Result{}, err
	}
	if cfg.NewPoster == nil {
		return Result{}, errors.New("autodiscover: NewPoster is required")
	}
	d := newDiscoverer(cfg, domain, seed)
	defer d.closePosters()

	if seed != nil {
		res, err := d.chain(ctx, 0, seed, email, 0)
		if err == nil {
			return res, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, ctxErr
		}
		d.seedErr = err
	}

	var probes []func(context.Context, int) (Result, error)
	for _, host := range []string{"autodiscover." + domain, domain} {
		endpoint := httpsEndpoint(host, 443)
		if seed != nil && canonicalURL(endpoint) == canonicalURL(seed) {
			continue
		}
		probes = append(probes, func(ctx context.Context, turn int) (Result, error) {
			return d.chain(ctx, turn, endpoint, email, 0)
		})
	}
	probes = append(probes,
		func(ctx context.Context, turn int) (Result, error) {
			return d.redirectProbe(ctx, turn, "autodiscover."+domain, email)
		},
		func(ctx context.Context, turn int) (Result, error) {
			return d.srv(ctx, turn, domain, email)
		},
	)
	return d.race(ctx, probes)
}

// race runs every probe concurrently and returns the earliest-listed
// success, or the most informative failure once all probes failed.
func (d *discoverer) race(ctx context.Context, probes []func(context.Context, int) (Result, error)) (Result, error) {
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]Result, len(probes))
	d.errs = make([]error, len(probes))
	d.done = make([]chan struct{}, len(probes))
	for i := range probes {
		d.done[i] = make(chan struct{})
	}
	for i, probe := range probes {
		go func() {
			defer close(d.done[i])
			results[i], d.errs[i] = probe(probeCtx, i)
		}()
	}
	winner := -1
	for i := range probes {
		<-d.done[i]
		if d.errs[i] == nil {
			winner = i
			break
		}
	}
	cancel()
	for _, done := range d.done {
		<-done
	}
	if winner >= 0 {
		return results[winner], nil
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return Result{}, fmt.Errorf("%w: %w", ErrNotFound, mostInformative(append([]error{d.seedErr}, d.errs...)))
}

type discoverer struct {
	cfg      Config
	resolver Resolver
	http     *http.Client
	// trusted holds the origin keys that receive credentials without a prompt.
	trusted map[string]bool
	// seedErr is the failure of the explicit seed candidate, if one was tried.
	seedErr error
	// done[i] closes once candidate i stored its outcome in errs[i]; a
	// candidate prompts only after every earlier candidate failed.
	done []chan struct{}
	errs []error

	confirmMu sync.Mutex
	decisions map[string]bool

	postersMu sync.Mutex
	posters   map[string]Poster
}

func newDiscoverer(cfg Config, domain string, seed *url.URL) *discoverer {
	d := &discoverer{
		cfg:       cfg,
		resolver:  cfg.Resolver,
		http:      cfg.HTTP,
		trusted:   map[string]bool{"autodiscover." + domain: true, domain: true},
		decisions: map[string]bool{},
		posters:   map[string]Poster{},
	}
	if seed != nil {
		d.trusted[originKey(seed)] = true
	}
	if d.resolver == nil {
		d.resolver = net.DefaultResolver
	}
	if d.http == nil {
		d.http = &http.Client{
			Timeout:       probeTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return d
}

func httpsEndpoint(host string, port uint16) *url.URL {
	if port != 443 {
		host = net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	return &url.URL{Scheme: "https", Host: host, Path: poxPath}
}

// chain POSTs to target and follows HTTP, RedirectUrl, and RedirectAddr
// redirects until settings, an error, or the redirect limit.
func (d *discoverer) chain(ctx context.Context, turn int, target *url.URL, email string, hops int) (Result, error) {
	visited := map[string]bool{}
	for ; ; hops++ {
		if hops > maxRedirects {
			return Result{}, ErrTooManyRedirects
		}
		key := target.String() + "\x00" + strings.ToLower(email)
		if visited[key] {
			return Result{}, ErrRedirectCycle
		}
		visited[key] = true
		if err := d.approve(ctx, turn, target); err != nil {
			return Result{}, err
		}
		resp, err := d.post(ctx, target, email)
		if err != nil {
			return Result{}, err
		}
		if isRedirectStatus(resp.StatusCode) {
			if target, err = redirectTarget(resp.Header.Get("Location"), target); err != nil {
				return Result{}, err
			}
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return Result{}, fmt.Errorf("%w: %s returned HTTP 401", ErrAuthRequired, target.Host)
		}
		if resp.StatusCode != http.StatusOK {
			return Result{}, fmt.Errorf("autodiscover %s: HTTP %d", target.Host, resp.StatusCode)
		}
		pox, err := parseResponse(resp.Body)
		if err != nil {
			return Result{}, err
		}
		switch pox.action {
		case actionRedirectAddr:
			if email, _, err = splitAddress(pox.redirectAddr); err != nil {
				return Result{}, err
			}
		case actionRedirectURL:
			if target, err = redirectTarget(pox.redirectURL, nil); err != nil {
				return Result{}, err
			}
		default:
			ews, err := redirectTarget(pox.ewsURL, nil)
			if err != nil {
				return Result{}, fmt.Errorf("%w: %w", errNoEWSURL, err)
			}
			return Result{EWSURL: ews, Email: email}, nil
		}
	}
}

func (d *discoverer) post(ctx context.Context, target *url.URL, email string) (*transport.Response, error) {
	body, err := encodeRequest(email)
	if err != nil {
		return nil, err
	}
	poster, err := d.poster(target)
	if err != nil {
		return nil, err
	}
	return poster.Do(ctx, transport.Request{URL: target, Body: body, Idempotent: true})
}

func (d *discoverer) poster(target *url.URL) (Poster, error) {
	origin := target.Scheme + "://" + strings.ToLower(target.Host)
	d.postersMu.Lock()
	defer d.postersMu.Unlock()
	if p, ok := d.posters[origin]; ok {
		return p, nil
	}
	p, err := d.cfg.NewPoster(&url.URL{Scheme: target.Scheme, Host: target.Host, Path: poxPath})
	if err != nil {
		return nil, fmt.Errorf("autodiscover client for %s: %w", target.Host, err)
	}
	d.posters[origin] = p
	return p, nil
}

func (d *discoverer) closePosters() {
	d.postersMu.Lock()
	defer d.postersMu.Unlock()
	for _, p := range d.posters {
		p.Close()
	}
}

// approve allows the mailbox domain's own https origins and the user's seed
// origin, and asks the user, once per host, for any other origin after all
// earlier turns failed.
func (d *discoverer) approve(ctx context.Context, turn int, target *url.URL) error {
	host := strings.ToLower(target.Host)
	if d.trusted[originKey(target)] {
		return nil
	}
	for earlier, done := range d.done[:turn] {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if d.errs[earlier] == nil {
			return errSuperseded
		}
	}
	d.confirmMu.Lock()
	defer d.confirmMu.Unlock()
	approved, asked := d.decisions[host]
	if !asked && d.cfg.Confirm != nil {
		var err error
		if approved, err = d.cfg.Confirm(ctx, "https://"+host); err != nil {
			return err
		}
		d.decisions[host] = approved
	}
	if !approved {
		return fmt.Errorf("%w: %s", ErrOriginDeclined, host)
	}
	return nil
}

// redirectProbe GETs http://host/autodiscover/autodiscover.xml without
// credentials and continues at the https redirect target.
func (d *discoverer) redirectProbe(ctx context.Context, turn int, host, email string) (Result, error) {
	probe := &url.URL{Scheme: "http", Host: host, Path: poxPath}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probe.String(), nil)
	if err != nil {
		return Result{}, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return Result{}, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxProbeBodyBytes))
	_ = resp.Body.Close()
	if !isRedirectStatus(resp.StatusCode) {
		return Result{}, fmt.Errorf("%w: %s answered HTTP %d", errMissingRedirect, host, resp.StatusCode)
	}
	target, err := redirectTarget(resp.Header.Get("Location"), probe)
	if err != nil {
		return Result{}, err
	}
	return d.chain(ctx, turn, target, email, 1)
}

// srv tries the _autodiscover._tcp records in priority order. Port 80
// targets only get the unauthenticated redirect probe, never TLS.
func (d *discoverer) srv(ctx context.Context, turn int, domain, email string) (Result, error) {
	_, records, err := d.resolver.LookupSRV(ctx, "autodiscover", "tcp", domain)
	if err != nil {
		return Result{}, fmt.Errorf("autodiscover srv lookup: %w", err)
	}
	slices.SortStableFunc(records, func(a, b *net.SRV) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(b.Weight, a.Weight))
	})
	errs := []error{}
	for _, rec := range records {
		host := strings.ToLower(strings.TrimSuffix(rec.Target, "."))
		var (
			res Result
			err error
		)
		switch {
		case !validDomain(host) || rec.Port == 0:
			err = fmt.Errorf("%w: srv target %q port %d", ErrInvalidRedirect, rec.Target, rec.Port)
		case rec.Port == 80:
			res, err = d.redirectProbe(ctx, turn, host, email)
		default:
			res, err = d.chain(ctx, turn, httpsEndpoint(host, rec.Port), email, 0)
		}
		if err == nil {
			return res, nil
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return Result{}, errors.New("autodiscover srv: no records")
	}
	return Result{}, mostInformative(errs)
}

// Error signal ranks; higher is more informative.
const (
	rankNetwork = iota
	rankDeclined
	rankPOX
	rankAuth
)

func signal(err error) int {
	var (
		certErr  *tls.CertificateVerificationError
		alertErr tls.AlertError
		poxErr   *POXError
	)
	switch {
	case errors.Is(err, auth.ErrAuthFailed), errors.Is(err, auth.ErrPasswordExpired), errors.Is(err, auth.ErrGrantRevoked),
		errors.Is(err, ErrAuthRequired), errors.As(err, &certErr), errors.As(err, &alertErr):
		return rankAuth
	case errors.As(err, &poxErr), errors.Is(err, errNoEWSURL):
		return rankPOX
	case errors.Is(err, ErrOriginDeclined):
		return rankDeclined
	default:
		return rankNetwork
	}
}

// mostInformative returns the highest-signal error, preferring earlier
// (higher-priority) candidates on ties.
func mostInformative(errs []error) error {
	var best error
	for _, err := range errs {
		if err != nil && (best == nil || signal(err) > signal(best)) {
			best = err
		}
	}
	return best
}
