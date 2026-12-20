package production

import "time"

const ReleaseAgeLimit = 12 * time.Hour

func (b Batch) ReleaseCreatedTime() time.Time {
	if b.InitialSHA == "" || b.ReleaseBranch == "" {
		return time.Time{}
	}
	created, _ := time.Parse(time.RFC3339Nano, b.ReleaseCreatedAt)
	return created
}

func (b Batch) IsOldRelease(now time.Time) bool {
	created := b.ReleaseCreatedTime()
	return !b.Ended && !created.IsZero() && now.Sub(created) > ReleaseAgeLimit
}
