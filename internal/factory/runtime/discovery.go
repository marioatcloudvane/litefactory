// Package runtime owns factory runtime policy independently of transport composition.
package runtime

import (
	"sync"
	"time"

	"github.com/cloudvane/litefactory/internal/factory/contracts"
)

// DiscoverySchedule decides, per repository, when the forge listing runs. The
// heartbeat tick runs all local work every time; a repository's listing (probe,
// issue listing, commented-issue listing) only when the schedule says it is due.
//
// A repository is due when any of these holds:
//   - no listing of it has finished since the daemon started;
//   - it is owed a listing: the last attempt failed, was held back by a
//     rate-limit backoff or deferred by the discovery budget, and no listing has
//     finished since;
//   - one interval has passed since its last finished listing.
//
// The interval depends on the repository's webhook. While a webhook delivery
// arrived within the healthy window, webhooks are the fast path and the
// listing is only a safety sweep: the longer sweep interval applies. A
// repository with no recent delivery (no webhook, a broken one, or simply a
// quiet repository) keeps the ordinary interval. Tasks that still owe a look
// are not listed at all: they carry sessions.needs_poll and the heartbeat
// visits them from the store, whatever this schedule says.
//
// Webhook deliveries never bring a repository's listing forward.
//
// State is in memory only: a restarted daemon lists every repository on its
// first heartbeat, which is what an unknown repository does.
type DiscoverySchedule struct {
	interval time.Duration
	// sweep is the listing interval while the webhook is healthy; it only
	// applies when it is longer than interval.
	sweep time.Duration
	// healthy is how recent a webhook delivery must be for sweep to apply.
	healthy time.Duration

	mu       sync.Mutex
	repos    map[int64]*repoSchedule
	forceGen uint64
}

type repoSchedule struct {
	started     bool
	lastListing time.Time
	lastWebhook time.Time
	owed        bool
	// forced is the force generation this repository has listed since.
	forced uint64
	// announced is the bounded set of issue numbers that accepted webhook hints
	// named since the last finished listing; overflowed says the bound was hit
	// and the set is no longer complete.
	announced  map[int]struct{}
	overflowed bool
}

// MaxAnnounced bounds the per-repository announced set.
const MaxAnnounced = 1000

// NewDiscoverySchedule returns a schedule whose first listing of every
// repository is due at once.
func NewDiscoverySchedule(interval time.Duration) *DiscoverySchedule {
	return &DiscoverySchedule{interval: interval, repos: make(map[int64]*repoSchedule)}
}

func (s *DiscoverySchedule) state(repo int64) *repoSchedule {
	r := s.repos[repo]
	if r == nil {
		r = &repoSchedule{forced: s.forceGen}
		s.repos[repo] = r
	}
	return r
}

// SetIntervals replaces the listing cadence: interval without a healthy
// webhook, sweep while one delivered within healthy. A sweep that is not
// longer than interval, or a zero healthy window, turns the webhook-aware
// cadence off. It is how a configuration reload reaches a running schedule.
func (s *DiscoverySchedule) SetIntervals(interval, sweep, healthy time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interval, s.sweep, s.healthy = interval, sweep, healthy
}

// nextDue is when a started repository's listing falls due: one interval after
// its last listing, or one sweep after it while the webhook stays healthy. A
// webhook that goes quiet before the sweep ends brings the listing back to the
// ordinary interval at the moment it stops counting as healthy.
func (s *DiscoverySchedule) nextDue(r *repoSchedule) time.Time {
	base := r.lastListing.Add(s.interval)
	if s.sweep <= s.interval || s.healthy <= 0 || r.lastWebhook.IsZero() {
		return base
	}
	stale := r.lastWebhook.Add(s.healthy)
	if !stale.After(base) {
		return base
	}
	if sweep := r.lastListing.Add(s.sweep); sweep.Before(stale) {
		return sweep
	}
	return stale
}

// Due reports whether repo's listing should run at now.
func (s *DiscoverySchedule) Due(repo int64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[repo]
	if r == nil || !r.started || r.owed || r.forced < s.forceGen {
		return true
	}
	return !now.Before(s.nextDue(r))
}

// ListingFinished records that repo's listing completed at at. The owed flag and
// any force request are cleared: the next listing is due one interval after the
// last finished listing.
func (s *DiscoverySchedule) ListingFinished(repo int64, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.state(repo)
	r.started = true
	r.owed = false
	r.forced = s.forceGen
	r.announced, r.overflowed = nil, false
	if at.After(r.lastListing) {
		r.lastListing = at
	}
}

// ListingFailed marks repo as owed a listing: it stays due, whatever webhooks
// arrive, until a listing finishes. It is called for an attempt that failed, was
// backed off or deferred, and before an attempt that has not yet finished.
func (s *DiscoverySchedule) ListingFailed(repo int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state(repo).owed = true
}

// WebhookAccepted records a valid webhook delivery for repo at at without
// changing its listing deadline. Deliveries that queue no hint never reach it.
func (s *DiscoverySchedule) WebhookAccepted(repo int64, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.state(repo)
	if at.After(r.lastWebhook) {
		r.lastWebhook = at
	}
}

// Announce records that an accepted webhook hint named issue number for repo.
// The set is cleared when the repository's listing finishes. Beyond the bound
// the set is marked incomplete instead of growing.
func (s *DiscoverySchedule) Announce(repo int64, number int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.state(repo)
	if _, ok := r.announced[number]; ok {
		return
	}
	if len(r.announced) >= MaxAnnounced {
		r.overflowed = true
		return
	}
	if r.announced == nil {
		r.announced = make(map[int]struct{})
	}
	r.announced[number] = struct{}{}
}

// Announced returns a copy of the issue numbers announced for repo since its
// last finished listing. complete is false when the bound was hit, so absence
// from the set proves nothing.
func (s *DiscoverySchedule) Announced(repo int64) (numbers map[int]struct{}, complete bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[repo]
	if r == nil {
		return map[int]struct{}{}, true
	}
	numbers = make(map[int]struct{}, len(r.announced))
	for n := range r.announced {
		numbers[n] = struct{}{}
	}
	return numbers, !r.overflowed
}

// Forget drops the entry of a repository that is no longer registered.
func (s *DiscoverySchedule) Forget(repo int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.repos, repo)
}

// Known returns the repositories that have an entry.
func (s *DiscoverySchedule) Known() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]int64, 0, len(s.repos))
	for id := range s.repos {
		ids = append(ids, id)
	}
	return ids
}

// Snapshot returns repo's schedule; ok is false for a repository the schedule
// has not seen.
func (s *DiscoverySchedule) Snapshot(repo int64) (contracts.RepoSchedule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[repo]
	if r == nil {
		return contracts.RepoSchedule{}, false
	}
	snap := contracts.RepoSchedule{LastListing: r.lastListing, LastWebhook: r.lastWebhook, Owed: r.owed}
	if r.started {
		snap.NextDue = s.nextDue(r)
	}
	return snap, true
}

// ForceDue makes every repository's next listing due at once, whatever the
// interval says, including repositories registered later. It stays due until
// that repository's listing finishes, so a tick that fails after the request
// does not lose it.
func (s *DiscoverySchedule) ForceDue() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forceGen++
}

// Sweep is the listing cadence while a webhook is healthy; it equals
// [DiscoverySchedule.Interval] when the webhook-aware cadence is off.
func (s *DiscoverySchedule) Sweep() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sweep <= s.interval || s.healthy <= 0 {
		return s.interval
	}
	return s.sweep
}

// Interval is the configured listing cadence without a healthy webhook.
func (s *DiscoverySchedule) Interval() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.interval
}
