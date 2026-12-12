package runtime

import (
	"sync"
	"testing"
	"time"
)

func TestDiscoveryScheduleConcurrentRepositoriesKeepIndependentDeadlines(t *testing.T) {
	t.Parallel()
	schedule := NewDiscoverySchedule(time.Hour)
	at := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	var workers sync.WaitGroup
	for repo := int64(1); repo <= 16; repo++ {
		workers.Go(func() {
			for i := 0; i < 100; i++ {
				schedule.ListingFailed(repo)
				schedule.WebhookAccepted(repo, at.Add(time.Minute))
				schedule.Announce(repo, i)
				schedule.Announced(repo)
				schedule.Due(repo, at)
				schedule.Known()
				schedule.ListingFinished(repo, at)
			}
		})
	}
	workers.Wait()
	if got := len(schedule.Known()); got != 16 {
		t.Fatalf("known repositories = %d, want 16", got)
	}
	for repo := int64(1); repo <= 16; repo++ {
		snapshot, known := schedule.Snapshot(repo)
		if !known || snapshot.Owed || !snapshot.NextDue.Equal(at.Add(time.Hour)) || !snapshot.LastWebhook.Equal(at.Add(time.Minute)) {
			t.Errorf("repository %d lost schedule state: %+v, known %v", repo, snapshot, known)
		}
		if schedule.Due(repo, at.Add(time.Minute)) {
			t.Errorf("repository %d became due before its own deadline", repo)
		}
	}
}

func TestDiscoveryScheduleHealthyWebhookStretchesTheListingToTheSweep(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	schedule := NewDiscoverySchedule(time.Hour)
	schedule.SetIntervals(time.Hour, 3*time.Hour, 6*time.Hour)
	const hooked, quiet = int64(1), int64(2)
	schedule.ListingFinished(hooked, at)
	schedule.ListingFinished(quiet, at)
	schedule.WebhookAccepted(hooked, at.Add(30*time.Minute))

	if !schedule.Due(quiet, at.Add(time.Hour)) {
		t.Fatal("a repository without a webhook delivery must keep the ordinary interval")
	}
	if schedule.Due(hooked, at.Add(2*time.Hour)) {
		t.Fatal("a repository with a healthy webhook was listed before its sweep")
	}
	if !schedule.Due(hooked, at.Add(3*time.Hour)) {
		t.Fatal("the safety sweep did not fall due")
	}
	if snap, _ := schedule.Snapshot(hooked); !snap.NextDue.Equal(at.Add(3 * time.Hour)) {
		t.Fatalf("next due = %v, want the sweep", snap.NextDue)
	}
	schedule.ListingFailed(hooked)
	if !schedule.Due(hooked, at.Add(time.Minute)) {
		t.Fatal("an owed listing must stay due whatever the webhook says")
	}
}

func TestDiscoveryScheduleQuietWebhookFallsBackToTheInterval(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	schedule := NewDiscoverySchedule(time.Hour)
	schedule.SetIntervals(time.Hour, 3*time.Hour, 90*time.Minute)
	schedule.ListingFinished(1, at)
	schedule.WebhookAccepted(1, at.Add(-time.Minute))
	// The last delivery stops counting at 13:29, after the ordinary interval.
	if schedule.Due(1, at.Add(80*time.Minute)) {
		t.Fatal("listed while the webhook was still healthy")
	}
	if !schedule.Due(1, at.Add(89*time.Minute)) {
		t.Fatal("a webhook that went quiet must bring the ordinary interval back")
	}
	// A sweep no longer than the interval turns the webhook cadence off.
	schedule.SetIntervals(time.Hour, time.Hour, 90*time.Minute)
	schedule.WebhookAccepted(1, at.Add(59*time.Minute))
	if !schedule.Due(1, at.Add(time.Hour)) {
		t.Fatal("a sweep that is not longer than the interval must not stretch it")
	}
}
