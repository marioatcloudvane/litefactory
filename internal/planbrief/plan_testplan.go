package planbrief

// PlanTestPlan is the parent section of a plan's test plan. The test manager
// writes it inside Plan, right after the plan agent drafts the stories, and the
// owner approves it with the same single /approve as the stories. It holds no
// unit tests: those are never planned in Plan.
type PlanTestPlan struct {
	// States are the named states the plan's tests need.
	States []PlanTestState `json:"states"`
	// Environment lists the services the tests need and any change to compose
	// files, health checks or pipelines.
	Environment []string `json:"environment"`
	// CrossStoryFlows are end-to-end flows that span stories of this plan.
	CrossStoryFlows []PlanTestFlow `json:"cross_story_flows,omitempty"`
	// Playwright says whether the plan touches a user interface and, when it
	// does, which screens and viewports the screenshot comparison covers.
	Playwright PlanPlaywright `json:"playwright"`
}

// PlanTestState is one named state: existing or new, with what it contains.
type PlanTestState struct {
	Name     string `json:"name"`
	Contains string `json:"contains"`
}

// PlanPlaywright is the plan's user-interface test scope.
type PlanPlaywright struct {
	UI        bool     `json:"ui"`
	Screens   []string `json:"screens,omitempty"`
	Viewports []string `json:"viewports,omitempty"`
}

// PlanTestFlow is one cross-story flow, id TP-X01, TP-X02, …, naming the
// stories of this plan it spans.
type PlanTestFlow struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	State   string   `json:"state"`
	Proves  string   `json:"proves"`
	Stories []string `json:"stories"`
}

// PlanTestEntry is one planned test of a story, id TP-001, TP-002, … It
// declares its kind (integration, e2e or playwright, never unit), the named
// state it runs in, what it proves and the story's criteria it covers.
type PlanTestEntry struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	State  string   `json:"state"`
	Proves string   `json:"proves"`
	Covers []string `json:"covers"`
	Notes  string   `json:"notes,omitempty"`
}

// PlanTestKinds are the test kinds a plan may name.
var PlanTestKinds = []string{"integration", "e2e", "playwright"}
