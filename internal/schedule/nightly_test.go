package schedule

import (
	"testing"
	"time"
)

func TestNightlyDue(t *testing.T) {
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	for _, tc := range []struct {
		name      string
		last, now time.Time
		loc       *time.Location
		want      bool
	}{
		{"no run yet", time.Time{}, at(9, 10, 0), time.UTC, true},
		{"ran after today's slot", at(9, 2, 5), at(9, 10, 0), time.UTC, false},
		{"ran before today's slot", at(9, 1, 59), at(9, 10, 0), time.UTC, true},
		{"ran exactly at the slot", at(9, 2, 0), at(9, 10, 0), time.UTC, false},
		{"before today's slot, ran after yesterday's", at(8, 3, 0), at(9, 1, 0), time.UTC, false},
		{"before today's slot, ran before yesterday's", at(8, 1, 0), at(9, 1, 0), time.UTC, true},
		{"next day after the slot", at(8, 3, 0), at(9, 2, 0), time.UTC, true},
		{"nil location is utc", at(9, 1, 0), at(9, 2, 30), nil, true},
		{"other zone", at(9, 0, 30), at(9, 1, 30), berlin, true}, // 02:00 Berlin is 01:00 UTC
		{"other zone ran", at(9, 1, 0), at(9, 1, 30), berlin, false},
	} {
		if got := NightlyDue(tc.last, tc.now, 2, tc.loc); got != tc.want {
			t.Errorf("%s: NightlyDue(%v, %v) = %v, want %v", tc.name, tc.last, tc.now, got, tc.want)
		}
	}
}
