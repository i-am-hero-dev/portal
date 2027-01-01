package vault

// The unexported helpers the external tests (which import mocks) need.
var (
	HashSecret  = hashSecret
	FromOwnSite = fromOwnSite
)

// ForgetUsageReports lets the next usage report through, as if the minimal gap had passed.
func ForgetUsageReports(s *Service) { clear(s.usage.last) }
