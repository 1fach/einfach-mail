package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
)

// Basic sends RFC 7617 Basic credentials, over https only.
type Basic struct {
	header string
}

var _ HeaderAuthenticator = (*Basic)(nil)

// NewBasic builds a Basic authenticator. The caller may zero password after the
// call.
func NewBasic(username string, password []byte) (*Basic, error) {
	if username == "" {
		return nil, errors.New("basic auth: empty username")
	}
	raw := make([]byte, 0, len(username)+1+len(password))
	raw = append(raw, username...)
	raw = append(raw, ':')
	raw = append(raw, password...)
	header := "Basic " + base64.StdEncoding.EncodeToString(raw)
	clear(raw)
	return &Basic{header: header}, nil
}

func (*Basic) Scheme() Scheme { return SchemeBasic }

func (b *Basic) Authorize(_ context.Context, req *http.Request) error {
	if req.URL.Scheme != "https" {
		return ErrInsecureTransport
	}
	req.Header.Set("Authorization", b.header)
	return nil
}

// Renew reports a 401 as final because Basic credentials never change.
func (*Basic) Renew(_ context.Context, resp *http.Response) (bool, error) {
	return false, ParseDiagnostics(resp.Header).Err()
}
