package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// SeedImplementTestsPrepared records, in a finished fixture graph instance of
// the session, that the generation's test preparation ran and the test
// engineer's tests were saved, so the canonical Implement coordinator answers
// tests_due and engineer_due with done and launches no test agent. The instance
// uses the research mode, as the turn fixture does: workflow admission accepts
// it as prior evidence, and it is not an Implement instance without launch
// provenance.
func SeedImplementTestsPrepared(ctx context.Context, db *store.DB, sessionID, generation int64) error {
	at := time.Now().UTC()
	def, err := db.CreateGraphDefinition(ctx, store.GraphDefinition{Team: "builtin", Mode: "research", ProfileVersion: 1, Path: "fixture-testprep.dot", Digest: strings.Repeat("7", 64), CreatedAt: at})
	if err != nil {
		return err
	}
	instance, err := db.CreateGraphInstance(ctx, store.GraphInstance{SessionID: sessionID, DefinitionID: def.ID, CurrentNode: "prepared", StartedAt: at})
	if err != nil {
		return err
	}
	attempt, err := db.StartGraphNodeAttempt(ctx, store.GraphAttemptStart{InstanceID: instance.ID, Node: "prepared", FactoryStep: true, StartedAt: at})
	if err != nil {
		return err
	}
	var outputs []store.GraphOutput
	for _, record := range []string{fmt.Sprintf("implement_tests_prepared/g%d", generation), fmt.Sprintf("implement_tests_saved/test_engineer/g%d", generation)} {
		raw, err := json.Marshal(struct {
			Record     string `json:"record"`
			Generation int64  `json:"generation"`
		}{record, generation})
		if err != nil {
			return err
		}
		outputs = append(outputs, store.GraphOutput{Kind: store.GraphOutputJSON, Payload: raw})
	}
	return db.CompleteGraphNodeAttempt(ctx, attempt.ID, store.GraphCompletion{Status: store.GraphSucceeded, Outcome: "done", FinishedAt: at, Outputs: outputs, InstanceStatus: store.GraphSucceeded})
}
