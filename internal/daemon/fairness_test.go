package daemon_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/cloudvane/litefactory/internal/daemon"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/store"
)

// TestRepoBStartsWithinTheBoundedNumberOfTicksWhileRepoAIsSaturated is
// AC-PAR-2.2: with repo A holding continuously eligible work sufficient to
// saturate the cap, repo B's eligible issue starts within a bounded, asserted
// number of dispatch decisions — the ⌈R/S⌉ the two-level round-robin
// guarantees (doc.go, RD-1). With 2 repositories and a cap of 1 slot, that
// bound is ⌈2/1⌉ = 2 ticks, asserted here as the literal number, not as
// "eventually".
//
// Repo A is given 5 separate issues — five independent sessions, each with
// its own eligible comment — deliberately more than the 2 ticks under test,
// so that repo A never runs out of work of its own across them. If the
// round-robin were not fair across repositories (see the reasoning below the
// dispatch section for how this was verified), repo A's backlog alone would
// occupy the daemon's one slot for every one of those 5 ticks, and repo B
// would never be reached inside this test's 2-tick bound.
func TestRepoBStartsWithinTheBoundedNumberOfTicksWhileRepoAIsSaturated(t *testing.T) {
	f := newFixture(t)
	f.daemon = f.newDaemon(daemon.Options{MaxConcurrentRuns: 1})
	repoB := f.secondRepo()

	f.plantCursor()
	repoAIssues := [5]int{401, 402, 403, 404, 405}
	for _, num := range repoAIssues {
		f.forge.addIssue(fakeIssue{Number: num, Title: fmt.Sprintf("Repo A task %d", num), User: stranger()})
	}
	const repoBIssue = 500
	f.forge.addIssueIn(repoB.Owner, repoB.Name, fakeIssue{Number: repoBIssue, Title: "Repo B task", User: stranger()})

	// Bootstrap every session before any comment exists — cap 1 and 6
	// candidates, so several fixed, deterministic settles are used rather
	// than assuming how many land in one tick's own opportunistic refill.
	for range len(repoAIssues) + 1 {
		f.settle()
	}

	for _, num := range repoAIssues {
		f.forge.addComment(num, int64(9000+num), owner(), fmt.Sprintf("/spike %d", num))
	}
	f.forge.addCommentTo(repoB.Owner, repoB.Name, repoBIssue, 9500, owner(), "/spike repo B")

	f.settle()
	f.settle()

	// The bound this criterion asks for, asserted as the actual number:
	// ⌈R/S⌉ = ⌈2/1⌉ = 2 ticks. Repo B's comment must be among what ran
	// within exactly these two — indefinite starvation behind repo A's
	// larger backlog would leave it out of this set forever, not just late.
	if got := f.turns.triggers(); !slices.Contains(got, int64(9500)) {
		t.Fatalf("turns ran for %v after the ⌈R/S⌉=2-tick bound; repo B's comment (9500) must be "+
			"among them\nlogs:\n%s", got, f.logs)
	}
}

