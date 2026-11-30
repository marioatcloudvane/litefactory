package linear

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/planbrief"
	"github.com/cloudvane/litefactory/internal/report"
	"github.com/cloudvane/litefactory/internal/ticket"
)

// storyWithCodeQuotesSection renders a Plan story whose text carries inline
// code in backticks, quotation marks and a § sign (#1576, MAR-157).
func storyWithCodeQuotesSection(t *testing.T) string {
	t.Helper()
	fixture, err := os.ReadFile("testdata/mar-12-readback.md")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := DecodeContent(string(fixture))
	if err != nil {
		t.Fatal(err)
	}
	_, payload, _ := strings.Cut(raw, "<!-- lf:plan-content v=1 data=")
	payload, _, _ = strings.Cut(payload, " -->")
	var draft planbrief.PlanDraft
	if err = json.Unmarshal([]byte(payload), &draft); err != nil {
		t.Fatal(err)
	}
	draft.UserStory.Benefit = "keep the `ticket.Update` call and the \"Save\" button per §3"
	draft.UserStory.Notes = append(draft.UserStory.Notes, "Use `lf plan` with \"quoted\" text, see §4.2")
	_, body, err := report.RenderPlanDraft(4503599627567323, 1, draft, "story", planbrief.ContentScope{}, "MAR-11")
	if err != nil {
		t.Fatal(err)
	}
	head := "<!-- lf:plan-story parent=4503599627567323 key=story-001 -->\n<!-- lf:plan-request digest=" + strings.Repeat("a", 64) + " -->\n"
	written := head + body
	if !strings.Contains(written, "&#96;") || !strings.Contains(written, `"Save"`) || !strings.Contains(written, "§4") {
		t.Fatalf("fixture must carry encoded backticks, quotes and §:\n%s", written)
	}
	return written
}

// linearProse applies a Linear rewrite to prose lines; factory markers and
// their metadata travel in a fenced footer Linear keeps byte for byte.
func linearProse(body string, rewrite func(string) string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "<!--") {
			lines[i] = rewrite(line)
		}
	}
	return strings.Join(lines, "\n")
}

func TestContentEquivalentStoryWithCodeQuotesAndSection(t *testing.T) {
	written := storyWithCodeQuotesSection(t)
	// Linear stores the renderer's punctuation entities as characters and
	// escapes a literal backtick; quotes and § may come back plain, as
	// entities or as typographic quotes.
	escaped := linearProse(written, func(line string) string {
		return strings.ReplaceAll(punctuationEntity.ReplaceAllStringFunc(line, html.UnescapeString), "`", "\\`")
	})
	for name, rewrite := range map[string]func(string) string{
		"escaped backticks":   func(s string) string { return s },
		"backtick entities":   func(s string) string { return strings.ReplaceAll(s, "\\`", "&#96;") },
		"quote entities":      func(s string) string { return strings.ReplaceAll(s, `"`, "&quot;") },
		"escaped quotes":      func(s string) string { return strings.ReplaceAll(s, `"`, `\"`) },
		"typographic quotes":  strings.NewReplacer(`"Save"`, "“Save”", `"quoted"`, "“quoted”").Replace,
		"section entity":      func(s string) string { return strings.ReplaceAll(s, "§", "&sect;") },
		"numeric section":     func(s string) string { return strings.ReplaceAll(s, "§", "&#167;") },
		"escaped punctuation": func(s string) string { return strings.ReplaceAll(s, "§4.2", "§4\\.2") },
	} {
		observed := linearProse(escaped, rewrite)
		if !ContentEquivalent(written, observed) {
			t.Errorf("%s: Linear's readback must be equivalent:\n%s\n---\n%s", name, comparableContent(written), comparableContent(observed))
		}
	}
	for name, observed := range map[string]string{
		"changed code":     strings.Replace(escaped, "ticket.Update\\`", "ticket.Delete\\`", 1),
		"changed quote":    strings.Replace(escaped, `"Save" button`, `"Cancel" button`, 1),
		"changed section":  strings.Replace(escaped, "see §4.2\n", "see §5.2\n", 1),
		"code span":        strings.Replace(escaped, "\\`lf plan\\`", "`lf plan`", 1),
		"lost note":        strings.Replace(escaped, "- Use \\`lf plan\\` with \"quoted\" text, see §4.2\n", "", 1),
		"owner added line": strings.Replace(escaped, "## Scope", "Owner note.\n\n## Scope", 1),
		"metadata":         strings.Replace(escaped, "story-001", "story-002", 1),
	} {
		if observed == escaped {
			t.Fatalf("%s: fixture did not change", name)
		}
		if ContentEquivalent(written, observed) {
			t.Errorf("%s must remain different", name)
		}
	}
}

// A readback that really differs names the first differing line and a short,
// redacted excerpt in the error itself, not only in a debug log.
func TestUpdateContentConflictNamesDifferingLine(t *testing.T) {
	written := "<!-- lf:plan-story parent=1 key=story-001 -->\nfirst line\nsecond line keeps sensitive-token and the old word"
	observed := strings.Replace(written, "old word", "new word", 1)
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
			body, _ := json.Marshal(EncodeContent(observed))
			raw = strings.Replace(raw, `"description":"Body"`, `"description":`+string(body), 1)
		}
		_, _ = fmt.Fprintf(w, `{"data":{"issue":%s}}`, raw)
	})
	ref := ticket.Ref{Identity: c.identity("uuid-ticket"), Locator: c.locator("uuid-ticket")}
	prior, err := c.Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdateContent(t.Context(), ref, prior.Revision, mustBody(t, "Title"), mustBody(t, written))
	var failure *ticket.Failure
	if !errors.As(err, &failure) || failure.Kind != ticket.Conflict {
		t.Fatalf("error = %v; want conflict", err)
	}
	message := err.Error()
	if !strings.Contains(message, "content readback differs") || !strings.Contains(message, "body line 3") ||
		!strings.Contains(message, "old word") || !strings.Contains(message, "new word") {
		t.Fatalf("error must name the differing line and excerpts: %s", message)
	}
	if strings.Contains(message, "sensitive-token") || len(message) > 400 {
		t.Fatalf("error excerpt must be redacted and short: %s", message)
	}
}
