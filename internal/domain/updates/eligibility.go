package updates

type InstallEligibility int

const (
	EligibilityUnknown InstallEligibility = iota
	EligibilitySelfUpdating
	EligibilityDevelopmentBuild
	EligibilityPackageManaged
	EligibilityUnconfigured
)

func (e InstallEligibility) Valid() bool {
	return e >= EligibilitySelfUpdating && e <= EligibilityUnconfigured
}

func (e InstallEligibility) CanSelfUpdate() bool  { return e == EligibilitySelfUpdating }
func (e InstallEligibility) ShowInSettings() bool { return e.CanSelfUpdate() }

func (e InstallEligibility) String() string {
	switch e {
	case EligibilitySelfUpdating:
		return "self-updating"
	case EligibilityDevelopmentBuild:
		return "development build"
	case EligibilityPackageManaged:
		return "package-managed"
	case EligibilityUnconfigured:
		return "unconfigured"
	default:
		return "unknown"
	}
}
