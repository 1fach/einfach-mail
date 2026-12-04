package wire

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

// Operation is one EWS SOAP request.
type Operation interface {
	// Action is the operation element name, e.g. "GetFolder".
	Action() string
	// MinVersion is the oldest schema that supports the request as built.
	MinVersion() Version
	// ReadOnly reports a safe read that may be retried.
	ReadOnly() bool
	// Body returns the operation element for the negotiated version v.
	Body(v Version) (any, error)
}

// TimeZoned is implemented by operations that send <t:TimeZoneContext>.
type TimeZoned interface {
	TimeZoneID() string
}

// SOAPAction returns the SOAPAction header value for op.
func SOAPAction(op Operation) string { return NSMessages + "/" + op.Action() }

type requestEnvelope struct {
	XMLName xml.Name      `xml:"http://schemas.xmlsoap.org/soap/envelope/ Envelope"`
	Header  requestHeader `xml:"Header"`
	Body    requestBody   `xml:"Body"`
}

type requestHeader struct {
	Version         requestServerVersion
	TimeZoneContext *TimeZoneContext
}

type requestServerVersion struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/types RequestServerVersion"`
	Version string   `xml:"Version,attr"`
}

// TimeZoneContext is the optional <t:TimeZoneContext> SOAP header (2010+).
type TimeZoneContext struct {
	XMLName    xml.Name           `xml:"http://schemas.microsoft.com/exchange/services/2006/types TimeZoneContext"`
	Definition TimeZoneDefinition `xml:"TimeZoneDefinition"`
}

// TimeZoneDefinition references a Windows time zone by Id.
type TimeZoneDefinition struct {
	ID string `xml:"Id,attr"`
}

type requestBody struct {
	Operation any
}

// EncodeRequest builds the SOAP envelope for op at version v.
func EncodeRequest(op Operation, v Version) ([]byte, error) {
	if required := op.MinVersion(); v < required {
		return nil, &VersionError{Operation: op.Action(), Required: required, Negotiated: v}
	}
	body, err := op.Body(v)
	if err != nil {
		return nil, fmt.Errorf("build %s: %w", op.Action(), err)
	}
	env := requestEnvelope{
		Header: requestHeader{Version: requestServerVersion{Version: min(v, MaxVersion).String()}},
		Body:   requestBody{Operation: body},
	}
	if tz, ok := op.(TimeZoned); ok && v >= Exchange2010 && tz.TimeZoneID() != "" {
		env.Header.TimeZoneContext = &TimeZoneContext{Definition: TimeZoneDefinition{ID: tz.TimeZoneID()}}
	}
	out, err := xml.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", op.Action(), err)
	}
	return append([]byte(xml.Header), out...), nil
}

// Meta carries response-level information outside the operation payload.
type Meta struct {
	// ServerVersion is nil when the header is absent (common on faults).
	ServerVersion *ServerVersionInfo
	// Throttle is non-nil when the response is a busy-server signal.
	Throttle *Throttle
}

type responseEnvelope[T any] struct {
	XMLName xml.Name `xml:"Envelope"`
	Header  struct {
		ServerVersionInfo *ServerVersionInfo `xml:"ServerVersionInfo"`
	} `xml:"Header"`
	Body struct {
		Fault   *faultElement `xml:"Fault"`
		Content *T            `xml:",any"`
	} `xml:"Body"`
}

// ErrMalformedResponse reports a body that is not a usable SOAP envelope.
var ErrMalformedResponse = errors.New("malformed ews soap response")

// DecodeResponse sanitizes and decodes a SOAP response. A SOAP Fault is
// returned as a [*SoapFault] error together with the metadata.
func DecodeResponse[T any](data []byte) (T, Meta, error) {
	var zero T
	clean := Sanitize(data)
	var env responseEnvelope[T]
	if err := decodeStrict(clean, &env); err != nil {
		return zero, Meta{}, fmt.Errorf("%w: %w", ErrMalformedResponse, err)
	}
	meta := Meta{ServerVersion: env.Header.ServerVersionInfo}
	if f := env.Body.Fault; f != nil {
		fault := f.fault()
		meta.Throttle = throttleFrom(faultThrottleCodes, fault.Code(), fault.MessageXML.BackOff())
		return zero, meta, fault
	}
	if env.Body.Content == nil {
		return zero, meta, fmt.Errorf("%w: empty soap body", ErrMalformedResponse)
	}
	throttle, err := scanThrottle(clean)
	if err != nil {
		return zero, meta, err
	}
	meta.Throttle = throttle
	return *env.Body.Content, meta, nil
}

func decodeStrict(data []byte, v any) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	return dec.Decode(v)
}

type faultElement struct {
	Code   string `xml:"faultcode"`
	String string `xml:"faultstring"`
	Detail struct {
		ResponseCode string     `xml:"ResponseCode"`
		Message      string     `xml:"Message"`
		MessageXML   MessageXML `xml:"MessageXml"`
	} `xml:"detail"`
}

func (f *faultElement) fault() *SoapFault {
	code := strings.TrimSpace(f.Code)
	if _, local, ok := strings.Cut(code, ":"); ok {
		code = local
	}
	return &SoapFault{
		FaultCode:    code,
		FaultString:  strings.TrimSpace(f.String),
		ResponseCode: strings.TrimSpace(f.Detail.ResponseCode),
		MessageText:  strings.TrimSpace(f.Detail.Message),
		MessageXML:   f.Detail.MessageXML,
	}
}

// SoapFault is a SOAP 1.1 Fault, typically sent with HTTP 500.
type SoapFault struct {
	// FaultCode has its namespace prefix stripped, e.g. "ErrorSchemaValidation".
	FaultCode    string
	FaultString  string
	ResponseCode string
	MessageText  string
	MessageXML   MessageXML
}

// Code returns the EWS ResponseCode, falling back to FaultCode.
func (f *SoapFault) Code() string {
	if f.ResponseCode != "" {
		return f.ResponseCode
	}
	return f.FaultCode
}

func (f *SoapFault) Error() string { return "ews soap fault: " + f.Code() }
