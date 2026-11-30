package turn

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/ticket"
)

// A Linear readback conflict reaches the owner's stop text with its first
// differing line and both sides (#1576), so nobody has to guess what changed.
func TestPlanFailure_ReadbackConflictNamesTheLine(t *testing.T) {
	t.Parallel()
	conflict := &ticket.Failure{Kind: ticket.Conflict, Operation: "update content",
		Cause: errors.New(`content readback differs at body line 7: expected "- Covers: O-01, O-02, O-03, O-04, O-05, O-09, O-11, O-12", stored "- Covers: O-01, O-02, O-03, O-04, O-05, O-09, O-11, O-14"`)}
	cause := fmt.Errorf("execute graph activity %q: %w", "lf_plan_story", conflict)
	text := renderPlanFailure(planFailureCandidate(Request{}, cause), "", naming.Ref{}, "")
	for _, want := range []string{"Plan did not finish this step", "content readback differs at body line 7", `expected "- Covers: O-01`, `stored "- Covers: O-01`, "O-14"} {
		if !strings.Contains(text, want) {
			t.Fatalf("stop text lacks %q:\n%s", want, text)
		}
	}
}
