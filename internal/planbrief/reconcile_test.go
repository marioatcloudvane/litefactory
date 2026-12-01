package planbrief_test

import (
	"html"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/report"
)

func reconciliationFixture(t *testing.T) (planbrief.TypedStory, string) {
	t.Helper()
	s := typedFixture().Stories[0]
	s.AcceptanceCriteria = []planbrief.CriterionContent{{ID: "AC-001", Text: "String must be x"}, {ID: "AC-002", Text: "Keep an audit record"}}
	body, err := report.RenderTypedStory(s, typedScope())
	if err != nil {
		t.Fatal(err)
	}
	return s, body
}

func criterionIDs(s planbrief.TypedStory) []string {
	ids := []string{}
	for _, c := range s.AcceptanceCriteria {
		ids = append(ids, c.ID+" "+c.Text)
	}
	return ids
}

func TestParseTrackerStory_UnchangedBodyRoundTrips(t *testing.T) {
	prior, body := reconciliationFixture(t)
	got, rewritten, err := planbrief.ParseTrackerStory(prior.Key, prior.Title, body)
	if err != nil {
		t.Fatal(err)
	}
	if rewritten != body || !reflect.DeepEqual(got.AcceptanceCriteria, prior.AcceptanceCriteria) || !reflect.DeepEqual(got.Tasks, prior.Tasks) {
		t.Fatalf("unchanged story changed: %+v\n%s", got, rewritten)
	}
}

// Owner edits are taken as they stand; criteria are numbered by order.
func TestParseTrackerStory_NumbersCriteriaByOrder(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(string) string
		want []string
		task []string
	}{
		{"changed meaning keeps its number", func(b string) string { return strings.Replace(b, "String must be x", "Log every result", 1) },
			[]string{"AC-001 Log every result", "AC-002 Keep an audit record"}, []string{"AC-001"}},
		{"new unlabelled criterion", func(b string) string {
			return strings.Replace(b, "\n## Tasks", "\n- [ ] Return a receipt\n\n## Tasks", 1)
		}, []string{"AC-001 String must be x", "AC-002 Keep an audit record", "AC-003 Return a receipt"}, []string{"AC-001"}},
		{"removed criterion renumbers the rest", func(b string) string { return strings.Replace(b, "- [ ] AC-001: String must be x\n", "", 1) },
			[]string{"AC-001 Keep an audit record"}, []string{}},
		{"reorder renumbers and remaps tasks", func(b string) string {
			return strings.Replace(b, "- [ ] AC-001: String must be x\n- [ ] AC-002: Keep an audit record", "- [x] AC-002: Keep an audit record\n- [ ] AC-001: String must be x", 1)
		}, []string{"AC-001 Keep an audit record", "AC-002 String must be x"}, []string{"AC-002"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prior, body := reconciliationFixture(t)
			got, rewritten, err := planbrief.ParseTrackerStory(prior.Key, prior.Title, tt.edit(body))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(criterionIDs(got), tt.want) || !reflect.DeepEqual(got.Tasks[0].CriterionIDs, tt.task) {
				t.Fatalf("criteria %v tasks %v", criterionIDs(got), got.Tasks[0].CriterionIDs)
			}
			again, _, err := planbrief.ParseTrackerStory(prior.Key, prior.Title, rewritten)
			if err != nil || !reflect.DeepEqual(again.AcceptanceCriteria, got.AcceptanceCriteria) || !reflect.DeepEqual(again.Tasks, got.Tasks) {
				t.Fatalf("rewritten body disagrees with its numbers: %v\n%s", err, rewritten)
			}
		})
	}
}

func TestParseTrackerStory_UnreadableStructure(t *testing.T) {
	prior, body := reconciliationFixture(t)
	if _, _, err := planbrief.ParseTrackerStory(prior.Key, prior.Title, strings.Replace(body, "## Architecture", "## Owner architecture", 1)); err == nil {
		t.Fatal("missing section accepted")
	}
}

func TestPreserveStoryText_OwnerProseAndFooter(t *testing.T) {
	prior, body := reconciliationFixture(t)
	prose := "Evidence contract: explain observations here, without adding obligations."
	unknown := "## Owner notes\n\nKeep this exact text | even when tables change.\n"
	body = strings.Replace(body, "\n## Tasks", "\n"+prose+"\n\n## Tasks", 1) + "\n" + unknown
	rendered, err := report.RenderTypedStory(prior, typedScope())
	if err != nil {
		t.Fatal(err)
	}
	preserved := planbrief.PreserveStoryText(body, rendered)
	if !strings.Contains(preserved, prose) || !strings.Contains(preserved, unknown) || !strings.HasSuffix(preserved, planbrief.StoryGuidance+"\n") {
		t.Fatalf("owner text/footer lost: %s", preserved)
	}
	if !planbrief.TypedStoryBodyMatches(prior, preserved) {
		t.Fatal("owner prose manufactured typed content")
	}
}

func TestPreserveStoryText_UnknownSubsections(t *testing.T) {
	prior, body := reconciliationFixture(t)
	note := "### Owner evidence\n\n- [ ] This is an owner's checklist, not a criterion.\n"
	source := strings.Replace(body, "\n## Tasks", "\n"+note+"\n## Tasks", 1)
	got := planbrief.PreserveStoryText(source, body)
	if !strings.Contains(got, note) || !planbrief.TypedStoryBodyMatches(prior, got) {
		t.Fatalf("unknown subsection changed obligations or lost text: %s", got)
	}
}

// The renderer writes URLs as [url](<url>) links; an unchanged body, rendered
// or as Linear stores it decoded, parses back to the original text.
func TestParseTrackerStory_URLLinksRoundTrip(t *testing.T) {
	s := typedFixture().Stories[0]
	s.AcceptanceCriteria = []planbrief.CriterionContent{{ID: "AC-001", Text: "See https://a.test/x, [doc](https://b.test/y_z) and https://c.test/<b>."}}
	body, err := report.RenderTypedStory(s, typedScope())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{body, html.UnescapeString(body)} {
		got, _, err := planbrief.ParseTrackerStory(s.Key, s.Title, b)
		if err != nil || got.AcceptanceCriteria[0].Text != s.AcceptanceCriteria[0].Text {
			t.Fatalf("round trip = %q, %v", got.AcceptanceCriteria, err)
		}
	}
}
