package daemon

import "testing"

// TestHeavyStepAllowsInputProgress captures the reported expectation: input
// observation can progress while a whole-pool step remains active.
func TestHeavyStepAllowsInputProgress(t *testing.T) {
	d := &Daemon{pool: newPool(5), coordinator: newPool(1)}
	heavy, reason := d.reserveInput()
	if heavy == nil {
		t.Fatalf("initial heavy admission: %s", reason)
	}
	t.Cleanup(heavy.abandon)
	if ok, err := heavy.Replace(t.Context(), 5); err != nil || !ok {
		t.Fatalf("heavy step admission: ok=%v err=%v", ok, err)
	}
	for tick := range 3 {
		small, reason := d.reserveInput()
		if small == nil {
			t.Errorf("tick %d: small input starved: %s", tick, reason)
			continue
		}
		small.abandon()
	}
	heavy.Release()
	small, reason := d.reserveInput()
	if small == nil {
		t.Fatalf("input still deferred after heavy release: %s", reason)
	}
	small.abandon()
}
