package planbrief

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// PlanTestFault is one refusal of a plan's test plan. Path is relative to the
// storyplan object, such as test_plan.states[1].name or stories[0].tests[2].kind.
type PlanTestFault struct {
	Path    string
	Message string
}

// maxPlanTestList bounds every list of a test plan.
const maxPlanTestList = 256

var (
	planTestEntryID = regexp.MustCompile(`^TP-[0-9]{3,}$`)
	planTestFlowID  = regexp.MustCompile(`^TP-X[0-9]{2,}$`)
)

// ValidatePlanTests checks a plan's test plan against its stories. A plan with
// no test plan and no story test entries has nothing to check.
func ValidatePlanTests(stories []PlanDraft, testPlan *PlanTestPlan) []PlanTestFault {
	hasTests := slices.ContainsFunc(stories, func(d PlanDraft) bool { return len(d.Tests) > 0 })
	if testPlan == nil && !hasTests {
		return nil
	}
	v := &planTestCheck{}
	if testPlan == nil {
		v.fault("test_plan", "The stories carry test entries but the plan has no test_plan; add test_plan with the named states those entries use.")
		testPlan = &PlanTestPlan{}
	} else {
		v.parent(*testPlan)
	}
	for _, s := range testPlan.States {
		v.states = append(v.states, s.Name)
	}
	ids := map[string]string{}
	for i, d := range stories {
		v.story(fmt.Sprintf("stories[%d]", i), d, *testPlan, ids)
	}
	v.flows(stories, *testPlan)
	return v.faults
}

type planTestCheck struct {
	faults []PlanTestFault
	states []string
}

func (v *planTestCheck) fault(path, message string) {
	v.faults = append(v.faults, PlanTestFault{Path: path, Message: message})
}

