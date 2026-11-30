package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/gittest"
	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/submission"
)

// listFailingDeliveryForge refuses to list pull requests while fail is set, so
// the first preparation stops for the owner before it reaches the base merge.
type listFailingDeliveryForge struct {
	checkoutDeliveryForge
	fail *bool
}

func (f listFailingDeliveryForge) ListDeliveryPRs(ctx context.Context, repo github.Repo, branch string) ([]github.DeliveryPR, error) {
	if *f.fail {
		return nil, errors.New("forge unavailable")
	}
	return f.checkoutDeliveryForge.ListDeliveryPRs(ctx, repo, branch)
}

// #1560: the owner's reply to a stopped `prepare` whose base merge conflicts
// must not just re-run the step into the same stop. The conflict goes back to
// the Spike agent with the reply as guidance and the merge started in its
// checkout; once it is resolved, preparation publishes a fresh review.
func TestDeliveryConflictReplyHandsTheMergeToTheAgent(t *testing.T) {
	const guidance = "figure out how to resolve this!"
	calls := 0
	checkout := ""
	var resumed agent.Request
	mergeInProgress := false
	var f *fixture
	runner := lifecycleMCPHost(func(_ context.Context, req agent.Request) (*agent.RunResult, error) {
		calls++
		checkout = req.WorktreePath
		if calls == 1 {
			mustProgress(t, os.WriteFile(filepath.Join(checkout, "change.txt"), []byte("spike change\n"), 0600))
			// main gains a conflicting change while the agent works.
			f.repo.WriteFile("change.txt", "main change\n")
			f.repo.Commit("Conflicting base change")
			f.repo.Git("push", "origin", "main")
			submitLiveResult(t, req, spikeDoneJSON)
			return &agent.RunResult{Outcome: agent.OutcomeSucceeded, FinishedAt: time.Now()}, nil
		}
		resumed = req
		mergeInProgress = exec.Command("git", "-C", checkout, "rev-parse", "--verify", "--quiet", "MERGE_HEAD").Run() == nil
		mustProgress(t, os.WriteFile(filepath.Join(checkout, "change.txt"), []byte("spike change\nmain change\n"), 0600))
		deliveryGit(t, checkout, "add", "change.txt")
		client := submission.Client{DescriptorPath: req.MCPLaunch.DescriptorPath()}
		update := fmt.Appendf(nil, `{"expected_revision":%d,"operations":[{"op":"set","target":{"field":"comment"},"value":"Resolved the base conflict keeping both changes."}]}`, calls-1)
		if got := mcpDecodeSubmission(t, mcpToolCall(t, client, "communication_submit", update)); !got.Validation.Valid {
			t.Fatalf("update rejected: %+v", got.Validation)
		}
		return &agent.RunResult{Outcome: agent.OutcomeSucceeded, FinishedAt: time.Now()}, nil
	})
	f, _, req := assembledSpikeFixture(t, runner)
	f.opts.WorkflowSource = deliveryWorkflowSource
	fail := true
	remote := &graphDeliveryForge{issue: github.Issue{ID: 123, Number: 123, State: "open"}}
	code := listFailingDeliveryForge{checkoutDeliveryForge{graphDeliveryForge: remote, checkout: &checkout}, &fail}
	f.opts.DeliveryCode, f.opts.DeliveryTickets = code, code
	_, err := Execute(t.Context(), f.opts, req)
	mustProgress(t, err)
	instance := spikeInstance(t, f)
	wait, err := f.db.GetGraphOwnerWait(t.Context(), instance.ID)
	mustProgress(t, err)
	if wait.State != "waiting" || wait.OriginNode != "prepare" {
		t.Fatalf("prepare did not stop for the owner: %+v", wait)
	}
	posted, err := f.db.GetReportDelivery(t.Context(), wait.DeliveryKey)
	mustProgress(t, err)
	fail = false
	reply := store.GraphOwnerReply{InstanceID: instance.ID, OwnerID: 7, AuthorID: 7, CommentID: testComment + 1, QuestionCommentID: posted.CommentID, TaskRef: f.session.TaskRef, SourceRef: f.session.TaskRef, Mode: "spike", DeliveryKey: wait.DeliveryKey, Body: guidance, At: time.Now()}
	_, err = f.db.ClaimGraphOwnerReply(t.Context(), reply)
	mustProgress(t, err)
	req.Trigger.CommentID, req.Trigger.Body, req.Command = reply.CommentID, guidance, ParseCommand(guidance)
	_, err = Execute(t.Context(), f.opts, req)
	mustProgress(t, err)
	for attempt := 0; calls < 2 && attempt < 3; attempt++ {
		latest, e := f.db.GetGraphOwnerWait(t.Context(), instance.ID)
		mustProgress(t, e)
		if latest.State == "waiting" && latest.DeliveryKey != wait.DeliveryKey {
			intent, e := f.db.GetGraphComment(t.Context(), latest.DeliveryKey)
			mustProgress(t, e)
			t.Fatalf("the owner's reply only stopped the step again: %s", intent.Candidate)
		}
		due, e := f.db.ListDueGraphDispatches(t.Context(), time.Now().Add(time.Hour), 10)
		mustProgress(t, e)
		if len(due) != 1 {
			t.Fatalf("no agent continuation after the conflict: %+v", due)
		}
		_, reserved, e := f.db.ReserveGraphDispatch(t.Context(), due[0].ID, time.Now())
		mustProgress(t, e)
		if !reserved {
			t.Fatal("continuation not reserved")
		}
		req.Trigger.CommentID, req.Trigger.Body, req.Command = due[0].TriggerID(), "", ParseCommand("/spike recheck")
		_, e = Execute(t.Context(), f.opts, req)
		mustProgress(t, e)
	}
	if calls != 2 {
		t.Fatalf("the conflict never reached the agent: calls=%d", calls)
	}
	if !mergeInProgress {
		t.Fatal("the factory did not start the base merge in the agent's checkout")
	}
	for _, want := range []string{"## Merge conflict to resolve", "change.txt", guidance} {
		if !strings.Contains(resumed.Prompt, want) {
			t.Fatalf("agent prompt lacks %q:\n%s", want, resumed.Prompt)
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		latest, e := f.db.GetGraphOwnerWait(t.Context(), instance.ID)
		mustProgress(t, e)
		if latest.State == "waiting" {
			intent, e := f.db.GetGraphComment(t.Context(), latest.DeliveryKey)
			mustProgress(t, e)
			if intent.Kind != "review" {
				t.Fatalf("resolved conflict did not reach a shipping review: %s", intent.Candidate)
			}
			break
		}
		due, e := f.db.ListDueGraphDispatches(t.Context(), time.Now().Add(time.Hour), 10)
		mustProgress(t, e)
		if len(due) != 1 {
			t.Fatalf("no continuation to the review: %+v", due)
		}
		_, _, e = f.db.ReserveGraphDispatch(t.Context(), due[0].ID, time.Now())
		mustProgress(t, e)
		req.Trigger.CommentID, req.Trigger.Body, req.Command = due[0].TriggerID(), "", ParseCommand("/spike recheck")
		_, e = Execute(t.Context(), f.opts, req)
		mustProgress(t, e)
	}
	prepared, err := preparedDelivery(t.Context(), f.db, instance.ID)
	mustProgress(t, err)
	deliveryGit(t, checkout, "merge-base", "--is-ancestor", prepared.Binding.BaseCommit, prepared.Commit)
	if got := deliveryGit(t, checkout, "show", prepared.Commit+":change.txt"); got != "spike change\nmain change" {
		t.Fatalf("prepared candidate lost the resolution: %q", got)
	}
	if remote.merges != 0 || remote.closes != 0 {
		t.Fatal("conflict resolution shipped without the owner's ship")
	}
}

// #1560: a base merge conflict at preparation goes back to the agent through
// revalidate, naming its files, instead of stopping on a question that no
// reply can answer: a reply only re-ran the step into the identical stop.
func TestGraphDeliveryConflictRevalidatesWithItsFiles(t *testing.T) {
	for _, paths := range [][]string{{"tests/browser/test_budget_actuals.py"}, nil} {
		t.Run(fmt.Sprint(len(paths)), func(t *testing.T) {
			f, h, req, forge, head := graphFinalizationFixture(t)
			h.Operation = "push"
			h.SyncBase = func(context.Context, Options, ActivityRequest, GraphDeliveryBinding, string) (syncBaseOutput, error) {
				return syncBaseOutput{Result: "conflict", Commit: head, Conflicts: paths, Reason: "main conflicts with lf/repair; the working branch is unchanged"}, nil
			}
			out, err := h.Execute(t.Context(), f.opts, req)
			mustProgress(t, err)
			if forge.creates != 0 || forge.merges != 0 {
				t.Fatalf("conflicted candidate reached the forge: creates=%d merges=%d", forge.creates, forge.merges)
			}
			if paths == nil {
				if out.Outcome != "blocked" || strings.Contains(out.Diagnostic, "how to resolve") {
					t.Fatalf("conflict without paths: %s %q", out.Outcome, out.Diagnostic)
				}
				return
			}
			var progress graphDeliveryProgress
			mustProgress(t, json.Unmarshal(out.Output, &progress))
			if out.Outcome != "revalidate" || !strings.Contains(out.Diagnostic, paths[0]) || !slices.Equal(progress.Conflicts, paths) {
				t.Fatalf("conflict not handed to the agent: %s %q %+v", out.Outcome, out.Diagnostic, progress.Conflicts)
			}
		})
	}
}

// Only the agent whose latest preparation was handed a conflict starts the
// conflicted merge; a later successful preparation clears it.
func TestDeliveryConflictHandoffFollowsTheLatestPreparation(t *testing.T) {
	f, _, _, instance := persistentStopReporterFixture(t)
	profile := &graphexec.Profile{Nodes: []graphexec.Node{
		{Name: "spike", Action: ResearchAgentAction},
		{Name: "prepare", Action: graphexec.DeliverAction, Attrs: map[string]string{"lf_operation": "push", "lf_source": "spike"}},
	}}
	at := time.Now().UTC()
	current := instance.CurrentNode
	step := func(next, outcome string, record any) {
		t.Helper()
		attempt, err := f.db.StartGraphNodeAttempt(t.Context(), store.GraphAttemptStart{InstanceID: instance.ID, Node: current, FactoryStep: true, StartedAt: at})
		mustProgress(t, err)
		completion := store.GraphCompletion{Status: store.GraphSucceeded, Outcome: outcome, FinishedAt: at.Add(time.Second), InstanceStatus: store.GraphRunning,
			Transition: &store.GraphTransition{InstanceID: instance.ID, FromNode: current, ToNode: next, OnOutcome: outcome, At: at.Add(time.Second)}}
		current = next
		if record != nil {
			raw, err := json.Marshal(record)
			mustProgress(t, err)
			completion.Outputs = []store.GraphOutput{{Kind: store.GraphOutputJSON, Payload: raw}}
		}
		mustProgress(t, f.db.CompleteGraphNodeAttempt(t.Context(), attempt.ID, completion))
		at = at.Add(2 * time.Second)
	}
	want := func(agent string, expected bool) {
		t.Helper()
		got, err := deliveryConflictHandoff(t.Context(), f.db, profile, instance.ID, agent)
		mustProgress(t, err)
		if got != expected {
			t.Fatalf("handoff for %s = %t, want %t", agent, got, expected)
		}
	}
	// Each step completes the current node and moves to the named one.
	step("prepare", "done", nil)
	want("spike", false)
	step("spike", "revalidate", deliveryRevalidation{Record: "delivery_revalidation", Reason: "base moved"})
	want("spike", false)
	step("prepare", "done", nil)
	step("spike", "revalidate", deliveryRevalidation{Record: "delivery_revalidation", Reason: "conflict", Conflicts: []string{"a.go"}, OwnerGuidance: "keep both"})
	want("spike", true)
	want("other", false)
	step("spike", "ask", nil)
	want("spike", true)
	step("prepare", "done", nil)
	step("review", "ready", nil)
	want("spike", false)
}

// #1560: a Spike or Bug agent handed a delivery conflict gets the conflicted
// base merge started in its checkout even when its own base sync was skipped
// (auto-sync off, a Sync: Off label or the behind cap), but never while task
// reconciliation is unresolved.
func TestDeliveryConflictHandoffStartsTheMergeWhenSyncWasSkipped(t *testing.T) {
	for _, taskDeferred := range []bool{false, true} {
		t.Run(fmt.Sprint("task deferred ", taskDeferred), func(t *testing.T) {
			const branch = "lf/1560-task"
			repo := gittest.New(t)
			repo.Git("branch", branch)
			binary, err := git.Resolve(t.Context())
			mustProgress(t, err)
			clone, err := binary.Open(t.Context(), repo.Dir)
			mustProgress(t, err)
			ensured, err := git.EnsureWorktree(t.Context(), clone, git.EnsureWorktreeOptions{Dir: filepath.Join(t.TempDir(), "task"), Branch: branch, BaseBranch: gittest.DefaultBranch})
			mustProgress(t, err)
			tree := ensured.Worktree
			mustProgress(t, os.WriteFile(filepath.Join(tree.Path(), "change.txt"), []byte("spike change\n"), 0600))
			deliveryGit(t, tree.Path(), "add", "change.txt")
			deliveryGit(t, tree.Path(), "commit", "--quiet", "-m", "Spike change")
			repo.WriteFile("change.txt", "main change\n")
			repo.Commit("Conflicting base change")
			repo.Git("push", "--quiet", "origin", gittest.DefaultBranch)
			mustProgress(t, clone.Fetch(t.Context(), "origin"))

			task := syncResult{Outcome: syncOutcomeUpToDate}
			if taskDeferred {
				task = syncResult{Outcome: syncOutcomeBlocked, Behind: 1}
			}
			skipped := syncResult{Outcome: syncOutcomeSkipped, Behind: 1, Reason: "auto-sync is turned off for this repository", Task: &task}
			author := git.Author{Name: "Test", Email: "test@example.invalid"}
			base := "origin/" + gittest.DefaultBranch
			merge, err := startStoryMerge(t.Context(), true, tree, base, gittest.DefaultBranch, handoffMergeSync(skipped), author)
			mustProgress(t, err)
			started := exec.Command("git", "-C", tree.Path(), "rev-parse", "--verify", "--quiet", "MERGE_HEAD").Run() == nil
			if taskDeferred {
				if started {
					t.Fatal("a merge was started while task reconciliation is unresolved")
				}
				return
			}
			if !started || merge == nil || merge.FeatureBranch != gittest.DefaultBranch || !slices.Equal(merge.Conflicts, []string{"change.txt"}) {
				t.Fatalf("handed-over conflict not started in the checkout: started=%t merge=%+v", started, merge)
			}
		})
	}
}
