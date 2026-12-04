package wire

import (
	"strings"
	"testing"
)

func encode(t *testing.T, op Operation, v Version) string {
	t.Helper()
	data, err := EncodeRequest(op, v)
	if err != nil {
		t.Fatalf("EncodeRequest(%s, %s): %v", op.Action(), v, err)
	}
	return string(data)
}

// soapResponse wraps body in an Exchange-style envelope with prefixes.
func soapResponse(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">` +
		`<s:Header><h:ServerVersionInfo MajorVersion="15" MinorVersion="1" MajorBuildNumber="2507" MinorBuildNumber="6" Version="V2017_07_11" ` +
		`xmlns:h="http://schemas.microsoft.com/exchange/services/2006/types"/></s:Header>` +
		`<s:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" ` +
		`xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">` + body + `</s:Body></s:Envelope>`)
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	out, _, err := DecodeResponse[T](soapResponse(body))
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	return out
}

// assertOrder fails unless every fragment occurs in xml, in order.
func assertOrder(t *testing.T, xml string, fragments ...string) {
	t.Helper()
	pos := 0
	for _, f := range fragments {
		i := strings.Index(xml[pos:], f)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", f, xml)
		}
		pos += i + len(f)
	}
}

func assertAbsent(t *testing.T, xml string, fragments ...string) {
	t.Helper()
	for _, f := range fragments {
		if strings.Contains(xml, f) {
			t.Fatalf("unexpected %q in:\n%s", f, xml)
		}
	}
}
