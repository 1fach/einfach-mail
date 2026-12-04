package autodiscover

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// POX (MS-OXDSCLI "plain old XML") namespaces.
const (
	requestNS  = "http://schemas.microsoft.com/exchange/autodiscover/outlook/requestschema/2006"
	responseNS = "http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006"
	outlookNS  = "http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a"
)

// Response limits.
const (
	MaxResponseBytes = 1 << 20
	maxDepth         = 32
)

// errMalformed reports a body that is not a POX Autodiscover document, such
// as an HTML page served with 200 OK.
var errMalformed = errors.New("not an autodiscover response")

// errNoEWSURL reports a settings response without a usable EWS URL.
var errNoEWSURL = errors.New("autodiscover settings carry no ews url")

// POXError is an <Error> returned by the Autodiscover service.
type POXError struct {
	Code    string
	Message string
}

func (e *POXError) Error() string {
	return "autodiscover error " + e.Code + ": " + e.Message
}

type poxRequest struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/autodiscover/outlook/requestschema/2006 Autodiscover"`
	Request struct {
		EMailAddress             string `xml:"EMailAddress"`
		AcceptableResponseSchema string `xml:"AcceptableResponseSchema"`
	} `xml:"Request"`
}

func encodeRequest(email string) ([]byte, error) {
	var req poxRequest
	req.Request.EMailAddress = email
	req.Request.AcceptableResponseSchema = outlookNS
	out, err := xml.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode autodiscover request: %w", err)
	}
	return append([]byte(xml.Header), out...), nil
}

// Actions of an <Account>.
const (
	actionSettings     = "settings"
	actionRedirectAddr = "redirectaddr"
	actionRedirectURL  = "redirecturl"
)

// poxResponse is the decoded, validated part of a POX response.
type poxResponse struct {
	action       string
	redirectAddr string
	redirectURL  string
	ewsURL       string
}

type poxDocument struct {
	XMLName  xml.Name
	Response struct {
		XMLName xml.Name
		Error   *struct {
			Code    string `xml:"ErrorCode"`
			Message string `xml:"Message"`
		} `xml:"Error"`
		Account struct {
			Action       string     `xml:"Action"`
			RedirectAddr string     `xml:"RedirectAddr"`
			RedirectURL  string     `xml:"RedirectUrl"`
			Protocols    []protocol `xml:"Protocol"`
		} `xml:"Account"`
	} `xml:"Response"`
}

// protocol is one <Protocol>; its type is a <Type> child or a Type
// attribute depending on the server generation.
type protocol struct {
	Type     string `xml:"Type"`
	TypeAttr string `xml:"Type,attr"`
	EwsURL   string `xml:"EwsUrl"`
	ASURL    string `xml:"ASUrl"`
}

// protocolPriority orders protocol types; lower wins.
var protocolPriority = map[string]int{"EXPR": 0, "EXHTTP": 1, "EXCH": 2, "WEB": 3}

func parseResponse(data []byte) (poxResponse, error) {
	if len(data) > MaxResponseBytes {
		return poxResponse{}, fmt.Errorf("%w: body exceeds %d bytes", errMalformed, MaxResponseBytes)
	}
	if err := checkStructure(data); err != nil {
		return poxResponse{}, err
	}
	var doc poxDocument
	if err := xml.Unmarshal(data, &doc); err != nil {
		return poxResponse{}, fmt.Errorf("%w: %w", errMalformed, err)
	}
	resp := doc.Response
	if doc.XMLName.Local != "Autodiscover" || doc.XMLName.Space != responseNS || resp.XMLName.Local != "Response" ||
		(resp.XMLName.Space != outlookNS && resp.XMLName.Space != responseNS && resp.XMLName.Space != "") {
		return poxResponse{}, fmt.Errorf("%w: unexpected document element %s %s", errMalformed, doc.XMLName.Space, doc.XMLName.Local)
	}
	if e := resp.Error; e != nil {
		return poxResponse{}, &POXError{Code: strings.TrimSpace(e.Code), Message: strings.TrimSpace(e.Message)}
	}
	return interpretAccount(resp.Account.Action, resp.Account.RedirectAddr, resp.Account.RedirectURL, resp.Account.Protocols)
}

// interpretAccount resolves the <Account> action, inferring it from the
// redirect elements when a server omits <Action>.
func interpretAccount(action, redirectAddr, redirectURL string, protocols []protocol) (poxResponse, error) {
	out := poxResponse{
		action:       strings.ToLower(strings.TrimSpace(action)),
		redirectAddr: strings.TrimSpace(redirectAddr),
		redirectURL:  strings.TrimSpace(redirectURL),
	}
	if out.action == "" {
		switch {
		case out.redirectURL != "":
			out.action = actionRedirectURL
		case out.redirectAddr != "":
			out.action = actionRedirectAddr
		default:
			out.action = actionSettings
		}
	}
	switch out.action {
	case actionSettings:
		out.ewsURL = selectEWSURL(protocols)
		if out.ewsURL == "" {
			return poxResponse{}, errNoEWSURL
		}
	case actionRedirectAddr, actionRedirectURL:
	default:
		return poxResponse{}, fmt.Errorf("%w: unknown action %q", errMalformed, action)
	}
	return out, nil
}

// selectEWSURL picks the EWS URL of the highest-priority protocol, preferring
// EwsUrl over ASUrl within one protocol.
func selectEWSURL(protocols []protocol) string {
	best, bestRank := "", len(protocolPriority)
	for _, p := range protocols {
		kind := p.Type
		if kind == "" {
			kind = p.TypeAttr
		}
		rank, known := protocolPriority[strings.ToUpper(strings.TrimSpace(kind))]
		if !known || rank >= bestRank {
			continue
		}
		if u := cmp.Or(strings.TrimSpace(p.EwsURL), strings.TrimSpace(p.ASURL)); u != "" {
			best, bestRank = u, rank
		}
	}
	return best
}

// checkStructure rejects DTDs and pathological nesting before decoding.
func checkStructure(data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	depth := 0
	for {
		tok, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errMalformed, err)
		}
		switch tok.(type) {
		case xml.Directive:
			return fmt.Errorf("%w: document type declarations are not allowed", errMalformed)
		case xml.StartElement:
			if depth++; depth > maxDepth {
				return fmt.Errorf("%w: nesting deeper than %d", errMalformed, maxDepth)
			}
		case xml.EndElement:
			depth--
		}
	}
}
