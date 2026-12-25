package updates

import (
	"errors"
	"regexp"
	"strings"
)

var (
	errInvalidVersion = errors.New("invalid update version")
	versionPattern    = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
)

type Version struct{ value string }

func ParseVersion(raw string) (Version, error) {
	if len(raw) > 128 {
		return Version{}, errInvalidVersion
	}
	value := strings.TrimPrefix(raw, "v")
	if !versionPattern.MatchString(value) {
		return Version{}, errInvalidVersion
	}
	return Version{value: value}, nil
}

func (v Version) String() string { return v.value }

func (v Version) IsPrerelease() bool {
	release, _, _ := strings.Cut(v.value, "+")
	return strings.Contains(release, "-")
}

func (v Version) Compare(other Version) int {
	a, _, _ := strings.Cut(v.value, "+")
	b, _, _ := strings.Cut(other.value, "+")
	releaseA, preA, _ := strings.Cut(a, "-")
	releaseB, preB, _ := strings.Cut(b, "-")
	if cmp := compareFields(releaseA, releaseB); cmp != 0 {
		return cmp
	}
	switch {
	case preA == preB:
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	default:
		return compareFields(preA, preB)
	}
}

func (v Version) NewerThan(other Version) bool { return v.Compare(other) > 0 }
func (v Version) Equal(other Version) bool     { return v.Compare(other) == 0 }

func compareFields(a, b string) int {
	for a != "" && b != "" {
		var left, right string
		left, a, _ = strings.Cut(a, ".")
		right, b, _ = strings.Cut(b, ".")
		if cmp := compareIdentifiers(left, right); cmp != 0 {
			return cmp
		}
	}
	switch {
	case a != "":
		return 1
	case b != "":
		return -1
	default:
		return 0
	}
}

func compareIdentifiers(a, b string) int {
	numericA, numericB := isDecimal(a), isDecimal(b)
	switch {
	case numericA && numericB:
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(a) < len(b) {
			return -1
		}
		if len(a) > len(b) {
			return 1
		}
	case numericA:
		return -1
	case numericB:
		return 1
	}
	return strings.Compare(a, b)
}

func isDecimal(value string) bool {
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return value != ""
}
