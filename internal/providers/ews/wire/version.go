// Package wire is the encoding/xml codec for EWS SOAP: the envelope, version
// negotiation, faults, response classes, shared primitives, and the folder,
// mail, calendar, and contacts/GAL operations. It performs no I/O.
package wire

import (
	"errors"
	"fmt"
	"strings"
)

// XML namespaces used by EWS.
const (
	NSMessages = "http://schemas.microsoft.com/exchange/services/2006/messages"
	NSTypes    = "http://schemas.microsoft.com/exchange/services/2006/types"
)

// Version is an EWS RequestServerVersion schema, ordered oldest first.
type Version int

// Supported schema versions. Requests never exceed [MaxVersion].
const (
	Exchange2007SP1 Version = iota + 1
	Exchange2010
	Exchange2010SP1
	Exchange2010SP2
	Exchange2013
	Exchange2013SP1

	// BaselineVersion starts every new endpoint session.
	BaselineVersion = Exchange2007SP1
	// MaxVersion caps outbound RequestServerVersion.
	MaxVersion = Exchange2013SP1
)

var versionTokens = map[Version]string{
	Exchange2007SP1: "Exchange2007_SP1",
	Exchange2010:    "Exchange2010",
	Exchange2010SP1: "Exchange2010_SP1",
	Exchange2010SP2: "Exchange2010_SP2",
	Exchange2013:    "Exchange2013",
	Exchange2013SP1: "Exchange2013_SP1",
}

// String returns the schema token, e.g. "Exchange2010_SP1".
func (v Version) String() string {
	if token, ok := versionTokens[v]; ok {
		return token
	}
	return fmt.Sprintf("Version(%d)", int(v))
}

// Lower returns the next older version, or v when already at the baseline.
func (v Version) Lower() Version {
	return max(v-1, BaselineVersion)
}

// ErrUnsupportedVersion is matched by [*VersionError].
var ErrUnsupportedVersion = errors.New("operation not supported by the negotiated ews version")

// VersionError reports an operation gated above the negotiated version.
type VersionError struct {
	Operation  string
	Required   Version
	Negotiated Version
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("%s requires %s, server negotiated %s", e.Operation, e.Required, e.Negotiated)
}

// Is matches [ErrUnsupportedVersion].
func (e *VersionError) Is(target error) bool { return target == ErrUnsupportedVersion }

// ServerVersionInfo is the <h:ServerVersionInfo> response header.
type ServerVersionInfo struct {
	MajorVersion     int    `xml:"MajorVersion,attr"`
	MinorVersion     int    `xml:"MinorVersion,attr"`
	MajorBuildNumber int    `xml:"MajorBuildNumber,attr"`
	MinorBuildNumber int    `xml:"MinorBuildNumber,attr"`
	Version          string `xml:"Version,attr"`
}

// Negotiated maps the header to the highest supported request schema. A known
// Version token wins; newer tokens (V2_x, V201x_..., Exchange2016+) map to
// [MaxVersion]; otherwise the build numbers decide.
func (i ServerVersionInfo) Negotiated() Version {
	token := strings.TrimSpace(i.Version)
	for v, known := range versionTokens {
		if strings.EqualFold(token, known) {
			return v
		}
	}
	if strings.EqualFold(token, "Exchange2007") {
		return BaselineVersion
	}
	if isNewerToken(token) {
		return MaxVersion
	}
	return i.fromBuild()
}

func isNewerToken(token string) bool {
	upper := strings.ToUpper(token)
	return strings.HasPrefix(upper, "V2") || (strings.HasPrefix(upper, "EXCHANGE20") && upper > "EXCHANGE2013_SP1")
}

// fromBuild applies the numeric fallback; 15.0.847.32 is Exchange 2013 SP1.
func (i ServerVersionInfo) fromBuild() Version {
	switch {
	case i.MajorVersion > 15,
		i.MajorVersion == 15 && i.MinorVersion >= 1,
		i.MajorVersion == 15 && buildAtLeast(i.MajorBuildNumber, i.MinorBuildNumber, 847, 32):
		return Exchange2013SP1
	case i.MajorVersion == 15:
		return Exchange2013
	case i.MajorVersion == 14 && i.MinorVersion >= 2:
		return Exchange2010SP2
	case i.MajorVersion == 14 && i.MinorVersion == 1:
		return Exchange2010SP1
	case i.MajorVersion == 14:
		return Exchange2010
	default:
		return BaselineVersion
	}
}

func buildAtLeast(major, minor, wantMajor, wantMinor int) bool {
	return major > wantMajor || major == wantMajor && minor >= wantMinor
}
