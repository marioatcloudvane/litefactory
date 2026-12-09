package schedule

import "time"

// NightlyDue reports whether a nightly job is due at now: it is due when the
// latest nightly slot at or before now, hour:00 in loc, is later than last,
// the start of the previous nightly run. A zero last means no run yet, so the
// job is due. A nil loc means UTC; an hour outside 0..23 is clamped into it.
func NightlyDue(last, now time.Time, hour int, loc *time.Location) bool {
	if loc == nil {
		loc = time.UTC
	}
	hour = min(max(hour, 0), 23)
	local := now.In(loc)
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, 0, 0, 0, loc)
	if slot.After(now) {
		slot = time.Date(local.Year(), local.Month(), local.Day()-1, hour, 0, 0, 0, loc)
	}
	return last.IsZero() || last.Before(slot)
}