// TestReorderingListReposDoesNotChangeWhatRuns is AC-PAR-2.3.
//
// "zzz-api" is registered first, so it holds the lower store id; "aaa-api" is
// registered second, so it holds the higher one. [store.DB.ListRepos] orders
// by owner/name/path — alphabetically, "aaa-api" first — the opposite of
// registration order. [Daemon.dispatch] explicitly re-sorts its queues by
// repository id before walking them (tick.go), precisely so that the order
// ListRepos happens to return is not what decides anything. One shared slot
// plus one protected observation slot admit two of three repositories. The
// admitted set must be zzz-api and aaa-api (registration order), not aaa-api
// and bbb-api (alphabetical order). The fake executor retains observation
// capacity, so this tests worker admission rather than graph activity costs.
func TestReorderingListReposDoesNotChangeWhatRuns(t *testing.T) {
	f := newFixture(t)
	f.daemon = f.newDaemon(daemon.Options{MaxConcurrentRuns: 1})

	zzz, err := f.db.UpsertRepo(f.t.Context(), store.Repo{
		Path:          f.repo.Path + "-zzz",
		Forge:         store.ForgeGitHub,
		Owner:         testOwnerName,
		Name:          "zzz-api",
		RemoteURL:     "git@github.com:" + testOwnerName + "/zzz-api.git",
		BaseBranch:    "main",
		FeaturePrefix: naming.DefaultFeaturePrefix,
		WorktreeRoot:  f.repo.WorktreeRoot + "-zzz",
	})
	if err != nil {
		t.Fatalf("register zzz-api: %v", err)
	}
	aaa, err := f.db.UpsertRepo(f.t.Context(), store.Repo{
		Path:          f.repo.Path + "-aaa",
		Forge:         store.ForgeGitHub,
		Owner:         testOwnerName,
		Name:          "aaa-api",
		RemoteURL:     "git@github.com:" + testOwnerName + "/aaa-api.git",
		BaseBranch:    "main",
		FeaturePrefix: naming.DefaultFeaturePrefix,
		WorktreeRoot:  f.repo.WorktreeRoot + "-aaa",
	})
	if err != nil {
		t.Fatalf("register aaa-api: %v", err)
	}
	if zzz.ID >= aaa.ID {
		t.Fatalf("zzz-api (registered first) has id %d, want it lower than aaa-api's %d", zzz.ID, aaa.ID)
	}

	bbb, err := f.db.UpsertRepo(f.t.Context(), store.Repo{
		Path:          f.repo.Path + "-bbb",
		Forge:         store.ForgeGitHub,
		Owner:         testOwnerName,
		Name:          "bbb-api",
		RemoteURL:     "git@github.com:" + testOwnerName + "/bbb-api.git",
		BaseBranch:    "main",
		FeaturePrefix: naming.DefaultFeaturePrefix,
		WorktreeRoot:  f.repo.WorktreeRoot + "-bbb",
	})
	if err != nil {
		t.Fatalf("register bbb-api: %v", err)
	}

	f.plantCursor()
	const issueNum = 900
	f.forge.addIssueIn(zzz.Owner, zzz.Name, fakeIssue{Number: issueNum, Title: "Z", User: stranger()})
	f.forge.addIssueIn(aaa.Owner, aaa.Name, fakeIssue{Number: issueNum, Title: "A", User: stranger()})
	f.forge.addIssueIn(bbb.Owner, bbb.Name, fakeIssue{Number: issueNum, Title: "B", User: stranger()})
	f.bootstrapIssues(zzz, issueNum)
	f.bootstrapIssues(aaa, issueNum)
	f.bootstrapIssues(bbb, issueNum)
	// Start with a fresh rotation cursor after observation has bootstrapped all
	// three sessions, so the first admission must use registration order.
	f.daemon = f.newDaemon(daemon.Options{MaxConcurrentRuns: 1})

	f.forge.addCommentTo(zzz.Owner, zzz.Name, issueNum, 9101, owner(), "/spike z")
	f.forge.addCommentTo(aaa.Owner, aaa.Name, issueNum, 9102, owner(), "/spike a")

	f.forge.addCommentTo(bbb.Owner, bbb.Name, issueNum, 9103, owner(), "/spike b")

	result := f.tick()
	if err := f.daemon.Quiesce(f.t.Context()); err != nil {
		t.Fatalf("Quiesce: %v\nlogs:\n%s", err, f.logs)
	}
	if result.Dispatched != 2 {
		t.Fatalf("dispatched %d turns, want 2 (one shared plus one protected slot)\nlogs:\n%s", result.Dispatched, f.logs)
	}
	if got := f.turns.triggers(); !slices.Equal(got, []int64{9101, 9102}) {
		t.Errorf("turns ran for %v, want [9101 9102]: the repositories with the lower ids (zzz-api and aaa-api, "+
			"registered first) must be visited first, regardless of ListRepos' own alphabetical "+
			"ordering that would list aaa-api first\nlogs:\n%s", got, f.logs)
	}
}
