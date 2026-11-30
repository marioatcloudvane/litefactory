package linear

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/ticket"
)

// coversStory is the shape of the MAR-156 family stories (#1576): line 7 is a
// note list item that Linear stored with '*' instead of '-'. The daemon logged
// "body line 7 col 1" with exactly these two lines. A later scope item carries
// inline code, which the renderer writes as &#96; and Linear stores as \`;
// before #1576 that escaped backtick made the stored side skip normalization,
// so its '*' markers were compared raw and line 7 was the first difference.
func coversStory(covers string) (string, string) {
	head := "<!-- lf:plan-story parent=4503599629895933 key=story-001 -->\n<!-- lf:plan-request digest=" + strings.Repeat("a", 64) + " -->\n"
	written := head + "# Userstory\n\nAs owner, I want a lock step, so that filling is safe.\n\n- " + covers + "\n- Assumption: no new routes&#46;\n\n## Scope\n\n- Fill and &#96;lock&#96;\n"
	stored := head + "# Userstory\n\nAs owner, I want a lock step, so that filling is safe.\n\n* " + covers + "\n* Assumption: no new routes.\n\n## Scope\n\n* Fill and \\`lock\\`\n"
	return written, stored
}

var coversLines = []string{
	"Covers: O-01, O-02, O-03, O-04, O-05, O-09, O-11, O-12",
	"Covers: O-06, O-07, O-08, O-10, and the filling and locking part of O-11",
}

func TestContentEquivalentLinearStarListMarker(t *testing.T) {
	for _, covers := range coversLines {
		written, stored := coversStory(covers)
		if lines := strings.Split(stored, "\n"); lines[6] != "* "+covers {
			t.Fatalf("fixture line 7 = %q", lines[6])
		}
		for name, observed := range map[string]string{
			"star":  stored,
			"plus":  strings.ReplaceAll(stored, "\n* ", "\n+ "),
			"dash":  strings.ReplaceAll(stored, "\n* ", "\n- "),
			"plain": strings.Replace(stored, "\\`lock\\`", "lock", 1),
		} {
			w := written
			if name == "plain" {
				w = strings.Replace(written, "&#96;lock&#96;", "lock", 1)
			}
			if !ContentEquivalent(w, observed) {
				t.Errorf("%s: Linear's %q list marker must be equivalent:\n%s\n---\n%s", name, covers, comparableContent(w), comparableContent(observed))
			}
		}
		for name, observed := range map[string]string{
			"indented":     strings.Replace(stored, "\n* Covers", "\n  * Covers", 1),
			"not a list":   strings.Replace(stored, "\n* Covers", "\nCovers", 1),
			"changed text": strings.Replace(stored, "O-11", "O-13", 1),
			"lost item":    strings.Replace(stored, "* Assumption: no new routes.\n", "", 1),
		} {
			if observed == stored {
				t.Fatalf("%s: fixture did not change", name)
			}
			if ContentEquivalent(written, observed) {
				t.Errorf("%s must remain different", name)
			}
		}
	}
}

// When the stored line really differs, the conflict error (quoted verbatim as
// the Cause of the owner's "Plan did not finish this step" text) names the
// line and shows both sides, so nobody has to guess what Linear changed.
func TestUpdateContentConflictQuotesCoversLine(t *testing.T) {
	written, stored := coversStory(coversLines[0])
	stored = strings.Replace(stored, "O-12", "O-14", 1)
	mutations := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(req.Query, "issueUpdate") {
			mutations++
			_, _ = fmt.Fprint(w, `{"data":{"issueUpdate":{"success":true,"issue":{"id":"uuid-ticket"}}}}`)
			return
		}
		raw := issueJSON("uuid-ticket", "project")
		if mutations > 0 {
			body, _ := json.Marshal(EncodeContent(stored))
			raw = strings.Replace(raw, `"description":"Body"`, `"description":`+string(body), 1)
		}
		_, _ = fmt.Fprintf(w, `{"data":{"issue":%s}}`, raw)
	})
	ref := ticket.Ref{Identity: c.identity("uuid-ticket"), Locator: c.locator("uuid-ticket")}
	prior, err := c.Read(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdateContent(context.Background(), ref, prior.Revision, mustBody(t, "Title"), mustBody(t, written))
	var failure *ticket.Failure
	if !errors.As(err, &failure) || failure.Kind != ticket.Conflict {
		t.Fatalf("error = %v; want conflict", err)
	}
	want := `ticket: update content: conflict: content readback differs at body line 7: expected "- Covers: O-01, O-02, O-03, O-04, O-05, O-09, O-11, O-12", stored "- Covers: O-01, O-02, O-03, O-04, O-05, O-09, O-11, O-14"`
	if err.Error() != want {
		t.Fatalf("error = %s\nwant    %s", err, want)
	}
}
