package planbrief

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

var (
	// planRevisionText matches a full or shortened revision: an explicit
	// revision is checked exactly, so a stale or wrong one is refused rather
	// than read as guidance and bound to the review waiting now.
	planRevisionText = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	planStoryKeyText = regexp.MustCompile(`^story-[0-9]{3,}$`)
)

// explicitStoryApproval reports an `/approve-plan <key> <stage> <candidate>`
// command: its second word names a story key, or its third word names a stage.
// Such a command keeps its exact checks, so a wrong-story or stale approval is
// refused and never bound to another waiting review.
func (s PlanState) explicitStoryApproval(fields []string) bool {
	if len(fields) < 2 {
		return false
	}
	if planStoryKeyText.MatchString(fields[1]) || slices.ContainsFunc(s.Stories, func(item PlanStoryState) bool { return item.Key == fields[1] }) {
		return true
	}
	return len(fields) > 2 && slices.Contains(planStages, fields[2])
}

// ExpandBareApproval binds an approval command written without its revision or
// story arguments, such as a bare `/approve-plan-set` or `/approve-plan looks
// good`, to the one review waiting now. key limits `/approve-plan` to one story;
// empty means any story of the plan. An explicit revision or story key is left
// for the exact checks. Text after the bare command stays as guidance. Several
// waiting reviews are refused with the commands to choose from.
func (s PlanState) ExpandBareApproval(body, key string) (string, error) {
	line, rest := PlanCommandLine(body)
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return body, nil
	}
	var command string
	var extra []string
	switch fields[0] {
	case "/approve-plan-set":
		if len(fields) > 1 && planRevisionText.MatchString(fields[1]) || s.AssembledWait == "" {
			return body, nil
		}
		command, extra = "/approve-plan-set "+s.AssembledWait, fields[1:]
	case "/approve-plan":
		if len(fields) > 1 && fields[1] == "set" {
			set := s.StorySet
			if len(fields) > 2 && planRevisionText.MatchString(fields[2]) || set == nil || set.Revision == "" || set.Promoted {
				return body, nil
			}
			command, extra = PlanSetPromotionCommand(set.Revision), fields[2:]
			break
		}
		if s.explicitStoryApproval(fields) {
			return body, nil
		}
		var waiting []string
		for i := range s.Stories {
			item := &s.Stories[i]
			if (key == "" || item.Key == key) && item.Active() && !item.Blocked() && approvableWait(item) {
				waiting = append(waiting, "/approve-plan "+item.Key+" "+item.Wait.Stage+" "+item.Wait.Candidate)
			}
		}
		switch len(waiting) {
		case 0:
			return body, nil
		case 1:
			command, extra = waiting[0], fields[1:]
		default:
			return body, errors.New("several reviews are waiting, so nothing was approved; reply with one of: `" + strings.Join(waiting, "`, `") + "`.")
		}
	default:
		return body, nil
	}
	guidance := strings.TrimSpace(strings.Join(extra, " ") + "\n" + rest)
	if guidance == "" {
		return command, nil
	}
	return command + "\n" + guidance, nil
}
