package turn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/junitxml"
	"github.com/cloudvane/litefactory/internal/schedule"
	"github.com/cloudvane/litefactory/internal/store"
)

// The nightly run of an Implement job: the full suite on the open feature
// branch once per random-order seed, every night after the nightly hour.
const (
	nightlySeeds = 3
	nightlyHour  = 2
	// maxNightlyFailures bounds the failures one nightly run keeps.
	maxNightlyFailures = 120
	// nightlyCannotRun is the status of a seed whose suite could not run.
	nightlyCannotRun = "cannot_run"
)

// nightlyLocation is the zone of the nightly hour.
var nightlyLocation = time.UTC

// nightlySteps are the coordinator's nightly steps.
func (rt *implementRuntime) nightlySteps() []implementStep {
	s := &implementSuite{rt: rt}
	return []implementStep{
		{graphexec.ImplementNightlyDueSpec(), s.nightlyDue},
		{graphexec.ImplementNightlySpec(), s.nightly},
	}
}

// implementNightlyDueOutput is the result of the nightly decision.
type implementNightlyDueOutput struct {
	Due       bool   `json:"due"`
	LastID    int64  `json:"last_nightly_id,omitempty"`
	LastStart string `json:"last_started_at,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// nightlyDue decides whether the night's run of the generation is due. Returns
//
//	due   no nightly run of the generation started since the latest nightly
//	      slot, the job itself started before that slot, a suite after a
//	      story merge already ran, and the parent's feature of this
//	      generation is open
//	done  otherwise
func (s *implementSuite) nightlyDue(ctx context.Context, opts Options, req ActivityRequest) (ActivityResult, error) {
	if s.rt != nil && s.rt.worker != nil {
		return ActivityResult{}, errors.New("the step belongs to the coordinator")
	}
	b, a, err := s.bind(ctx, opts, req)
	if err != nil {
		return ActivityResult{}, err
	}
	parent := a.Parent.String()
	feature, err := b.DB.GetManagedFeature(ctx, parent)
	if errors.Is(err, store.ErrNotFound) || err == nil && (int64(feature.Generation) != a.Generation || feature.State != "implementing") {
		return implementResult("done", implementNightlyDueOutput{Reason: "the feature of this generation is not open"})
	}
	if err != nil {
		return ActivityResult{}, err
	}
	out := implementNightlyDueOutput{}
	// Before the first story merge the feature branch holds nothing the
	// after-merge suite has not seen, so there is nothing to run at night.
	if _, err := b.DB.LatestImplementSuiteRun(ctx, parent, a.Generation); errors.Is(err, store.ErrNotFound) {
		out.Reason = "no story of this generation was merged and tested yet"
		return implementResult("done", out)
	} else if err != nil {
		return ActivityResult{}, err
	}
	var last time.Time
	latest, err := b.DB.LatestImplementNightlyRun(ctx, parent, a.Generation)
	switch {
	case err == nil:
		last, out.LastID, out.LastStart = latest.StartedAt, latest.ID, latest.StartedAt.UTC().Format(time.RFC3339)
	case !errors.Is(err, store.ErrNotFound):
		return ActivityResult{}, err
	default:
		// Without an earlier nightly run, the first one waits for the first
		// nightly slot after the job started, never for the job's first wake.
		instance, err := b.DB.GetGraphInstance(ctx, req.InstanceID)
		if err != nil {
			return ActivityResult{}, err
		}
		last = instance.StartedAt
	}
	if !schedule.NightlyDue(last, b.now(opts), nightlyHour, nightlyLocation) {
		out.Reason = "the nightly run of this night already started"
		return implementResult("done", out)
	}
	out.Due = true
	return implementResult("due", out)
}

// implementNightlyOutput is the result of a nightly run.
type implementNightlyOutput struct {
	NightlyID int64                           `json:"nightly_id,omitempty"`
	Commit    string                          `json:"commit,omitempty"`
	Seeds     []int64                         `json:"seeds,omitempty"`
	State     string                          `json:"state"`
	Reason    string                          `json:"reason,omitempty"`
	Failures  []store.ImplementNightlyFailure `json:"failures,omitempty"`
	Replayed  bool                            `json:"replayed,omitempty"`
}

// nightly runs the full suite on the feature head once per seed and records
// the run. Returns
//
//	clean   every seed ran and no test failed or errored
//	failed  a test failed or errored with some seed, or a seed could not run;
//	        each failure carries its seed
//	retry   another suite holds the lock; nothing ran
//
// A test with an active quarantine still runs; its failure is kept with a
// note and does not fail the run, as in the suite after a merge. A nightly
// run already recorded since the latest nightly slot is returned unchanged.
func (s *implementSuite) nightly(ctx context.Context, opts Options, req ActivityRequest) (res ActivityResult, err error) {
	if s.rt != nil && s.rt.worker != nil {
		return ActivityResult{}, errors.New("the step belongs to the coordinator")
	}
	b, a, err := s.bind(ctx, opts, req)
	if err != nil {
		return ActivityResult{}, err
	}
	parent := a.Parent.String()
	started := b.now(opts)
	if latest, err := b.DB.LatestImplementNightlyRun(ctx, parent, a.Generation); err == nil && !schedule.NightlyDue(latest.StartedAt, started, nightlyHour, nightlyLocation) {
		out := nightlyOutput(latest)
		out.Replayed = true
		return implementResult(latest.State, out)
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ActivityResult{}, err
	}
	unlock, err := b.DB.LockSuite(ctx, b.LockDir)
	if errors.Is(err, store.ErrSuiteBusy) {
		return implementResult("retry", implementNightlyOutput{State: "retry", Reason: "another suite is running"})
	}
	if err != nil {
		return ActivityResult{}, fmt.Errorf("implement nightly lock: %w", err)
	}
	defer func() { err = errors.Join(err, unlock()) }()

	scratch, err := b.Repo.Begin(ctx, a.IntegrationBranch)
	if err != nil {
		return ActivityResult{}, fmt.Errorf("prepare nightly checkout: %w", err)
	}
	defer func() {
		if closeErr := scratch.Close(context.WithoutCancel(ctx)); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("discard nightly checkout: %w", closeErr))
		}
	}()
	quarantined, err := b.DB.ActiveImplementQuarantines(ctx, parent, started)
	if err != nil {
		return ActivityResult{}, err
	}
	active := map[string]store.ImplementQuarantine{}
	for _, q := range quarantined {
		if old, ok := active[q.TestID]; !ok || q.ExpiresAt.After(old.ExpiresAt) {
			active[q.TestID] = q
		}
	}

	run := store.ImplementNightlyRun{Parent: parent, Generation: a.Generation, Commit: scratch.Head(), State: "clean", StartedAt: started}
	recipe, recipeErr := readCheckoutRecipe(ctx, scratch)
	var reasons []string
	for range nightlySeeds {
		seed := s.newSeed()
		run.Seeds = append(run.Seeds, seed)
		attempt, err := s.runFullPhase(ctx, opts, scratch.Path(), recipe, recipeErr, func(junit string) []string {
			return []string{suiteEnvJUnit + "=" + junit, suiteEnvSeed + "=" + strconv.FormatInt(seed, 10), suiteEnvParallel + "=auto"}
		})
		if err != nil {
			return ActivityResult{}, err
		}
		if attempt.cannot != "" {
			run.State = "failed"
			reasons = append(reasons, fmt.Sprintf("with seed %d the suite could not run: %s", seed, clipText(attempt.cannot, 300)))
			run.Failures = append(run.Failures, store.ImplementNightlyFailure{TestID: "full suite", Seed: seed, Status: nightlyCannotRun, Message: clipText(attempt.cannot, 300)})
			continue
		}
		for _, id := range sortedCaseIDs(attempt.cases) {
			c := attempt.cases[id]
			if c.Status != junitxml.Failed && c.Status != junitxml.Error {
				continue
			}
			f := store.ImplementNightlyFailure{TestID: clipText(id, store.MaxImplementSuiteTestID), Seed: seed, Status: c.Status, Message: clipText(oneLine(c.Message), 300)}
			if q, ok := active[id]; ok {
				f.Message = strings.TrimSpace(fmt.Sprintf("quarantined until %s, issue %s. %s", q.ExpiresAt.UTC().Format(time.RFC3339), q.Issue, f.Message))
			} else {
				run.State = "failed"
			}
			run.Failures = append(run.Failures, f)
		}
	}
	if len(run.Failures) > maxNightlyFailures {
		reasons = append(reasons, fmt.Sprintf("%d more failures are not listed", len(run.Failures)-maxNightlyFailures))
		run.Failures = run.Failures[:maxNightlyFailures]
	}
	if run.State == "failed" && len(reasons) == 0 {
		reasons = append(reasons, "tests failed or errored")
	}
	run.Reason = clipText(strings.Join(reasons, "; "), 1000)
	run.FinishedAt = b.now(opts)
	recorded, err := b.DB.RecordImplementNightlyRun(context.WithoutCancel(ctx), run)
	if err != nil {
		return ActivityResult{}, err
	}
	if opts.Logger != nil && recorded.State == "failed" {
		opts.Logger.Warn("implement nightly run failed", "parent", parent, "commit", recorded.Commit, "seeds", recorded.Seeds, "failures", len(recorded.Failures))
	}
	return implementResult(recorded.State, nightlyOutput(recorded))
}

// nightlyOutput renders a recorded nightly run as the step's output.
func nightlyOutput(run store.ImplementNightlyRun) implementNightlyOutput {
	return implementNightlyOutput{NightlyID: run.ID, Commit: run.Commit, Seeds: slices.Clone(run.Seeds), State: run.State, Reason: run.Reason, Failures: slices.Clone(run.Failures)}
}