// list refuses a list over the bound and reports whether it is within it.
func (v *planTestCheck) list(path string, n int) bool {
	if n > maxPlanTestList {
		v.fault(path, fmt.Sprintf("This list has %d entries; keep it to at most %d.", n, maxPlanTestList))
		return false
	}
	return true
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func (v *planTestCheck) parent(p PlanTestPlan) {
	if v.list("test_plan.states", len(p.States)) {
		seen := map[string]int{}
		for i, s := range p.States {
			path := fmt.Sprintf("test_plan.states[%d]", i)
			if blank(s.Name) {
				v.fault(path+".name", "Give the state a name, such as parent-researched.")
			} else if at, ok := seen[s.Name]; ok {
				v.fault(path+".name", fmt.Sprintf("State %q is already listed at test_plan.states[%d]; give each state a unique name.", s.Name, at))
			} else {
				seen[s.Name] = i
			}
			if blank(s.Contains) {
				v.fault(path+".contains", fmt.Sprintf("Say what state %q contains.", s.Name))
			}
		}
	}
	if v.list("test_plan.environment", len(p.Environment)) {
		for i, e := range p.Environment {
			if blank(e) {
				v.fault(fmt.Sprintf("test_plan.environment[%d]", i), "Remove the blank environment entry or name the service or change it stands for.")
			}
		}
	}
	if p.Playwright.UI {
		if len(p.Playwright.Screens) == 0 {
			v.fault("test_plan.playwright.screens", "The plan touches a user interface; list the screens the screenshot comparison covers.")
		}
		if len(p.Playwright.Viewports) == 0 {
			v.fault("test_plan.playwright.viewports", "The plan touches a user interface; list the viewports the screenshot comparison covers.")
		}
	}
	for _, l := range []struct {
		name string
		list []string
	}{{"screens", p.Playwright.Screens}, {"viewports", p.Playwright.Viewports}} {
		path, list := "test_plan.playwright."+l.name, l.list
		if v.list(path, len(list)) {
			for i, e := range list {
				if blank(e) {
					v.fault(fmt.Sprintf("%s[%d]", path, i), "Remove the blank entry or name what it stands for.")
				}
			}
		}
	}
}

// kind checks a test kind; unit tests get their own message.
func (v *planTestCheck) kind(path, kind string) {
	switch {
	case strings.EqualFold(strings.TrimSpace(kind), "unit"):
		v.fault(path, "Unit tests are never planned in Plan; remove the entry or plan it as integration, e2e or playwright.")
	case !slices.Contains(PlanTestKinds, kind):
		v.fault(path, fmt.Sprintf("Kind %q is unknown; use one of %s.", kind, strings.Join(PlanTestKinds, ", ")))
	}
}

func (v *planTestCheck) state(path, state string) {
	switch {
	case blank(state):
		v.fault(path, "Name the state this test runs in, one listed in test_plan.states.")
	case !slices.Contains(v.states, state):
		v.fault(path, fmt.Sprintf("State %q is not listed in test_plan.states; add it there or use a listed state.", state))
	}
}

func (v *planTestCheck) proves(path, proves string) {
	if blank(proves) || strings.ContainsAny(proves, "\r\n") {
		v.fault(path, "Say in one nonblank line what this test proves.")
	}
}

func (v *planTestCheck) story(base string, d PlanDraft, p PlanTestPlan, ids map[string]string) {
	criteria := map[string]bool{}
	for _, c := range d.Criteria {
		criteria[c.ID] = true
	}
	covered := map[string]bool{}
	if v.list(base+".tests", len(d.Tests)) {
		for i, t := range d.Tests {
			path := fmt.Sprintf("%s.tests[%d]", base, i)
			switch {
			case !planTestEntryID.MatchString(t.ID):
				v.fault(path+".id", fmt.Sprintf("Test id %q is invalid; use TP- followed by at least three digits, such as TP-001.", t.ID))
			case ids[t.ID] != "":
				v.fault(path+".id", fmt.Sprintf("Test id %s is already used at %s; give each test entry of the plan a unique id.", t.ID, ids[t.ID]))
			default:
				ids[t.ID] = path
			}
			v.kind(path+".kind", t.Kind)
			if t.Kind == "playwright" && !p.Playwright.UI {
				v.fault(path+".kind", "A playwright test needs test_plan.playwright.ui set to true with its screens and viewports.")
			}
			v.state(path+".state", t.State)
			v.proves(path+".proves", t.Proves)
			if len(t.Covers) == 0 {
				v.fault(path+".covers", "List the criteria of this story the test covers, such as AC-001.")
			}
			if !v.list(path+".covers", len(t.Covers)) {
				continue
			}
			seen := map[string]bool{}
			for j, id := range t.Covers {
				cp := fmt.Sprintf("%s.covers[%d]", path, j)
				switch {
				case !ValidCriterionID(id) || !criteria[id]:
					v.fault(cp, fmt.Sprintf("Criterion %q is not a criterion of this story; cover only this story's criterion ids.", id))
				case seen[id]:
					v.fault(cp, fmt.Sprintf("Criterion %s is listed twice; list each covered criterion once.", id))
				}
				seen[id] = true
				covered[id] = true
			}
		}
	}
	for i, c := range d.Criteria {
		if planCriterionAuto(c) && !covered[c.ID] {
			v.fault(fmt.Sprintf("%s.criteria[%d]", base, i), fmt.Sprintf("Criterion %s is proved automatically but no test entry of this story covers it; add one that lists it in covers.", c.ID))
		}
	}
}

func (v *planTestCheck) flows(stories []PlanDraft, p PlanTestPlan) {
	if !v.list("test_plan.cross_story_flows", len(p.CrossStoryFlows)) {
		return
	}
	keys := map[string]bool{}
	for _, d := range stories {
		keys[d.Key] = true
	}
	ids := map[string]int{}
	for i, f := range p.CrossStoryFlows {
		path := fmt.Sprintf("test_plan.cross_story_flows[%d]", i)
		if !planTestFlowID.MatchString(f.ID) {
			v.fault(path+".id", fmt.Sprintf("Flow id %q is invalid; use TP-X followed by at least two digits, such as TP-X01.", f.ID))
		} else if at, ok := ids[f.ID]; ok {
			v.fault(path+".id", fmt.Sprintf("Flow id %s is already used at test_plan.cross_story_flows[%d]; give each flow a unique id.", f.ID, at))
		} else {
			ids[f.ID] = i
		}
		v.kind(path+".kind", f.Kind)
		if f.Kind == "playwright" && !p.Playwright.UI {
			v.fault(path+".kind", "A playwright flow needs test_plan.playwright.ui set to true with its screens and viewports.")
		}
		v.state(path+".state", f.State)
		v.proves(path+".proves", f.Proves)
		if len(f.Stories) == 0 {
			v.fault(path+".stories", "List the stories of this plan the flow spans, such as story-001.")
		}
		if !v.list(path+".stories", len(f.Stories)) {
			continue
		}
		seen := map[string]bool{}
		for j, key := range f.Stories {
			sp := fmt.Sprintf("%s.stories[%d]", path, j)
			switch {
			case !keys[key]:
				v.fault(sp, fmt.Sprintf("Story %q is not a story of this plan; name only story keys of this plan.", key))
			case seen[key]:
				v.fault(sp, fmt.Sprintf("Story %s is listed twice; list each story once.", key))
			}
			seen[key] = true
		}
	}
}

// planCriterionAuto reports a criterion marked (Auto), either at the start of
// its proof method or in its text, where frozen story bodies carry the marker.
func planCriterionAuto(c PlanCriterion) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.ProofMethod)), "(auto)") || strings.Contains(c.Text, "(Auto)")
}
