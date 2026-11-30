package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cloudvane/litefactory/internal/graphexec"
	"github.com/cloudvane/litefactory/internal/store"
)

// StepCapacity owns the current worker's reservation independently of worker
// lifetime. Replace is atomic and nonblocking; Release is idempotent.
type StepCapacity interface {
	Replace(context.Context, int) (bool, error)
	Release()
	Capacity() (used, total int)
}

// protectedStepCapacity lets the daemon reclassify a reservation at every
// activity boundary, including when the next step has the same slot cost.
type protectedStepCapacity interface {
	ReplaceProtected(context.Context, int, bool) (bool, error)
}

// GraphDispatchUsesProtectedSlot classifies only the retained workflow. A
// mutable team or the requested model tier cannot grant protected capacity.
func GraphDispatchUsesProtectedSlot(ctx context.Context, db *store.DB, dispatch store.GraphDispatch) (bool, error) {
	profile, err := retainedDispatchProfile(ctx, db, dispatch)
	if err != nil {
		return false, err
	}
	node, ok := profile.Node(dispatch.Node)
	if !ok {
		return false, fmt.Errorf("protected capacity node %q is missing", dispatch.Node)
	}
	cost, err := graphexec.SlotCost(profile, dispatch.Node)
	if err != nil || cost != 1 {
		return false, err
	}
	if profile.Mode == "plan" || node.Action == graphexec.JudgeAction {
		return true, nil
	}
	if profile.Mode == "implement" && node.Action != "lf_agent" {
		instance, err := db.GetGraphInstance(ctx, dispatch.InstanceID)
		if err != nil {
			return false, err
		}
		_, err = db.ImplementStoryByWorkerSession(ctx, instance.SessionID)
		if errors.Is(err, store.ErrNotFound) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

type stepCapacityKey struct{}

// WithStepCapacity attaches the factory-owned reservation to a worker.
func WithStepCapacity(ctx context.Context, capacity StepCapacity) context.Context {
	return context.WithValue(ctx, stepCapacityKey{}, capacity)
}

func stepCapacity(ctx context.Context) StepCapacity {
	capacity, _ := ctx.Value(stepCapacityKey{}).(StepCapacity)
	return capacity
}

// WeightedValidateSlots is the shared capacity adapter for nested execution.
// Independent reviewers cost one; a child workflow uses its declared step cost.
type WeightedValidateSlots interface {
	TryAcquireWeighted(context.Context, int) (func(), bool, error)
	Capacity() (used, total int)
}

func capacityDiagnostic(pool, workflow, node string, cost, used, total int) string {
	refusal := "temporary capacity deferral"
	if cost > total {
		refusal = "impossible capacity fit"
	}
	return fmt.Sprintf("%s: pool=%s workflow=%s node=%s requested=%d used=%d available=%d total=%d", refusal, pool, workflow, node, cost, used, total-used, total)
}

// GraphDispatchSlotCost is the capacity a dispatch must hold to start: the
// slot cost of its node in the retained definition, never a mutable team
// workflow. A missing or unreadable retained graph refuses admission.
func GraphDispatchSlotCost(ctx context.Context, db *store.DB, dispatch store.GraphDispatch) (int, error) {
	profile, err := retainedDispatchProfile(ctx, db, dispatch)
	if err != nil {
		return 0, err
	}
	return graphexec.SlotCost(profile, dispatch.Node)
}

func retainedDispatchProfile(ctx context.Context, db *store.DB, dispatch store.GraphDispatch) (*graphexec.Profile, error) {
	instance, err := db.GetGraphInstance(ctx, dispatch.InstanceID)
	if err != nil {
		return nil, err
	}
	pin, err := db.GetGraphDefinition(ctx, instance.DefinitionID)
	if err != nil {
		return nil, err
	}
	var capture store.WorkflowCapture
	if dispatch.LaunchID > 0 {
		capture, err = db.GetWorkflowCapture(ctx, dispatch.LaunchID)
	} else {
		trigger := int64(0)
		if dispatch.ID > 0 {
			trigger = dispatch.TriggerID()
		}
		capture, err = db.WorkflowCaptureForAdmission(ctx, instance.SessionID, trigger, pin.Mode)
	}
	if err != nil {
		return nil, err
	}
	if capture.InstanceID != instance.ID || capture.SessionID != instance.SessionID {
		return nil, fmt.Errorf("retained slot-cost capture belongs to another workflow instance")
	}
	raw := capture.Files
	var files map[string][]byte
	if err = json.Unmarshal(raw, &files); err != nil {
		return nil, err
	}
	graphFile := capture.Provenance.GraphFile
	if graphFile == "" {
		graphFile, err = retainedGraphFile(ctx, db, dispatch.InstanceID)
		if err != nil {
			return nil, err
		}
	}
	dot, found := files[graphFile]
	if !found {
		return nil, fmt.Errorf("retained graph %q is absent", graphFile)
	}
	return graphexec.ParseProfile(dot)
}

// admitGraphCapacity runs before preparation and again at the activity boundary.
// The second check adopts the same live grant instead of charging twice.
func admitGraphCapacity(ctx context.Context, opts Options, instance, launch int64, node, workflow string) (bool, string, error) {
	capacity := stepCapacity(ctx)
	if capacity == nil {
		return true, "", nil
	}
	cost, err := GraphDispatchSlotCost(ctx, opts.DB, store.GraphDispatch{InstanceID: instance, LaunchID: launch, Node: node})
	if err != nil {
		return false, "", fmt.Errorf("read pinned node slot cost: %w", err)
	}
	var admitted bool
	if protected, ok := capacity.(protectedStepCapacity); ok {
		eligible, classifyErr := GraphDispatchUsesProtectedSlot(ctx, opts.DB, store.GraphDispatch{InstanceID: instance, LaunchID: launch, Node: node})
		if classifyErr != nil {
			return false, "", classifyErr
		}
		admitted, err = protected.ReplaceProtected(ctx, cost, eligible)
	} else {
		admitted, err = capacity.Replace(ctx, cost)
	}
	if err != nil {
		return false, "", err
	}
	if admitted {
		return true, "", nil
	}
	used, total := capacity.Capacity()
	return false, capacityDiagnostic("shared", workflow, node, cost, used, total), nil
}

func parkCapacityDeferred(ctx context.Context, opts Options, req Request, instance int64, node string, launch int64) error {
	now := opts.MCP.Now()
	if spent, ok := store.GraphTriggerDispatch(req.Trigger.CommentID); ok {
		_, executed, err := opts.DB.GetRunByTrigger(ctx, req.SessionID, req.Trigger.CommentID)
		if err != nil {
			return err
		}
		if !executed {
			return opts.DB.DeferGraphDispatchForCapacity(context.WithoutCancel(ctx), spent, now.Add(opts.GraphRetryDelay))
		}
		// This dispatch actually executed an earlier agent. Preserve its run and
		// allocate a fresh continuation for the next node, which has not begun.
		_, err = opts.DB.ParkCapturedGraphInstanceAfter(context.WithoutCancel(ctx), instance, node, now.Add(opts.GraphRetryDelay), now, spent, launch)
		return err
	}
	_, err := opts.DB.ParkCapturedGraphInstanceAfter(context.WithoutCancel(ctx), instance, node, now.Add(opts.GraphRetryDelay), now, 0, launch)
	return err
}
