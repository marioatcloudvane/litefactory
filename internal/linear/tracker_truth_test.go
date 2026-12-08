package linear

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/ticket"
)

// The tracker is the source of truth (#1584): a write is done when Linear
// confirms it, whatever form Linear stores the Markdown in. The returned
// snapshot is the stored issue, and no read follows the mutation.
func TestUpdateContentTrustsProviderConfirmation(t *testing.T) {
	written := "Use a < b and x_y.\n- one\n- two"
	stored := "Use a &lt; b and x\\_y.\n\n* one\n* two"
	mutated, readsAfter := false, 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		body, _ := json.Marshal(stored)
		issue := issueJSON("uuid-ticket", "project")
		if mutated || strings.Contains(req.Query, "issueUpdate") {
			issue = strings.Replace(issue, `"description":"Body"`, `"description":`+string(body), 1)
		}
		if strings.Contains(req.Query, "issueUpdate") {
			mutated = true
			_, _ = fmt.Fprintf(w, `{"data":{"issueUpdate":{"success":true,"issue":%s}}}`, issue)
			return
		}
		if mutated {
			readsAfter++
		}
		_, _ = fmt.Fprintf(w, `{"data":{"issue":%s}}`, issue)
	})
	ref := ticket.Ref{Identity: c.identity("uuid-ticket"), Locator: c.locator("uuid-ticket")}
	prior, err := c.Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.UpdateContent(t.Context(), ref, prior.Revision, mustBody(t, "Title"), mustBody(t, written))
	if err != nil {
		t.Fatalf("normalised store rejected: %v", err)
	}
	if readsAfter != 0 {
		t.Fatalf("issue read back %d times after a confirmed write", readsAfter)
	}
	if got.Body != stored || got.Revision == prior.Revision {
		t.Fatalf("snapshot is not the stored issue: %+v", got)
	}
}

// A confirmed comment edit is done whatever form Linear stores it in.
func TestEditReplyTrustsProviderConfirmation(t *testing.T) {
	stored := "a &lt; b"
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		encoded, _ := json.Marshal(stored)
		comment := fmt.Sprintf(`{"id":"comment","body":%s,"user":{"id":"owner","active":true},"issue":{"id":"uuid-ticket","team":{"id":"team"},"project":{"id":"project"}}}`, encoded)
		switch {
		case strings.Contains(req.Query, "commentUpdate"):
			_, _ = fmt.Fprintf(w, `{"data":{"commentUpdate":{"success":true,"comment":%s}}}`, comment)
		case strings.Contains(req.Query, "comment(id:"):
			_, _ = fmt.Fprintf(w, `{"data":{"comment":%s}}`, comment)
		default:
			_, _ = fmt.Fprintf(w, `{"data":{"issue":%s}}`, issueJSON("uuid-ticket", "project"))
		}
	})
	ref := ticket.Ref{Identity: c.identity("uuid-ticket"), Locator: c.locator("uuid-ticket")}
	reply, err := c.ReadReply(t.Context(), ref, "comment")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.EditReply(t.Context(), reply, mustBody(t, "a < b")); err != nil {
		t.Fatalf("normalised comment rejected: %v", err)
	}
}
