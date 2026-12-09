package graphexec

import "github.com/cloudvane/litefactory/internal/agent"

// The factory actions of the nightly run of an Implement job: the decision
// whether the night's run of the generation is still due, and the full suite
// on the feature head with several random-order seeds.
const (
	ImplementNightlyDueAction = "lf_implement_nightly_due"
	ImplementNightlyAction    = "lf_implement_nightly"
)

// ImplementNightlyDueSpec declares the nightly decision: due when no nightly
// run of the generation started since the latest nightly slot and the feature
// is open, done otherwise.
func ImplementNightlyDueSpec() ActionSpec {
	return ActionSpec{Name: ImplementNightlyDueAction, Mode: agent.ModeImplement, Outcomes: []string{"due", "done"}}
}

// ImplementNightlySpec declares the nightly full suite: clean when every seed
// ran and no test failed or errored, failed when one did or a seed could not
// run, retry when another suite holds the lock.
func ImplementNightlySpec() ActionSpec {
	return ActionSpec{Name: ImplementNightlyAction, Mode: agent.ModeImplement, Outcomes: []string{"clean", "failed", "retry"}}
}

// ImplementNightlySpecs lists the nightly actions of the Implement graph.
func ImplementNightlySpecs() []ActionSpec {
	return []ActionSpec{ImplementNightlyDueSpec(), ImplementNightlySpec()}
}
