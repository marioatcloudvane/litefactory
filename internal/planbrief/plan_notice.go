package planbrief

import (
	"maps"
	"slices"
	"strings"

	"github.com/cloudvane/litefactory/internal/commandtext"
)

// PlanNoticeState contains only material owner-facing lifecycle and debt facts.
// Candidate churn and polling revisions are intentionally absent.
type PlanNoticeState struct {
	RequestHolds  map[string]string `json:"request_holds,omitempty"`
	Key           string            `json:"key"`
	State         string            `json:"state,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	Reopened      bool              `json:"reopened,omitempty"`
	Retired       bool              `json:"retired,omitempty"`
	Hold          string            `json:"hold,omitempty"`
	LifecycleHold string            `json:"lifecycle_hold,omitempty"`
	Effect        string            `json:"effect,omitempty"`
	Request       string            `json:"request,omitempty"`
	EffectHold    string            `json:"effect_hold,omitempty"`
}

// NoticeState returns an independent snapshot of material reporting facts.
func (s PlanStoryState) NoticeState() PlanNoticeState {
	n := PlanNoticeState{RequestHolds: maps.Clone(s.EffectHolds), Key: s.Key, State: s.Lifecycle.State, Reason: s.Lifecycle.Reason, Reopened: s.Lifecycle.Reopened, Retired: s.Retired, Hold: s.Hold, LifecycleHold: s.LifecycleHold, EffectHold: s.EffectHold}
	if s.Effect != "" && s.Effect != "applied" && s.EffectHold != "" {
		n.Effect = "unresolved"
		n.Request = s.EffectRequest
	}
	return n
}

// Significant excludes initial healthy observation but includes retained causes.
func (s PlanNoticeState) Significant() bool {
	return len(s.RequestHolds) > 0 || s.State == "closed" || s.Reopened || s.Retired || s.Hold != "" || s.LifecycleHold != "" || s.Effect != "" || s.EffectHold != ""
}

// PlanReplyHold explains why authenticated input cannot act on the current story.
func (s *PlanState) PlanReplyHold(key string) string {
	item, err := s.story(key)
	if err != nil {
		return "This story is no longer part of the plan. Review the remaining stories on the parent issue."
	}
	if !item.Active() {
		return "This story is closed or retired, so a reply here cannot approve it. Review the remaining stories; reopening it starts a fresh review."
	}
	if item.Blocked() {
		return "This story has an unresolved problem reported earlier. Resolve it before approving this story."
	}
	if _, err = s.ReviewRevision(key, item.Stage); err != nil {
		return "A story this one depends on is closed or has an unresolved problem. Resolve that story first, then approve this one."
	}
	return ""
}

// PlanCurrentCommand is the exact command that acts on the story's current
// owner wait, or empty when the story waits for no owner command. It reads only
// saved state, so the command it names is the one the latest review shows.
func (s *PlanState) PlanCurrentCommand(key string) string {
	return s.PlanCommand(key, "", nil)
}

// PlanCommand is the one builder of the owner command a Plan wait shows and
// accepts. A graph names the approval command and its ordered arguments; empty
// means today's /approve-plan with story, stage and candidate. Any other name
// or order renders nothing, so a posted command is always one Go can match.
func (s *PlanState) PlanCommand(key, name string, args []string) string {
	item, err := s.story(key)
	if err != nil || item.Wait == nil || item.Candidate == "" || item.Wait.Candidate != item.Candidate {
		return ""
	}
	switch {
	case approvableWait(item) && (item.Wait.Kind == "review" || len(item.Draft.Questions) == 0):
		if name != "" && (name != "/approve-plan" || strings.Join(args, ",") != "story,stage,candidate") {
			return ""
		}
		return "/approve-plan " + key + " " + item.Stage + " " + item.Candidate
	case item.Wait.Kind == "retire":
		return "/retire-plan " + key + " " + item.Candidate
	}
	return ""
}

// withCurrentCommand appends the command that works now, names an open
// question, or says that nothing is waiting for one.
func (s *PlanState) withCurrentCommand(key, reason string) string {
	if command := s.PlanCurrentCommand(key); command != "" {
		return reason + " The command that works now is `" + command + "`."
	}
	if item, err := s.story(key); err == nil && item.Wait != nil && item.Wait.Kind == "question" {
		return reason + " This story is waiting for your answer to its latest question, not for an approval. Answer it on this issue; the review that follows shows the approval command."
	}
	return reason + " Nothing on this story is waiting for your approval right now; its next review will show the command to use."
}

// PlanReplyReason checks exact approval commands against the current display.
// An approval is read from the first line only; the lines below it are guidance.
// Ordinary discussion and mixed prose retain their normal feedback semantics.
func (s *PlanState) PlanReplyReason(key, body string) string {
	parts := strings.Fields(commandtext.Normalize(body))
	line, _ := PlanCommandLine(body)
	approval := strings.Fields(line)
	item, err := s.story(key)
	if err != nil {
		return "This story could not be found in the plan."
	}
	// Ordinary input may recover a failed stage without approving its held
	// candidate when there is no review waiting, or when only its write is held, as
	// a wait left open by a held write can never be answered (#1521). Other
	// waits retain their revision and hold checks; lifecycle restrictions apply
	// to every reply.
	if item.Active() && (item.Wait == nil || (item.Blocked() && item.Hold == "" && item.LifecycleHold == "")) && (len(parts) == 0 || (parts[0] != "/approve-plan" && parts[0] != "/retire-plan")) {
		return ""
	}
	if reason := s.PlanReplyHold(key); reason != "" {
		return reason
	}
	w := item.Wait
	if w != nil {
		revision, err := s.ReviewRevision(key, item.Stage)
		if err != nil || revision != w.Revision {
			return "This story, a story it depends on, or a shared decision changed after the latest review. Wait for the updated review and use the command it shows."
		}
	}
	if len(approval) >= 4 && approval[0] == "/approve-plan" {
		if w == nil || !approvableWait(item) || approval[1] != key || approval[2] != item.Stage || approval[3] != item.Candidate || w.Candidate != item.Candidate {
			return s.withCurrentCommand(key, "This approval does not match the latest review of this story, so nothing was approved.")
		}
		if len(item.Draft.Questions) > 0 {
			return "This story still has open questions. Answer them on this issue before approving it."
		}
		for _, stage := range planStages[:max(0, slices.Index(planStages, item.Stage))] {
			ref, err := s.ReviewRevision(key, stage)
			if err != nil || item.Approvals[stage] != ref {
				// This wait can never be approved, so the command that works is
				// the one the state shows once that wait is cleared.
				repaired := *s
				repaired.Stories = slices.Clone(s.Stories)
				repaired.ClearStaleWaits()
				return repaired.withCurrentCommand(key, "An earlier stage of this story needs your approval again before this stage can be approved.")
			}
		}
	}
	if len(parts) > 0 && parts[0] == "/retire-plan" {
		if len(parts) != 3 || w == nil || w.Kind != "retire" || parts[1] != key || parts[2] != item.Candidate || w.Candidate != item.Candidate {
			return s.withCurrentCommand(key, "This retirement reply does not match the latest proposal for this story, so nothing was retired.")
		}
	}
	return ""
}
