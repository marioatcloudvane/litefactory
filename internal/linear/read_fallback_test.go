package linear

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/ticket"
)

// The tracker is the source of truth: a broken metadata footer must not make
// the issue unreadable. The raw description becomes the body.
func TestReadFallsBackToRawTextOnBrokenFooter(t *testing.T) {
	broken := "Owner prose\n\n" + metadataFooter + "\n" + relocatedMetadataFence + "\n{edited by hand}\n```\n+++"
	if _, err := DecodeContent(broken); err == nil {
		t.Fatal("fixture must be undecodable")
	}
	description, _ := json.Marshal(broken)
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		raw := strings.Replace(issueJSON("uuid-ticket", "project"), `"description":"Body"`, `"description":`+string(description), 1)
		_, _ = fmt.Fprintf(w, `{"data":{"issue":%s}}`, raw)
	})
	got, err := c.Read(t.Context(), ticket.Ref{Identity: c.identity("uuid-ticket"), Locator: c.locator("uuid-ticket")})
	if err != nil {
		t.Fatalf("read refused: %v", err)
	}
	if got.Body != broken || got.ProviderBody != broken {
		t.Fatalf("body = %q; want the raw description", got.Body)
	}
}

// A deleted issue is named as not found so callers can stop retrying it.
func TestReadOfDeletedIssueIsNotFound(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"data":null,"errors":[{"message":"Entity not found: Issue","extensions":{"code":"INPUT_ERROR"}}]}`)
	})
	_, err := c.Read(t.Context(), ticket.Ref{Identity: c.identity("uuid-ticket"), Locator: c.locator("uuid-ticket")})
	if !errors.Is(err, ticket.ErrNotFound) {
		t.Fatalf("error = %v; want ticket.ErrNotFound", err)
	}
}
