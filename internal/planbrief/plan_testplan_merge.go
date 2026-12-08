package planbrief

import "slices"

// MergePlanTests returns a copy of the plan agent's stories in which each story's Tests come from the test manager's story with the same key; every other field of the test manager's stories is ignored, and a test manager story with an unknown key is ignored.
func MergePlanTests(planAgent []PlanDraft, testManager []PlanDraft) []PlanDraft {
	tests := make(map[string][]PlanTestEntry, len(testManager))
	for _, d := range testManager {
		if _, seen := tests[d.Key]; !seen {
			tests[d.Key] = d.Tests
		}
	}
	merged := slices.Clone(planAgent)
	for i := range merged {
		merged[i].Tests = nil
		if entries := tests[merged[i].Key]; len(entries) > 0 {
			merged[i].Tests = slices.Clone(entries)
			for j := range merged[i].Tests {
				merged[i].Tests[j].Covers = slices.Clone(merged[i].Tests[j].Covers)
			}
		}
	}
	return merged
}
