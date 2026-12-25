package wire

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

type ResponseClass string

const (
	ClassSuccess ResponseClass = "Success"
	ClassWarning ResponseClass = "Warning"
	ClassError   ResponseClass = "Error"
)

const (
	CodeItemNotFound                 = "ErrorItemNotFound"
	CodeFolderNotFound               = "ErrorFolderNotFound"
	CodeCalendarFolderInvalid        = "ErrorCalendarFolderIsInvalidForCalendarView"
	CodeSchemaValidation             = "ErrorSchemaValidation"
	CodeInvalidPropertyRequest       = "ErrorInvalidPropertyRequest"
	CodeInvalidPropertyForOperation  = "ErrorInvalidPropertyForOperation"
	CodeQueryFilterTooLong           = "ErrorQueryFilterTooLong"
	CodeInvalidIndexedPagingParams   = "ErrorInvalidIndexedPagingParameters"
	CodeInvalidServerVersion         = "ErrorInvalidServerVersion"
	CodeInvalidSyncStateData         = "ErrorInvalidSyncStateData"
	CodeCalendarViewRangeTooBig      = "ErrorCalendarViewRangeTooBig"
	CodeNameResolutionNoResults      = "ErrorNameResolutionNoResults"
	CodeServerBusy                   = "ErrorServerBusy"
	CodeInternalServerError          = "ErrorInternalServerError"
	CodeInternalServerTransientError = "ErrorInternalServerTransientError"
	CodeExceededConnectionCount      = "ErrorExceededConnectionCount"
	CodeMailboxStoreUnavailable      = "ErrorMailboxStoreUnavailable"
	CodeADUnavailable                = "ErrorADUnavailable"
	CodeTimeoutExpired               = "ErrorTimeoutExpired"
)

// MaxBackOff caps server-advised BackOffMilliseconds.
const MaxBackOff = 5 * time.Minute

type ResponseMessage struct {
	Class      ResponseClass `xml:"ResponseClass,attr"`
	Code       string        `xml:"ResponseCode"`
	Text       string        `xml:"MessageText"`
	MessageXML MessageXML    `xml:"MessageXml"`
}

// Err returns a [*ResponseError] for class Error, else nil. Warnings are
// non-fatal. Inspect them with [ResponseMessage.Warning].
func (m ResponseMessage) Err() error {
	if m.Class != ClassError {
		return nil
	}
	return m.responseError()
}

func (m ResponseMessage) Warning() *ResponseError {
	if m.Class != ClassWarning {
		return nil
	}
	return m.responseError()
}

func (m ResponseMessage) responseError() *ResponseError {
	return &ResponseError{Code: m.Code, Text: m.Text, BackOff: m.MessageXML.BackOff()}
}

type ResponseError struct {
	Code string
	// Text is the server's MessageText. It may quote private values, so it is
	// excluded from Error().
	Text    string
	BackOff time.Duration
}

func (e *ResponseError) Error() string { return "ews response error: " + e.Code }

type MessageXML struct {
	Values []MessageValue `xml:"Value"`
}

type MessageValue struct {
	Name  string `xml:"Name,attr"`
	Value string `xml:",chardata"`
}

func (x MessageXML) BackOff() time.Duration {
	for _, v := range x.Values {
		if v.Name != "BackOffMilliseconds" {
			continue
		}
		ms, err := strconv.ParseInt(strings.TrimSpace(v.Value), 10, 64)
		if err != nil || ms <= 0 {
			return 0
		}
		return time.Duration(min(ms, MaxBackOff.Milliseconds())) * time.Millisecond
	}
	return 0
}

func HasCode(err error, codes ...string) bool {
	var code string
	var re *ResponseError
	var fault *SoapFault
	switch {
	case errors.As(err, &re):
		code = re.Code
	case errors.As(err, &fault):
		code = fault.Code()
	default:
		return false
	}
	for _, c := range codes {
		if c == code {
			return true
		}
	}
	return false
}

type Throttle struct {
	Code    string
	BackOff time.Duration
}

// faultThrottleCodes are HTTP 500 SOAP Fault codes that mean "busy, not
// executed". messageThrottleCodes are the HTTP 200 Error-class equivalents.
var (
	faultThrottleCodes = map[string]bool{
		CodeServerBusy:                   true,
		CodeExceededConnectionCount:      true,
		CodeInternalServerTransientError: true,
		CodeMailboxStoreUnavailable:      true,
		CodeADUnavailable:                true,
		CodeTimeoutExpired:               true,
	}
	messageThrottleCodes = map[string]bool{
		CodeServerBusy:                   true,
		CodeInternalServerError:          true,
		CodeExceededConnectionCount:      true,
		CodeInternalServerTransientError: true,
	}
)

func throttleFrom(codes map[string]bool, code string, backOff time.Duration) *Throttle {
	if !codes[code] {
		return nil
	}
	return &Throttle{Code: code, BackOff: backOff}
}

// genericResponse reads the response messages of any operation, including
// single-message responses such as GetUserPhotoResponse.
type genericResponse struct {
	ResponseMessage
	Messages List[ResponseMessage] `xml:"ResponseMessages"`
}

// scanThrottle finds the first Error-class message whose code signals a busy
// server. Warnings and nested values never trigger throttling.
func scanThrottle(clean []byte) (*Throttle, error) {
	var env responseEnvelope[genericResponse]
	if err := decodeStrict(clean, &env); err != nil {
		return nil, err
	}
	if env.Body.Content == nil {
		return nil, nil
	}
	messages := append([]ResponseMessage{env.Body.Content.ResponseMessage}, env.Body.Content.Messages.Items...)
	for _, m := range messages {
		if m.Class != ClassError {
			continue
		}
		if t := throttleFrom(messageThrottleCodes, m.Code, m.MessageXML.BackOff()); t != nil {
			return t, nil
		}
	}
	return nil, nil
}
