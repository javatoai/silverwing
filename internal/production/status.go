package production

import "silverwing-go/internal/domain"

func unknownStatus() domain.BuildStatus { return normalizeStatus(domain.BuildStatus{}) }
func normalizeStatus(s domain.BuildStatus) domain.BuildStatus {
	if s.Build == "" {
		s.Build = domain.StageUnknown
	}
	if s.Production == "" {
		s.Production = domain.StageUnknown
	}
	return s
}
