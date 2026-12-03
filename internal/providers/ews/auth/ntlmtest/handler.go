package ntlmtest

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

type connKey struct{}

type connState struct {
	mu            sync.Mutex
	negotiate     []byte
	challenge     []byte
	authenticated bool
	epoch         int64
}

// Handler emulates IIS connection-scoped NTLM in front of next. Install
// [Handler.ConnContext] as the server's http.Server.ConnContext.
type Handler struct {
	Server *Server
	Next   http.Handler
	// NonPersistent makes the handler send `Persistent-Auth: false` and forget
	// the connection's authentication after each authenticated request.
	NonPersistent bool
	// FoldChallenges sends every challenge on one comma-folded
	// WWW-Authenticate line (`Negotiate, NTLM <token>, Basic realm="mail"`).
	FoldChallenges bool

	// Handshakes counts successful AUTHENTICATE verifications.
	Handshakes atomic.Int64
	// Rejected401 counts 401 responses that carried a non-empty request body.
	Rejected401 atomic.Int64
	// BodyBytes counts request body bytes received across all requests.
	BodyBytes atomic.Int64
	// LastAuth is the most recent verified AUTHENTICATE_MESSAGE.
	epoch    atomic.Int64
	lastMu   sync.Mutex
	lastAuth Authenticate
	lastErr  error
}

// ConnContext attaches per-connection NTLM state.
func (h *Handler) ConnContext(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, &connState{})
}

// Revoke drops the authentication of every open connection while keeping the
// sockets alive, as IIS does when its connection-auth cache is cleared.
func (h *Handler) Revoke() { h.epoch.Add(1) }

// LastAuth returns the most recent verified message and verification error.
func (h *Handler) LastAuth() (Authenticate, error) {
	h.lastMu.Lock()
	defer h.lastMu.Unlock()
	return h.lastAuth, h.lastErr
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	h.BodyBytes.Add(int64(len(body)))
	state, _ := r.Context().Value(connKey{}).(*connState)
	state.mu.Lock()
	defer state.mu.Unlock()

	token, hasToken := strings.CutPrefix(r.Header.Get("Authorization"), "NTLM ")
	if state.authenticated && state.epoch == h.epoch.Load() && !hasToken {
		h.serveNext(w, r, body, state)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(token)
	if !hasToken || err != nil || len(raw) < 12 {
		h.rejectInitial(w, body)
		return
	}
	switch raw[8] {
	case 1:
		state.negotiate = raw
		state.challenge = h.Server.Challenge()
		challenge := "NTLM " + base64.StdEncoding.EncodeToString(state.challenge)
		if h.FoldChallenges {
			challenge = "Negotiate, " + challenge + `, Basic realm="mail"`
		}
		h.reject(w, body, challenge)
	case 3:
		auth, verr := h.Server.Verify(state.negotiate, state.challenge, raw)
		h.lastMu.Lock()
		h.lastAuth, h.lastErr = auth, verr
		h.lastMu.Unlock()
		if verr != nil {
			h.reject(w, body, "NTLM")
			return
		}
		h.Handshakes.Add(1)
		state.authenticated = true
		state.epoch = h.epoch.Load()
		h.serveNext(w, r, body, state)
	default:
		h.reject(w, body, "NTLM")
	}
}

func (h *Handler) serveNext(w http.ResponseWriter, r *http.Request, body []byte, state *connState) {
	if h.NonPersistent {
		w.Header().Set("Persistent-Auth", "false")
		state.authenticated = false
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	h.Next.ServeHTTP(w, r)
}

func (h *Handler) rejectInitial(w http.ResponseWriter, body []byte) {
	if h.FoldChallenges {
		h.reject(w, body, "Negotiate, NTLM, Basic realm=\"mail\"")
		return
	}
	h.reject(w, body, "Negotiate", "NTLM")
}

func (h *Handler) reject(w http.ResponseWriter, body []byte, challenges ...string) {
	if len(body) > 0 {
		h.Rejected401.Add(1)
	}
	for _, c := range challenges {
		w.Header().Add("WWW-Authenticate", c)
	}
	w.WriteHeader(http.StatusUnauthorized)
}
