// Package agentresult defines the pure, versioned work-result contract. It has
// no persistence or workflow authority; callers supply trusted scope separately.
package agentresult

import (
	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/planbrief"
)

// SchemaVersion identifies the application format independently of workflow.
const SchemaVersion = 1

// MaxBytes bounds serialized authored input before decoding.
const MaxBytes = agent.MaxContributionBytes

// MaxDepth bounds nested JSON containers, including the root.
const MaxDepth = 32

// Diagnostic describes a safe, actionable validation fault.
type Diagnostic = agent.ContributionDiagnostic

// Diagnostics distinguishes rejection from incomplete inspection.
type Diagnostics = agent.ContributionDiagnostics

// CreateInput contains only agent-authored content.
type CreateInput struct {
	Result Result `json:"result"`
}

// Metadata contains factory-owned attribution, never credentials.
type Metadata struct {
	Workflow agent.Workflow `json:"workflow,omitempty"`

	SchemaVersion             int    `json:"schema_version"`
	Task                      string `json:"task"`
	RunID                     int64  `json:"run_id"`
	AttemptID                 string `json:"attempt_id"`
	Mode                      string `json:"mode"`
	ResultID                  string `json:"result_id"`
	ResultRevision            int64  `json:"result_revision"`
	ScopeRef                  string `json:"scope_ref,omitempty"`
	RequestID                 string `json:"request_id,omitempty"`
	WorkflowVersion           int    `json:"workflow_version,omitempty"`
	SubmissionContractVersion int    `json:"submission_contract_version,omitempty"`
}

// Snapshot combines trusted attribution and an authored result.
type Snapshot struct {
	Meta   Metadata `json:"meta"`
	Result Result   `json:"result"`
}

// Context is factory input, never decoded from authored JSON. AggregateValidator
// resolves retained aggregate facts; absence cannot establish aggregate proof.
type Context struct {
	Workflow         agent.Workflow
	SchemaVersion    int
	Mode             string
	WorkflowVersion  int
	QuestionsAllowed bool
	// WriteAccess is set only by a graph runtime for a node whose access level
	// grants edits. A finished result from such a node must report its change.
	WriteAccess bool
	// ReviewRole scopes a Validate reviewer's required coverage (acceptance,
	// code or architecture). Empty requires every criterion and review.
	ReviewRole string
	// RepairRole is set only for the Validate repair node and enables the
	// repair report; reviewers and every other node must not send one.
	RepairRole bool
	// Report is set only for the Validate reporter node: the items of the
	// current state and the actions each admits. It enables the report payload.
	Report *ReportScope
	// CoordinatorRole is set only for an Implement agent that runs on the
	// parent's (coordinator's) session, such as the sync resolver. It works on
	// the feature branch, not on a story, so its result names no story and a
	// completed result needs no story scope.
	CoordinatorRole     bool
	PlanScope           planbrief.ContentScope
	Stories             map[string]agent.ContributionStory
	EngineeringComplete map[string]bool
	RequireAggregate    bool
	AggregateValidator  func(agent.EngineeringContribution) Diagnostics
	// PlanGraph is non-nil only for a graph Plan node. It carries the values the
	// factory binds to the request and marks the run as graph Plan, which is what
	// selects the story request and story set branches over the legacy planning
	// fields. Absent, the mode-plan contract is the legacy one, unchanged.
	PlanGraph *PlanGraphBinding
}

// Result contains common content and exactly one mode payload.
type Result struct {
	Outcome        string          `json:"outcome"`
	Comment        string          `json:"comment"`
	Reason         string          `json:"reason,omitempty"`
	Questions      []Question      `json:"questions,omitempty"`
	Recommendation *Recommendation `json:"recommendation,omitempty"`
	Artifacts      []Artifact      `json:"artifacts,omitempty"`
	Payload        Payload         `json:"payload"`
}

// Question requests permitted owner input without recording an answer. Audience
// names the role that can settle it, so one report can carry questions for
// several people and each of them reads only their own.
type Question struct {
	ID                string   `json:"id"`
	Audience          string   `json:"audience"`
	Text              string   `json:"text"`
	Options           []Option `json:"options,omitempty"`
	RecommendedOption string   `json:"recommended_option,omitempty"`
}

// QuestionAudiences are the roles a question may be directed at. The set is
// deliberately small; widening it is a schema change, not an agent's choice.
var QuestionAudiences = []string{"business", "technical"}

// Option is a stable choice within one question.
type Option struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Recommendation is advisory and cannot select a workflow mode.
type Recommendation struct {
	Text   string `json:"text"`
	Action string `json:"action,omitempty"`
}

// Artifact references a rooted artifact without proving retained bytes.
type Artifact struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
}

// Payload selects one of the factory-bound work modes.
type Payload struct {
	// Bug carries a Bug agent's notes, in the same shape as Spike's.
	Bug *Spike `json:"bug,omitempty"`

	Research  *Research  `json:"research,omitempty"`
	Plan      *Plan      `json:"plan,omitempty"`
	Implement *Implement `json:"implement,omitempty"`
	Validate  *Validate  `json:"validate,omitempty"`
	Spike     *Spike     `json:"spike,omitempty"`
	// Doctor carries the Doctor's private notes in the Spike shape.
	Doctor *Spike `json:"doctor,omitempty"`
}

// Research holds a Research agent's private notes. Only the request is
// required; the agent's deliverable is the RESEARCH_BRIEF.md it writes. The
// brainstorm ledger reuses this shape for its findings and decisions.
type Research struct {
	Request     string      `json:"request"`
	Findings    []Finding   `json:"findings,omitempty"`
	Decisions   []Statement `json:"decisions,omitempty"`
	Assumptions []Statement `json:"assumptions,omitempty"`
}

// Statement is a stable narrative item.
type Statement struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Finding is an identified research claim with optional source evidence.
type Finding struct {
	ID       string            `json:"id"`
	Text     string            `json:"text"`
	Evidence []SourceReference `json:"evidence,omitempty"`
}

// SourceReference identifies source context without granting read authority.
type SourceReference struct {
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	Revision string `json:"revision,omitempty"`
}

// Spike records one conversational Spike's private notes. The owner reads the
// result's comment and questions; these notes carry the agent's own context
// from one owner reply to the next.
type Spike struct {
	Request   string   `json:"request"`
	WorkDone  []string `json:"work_done,omitempty"`
	Findings  []string `json:"findings,omitempty"`
	Decisions []string `json:"decisions,omitempty"`
	NotDone   []string `json:"not_done,omitempty"`
}

// SpikeFixChangeKinds are the risky kinds of change a repair may declare. A
// repair that touches none of them declares none.
var SpikeFixChangeKinds = []string{"package", "dependency", "schema", "api"}

// Plan draft fields are omitted until supplied; completion invokes the existing
// complete typed validator, including roles, criteria and graph obligations.
//
// A graph Plan node uses neither: its done result carries exactly one of
// StoryRequest and StorySet, and its ask carries neither. Which contract applies
// is decided by the trusted Context (PlanGraph), never by the payload, so a
// legacy Plan can never be turned into a graph Plan by what it sends.
type Plan struct {
	Summary      string                    `json:"summary,omitempty"`
	Context      *agent.PlanningDiscussion `json:"context,omitempty"`
	Stories      []PlanStory               `json:"stories,omitempty"`
	StoryRequest *PlanStoryRequest         `json:"storyrequest,omitempty"`
	StorySet     *PlanStorySet             `json:"storyset,omitempty"`
	StoryPlan    *PlanStoryPlan            `json:"storyplan,omitempty"`
}

// PlanStory retains stable identity while draft detail is enriched.
type PlanStory struct {
	Key                string                         `json:"key"`
	Intent             string                         `json:"intent,omitempty"`
	Title              string                         `json:"title"`
	UserStory          UserStory                      `json:"user_story"`
	AcceptanceCriteria []planbrief.CriterionContent   `json:"acceptance_criteria,omitempty"`
	Tasks              []planbrief.TaskContent        `json:"tasks,omitempty"`
	Architecture       *planbrief.ArchitectureContent `json:"architecture,omitempty"`
	Dependencies       *planbrief.DependencyContent   `json:"dependencies,omitempty"`
}

// UserStory separates required intent from optional draft context.
type UserStory struct {
	Actor   string   `json:"actor,omitempty"`
	Want    string   `json:"want"`
	Benefit string   `json:"benefit,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// ReturnAllocation is optional routing advice from the existing coordinator agent.
// The factory validates keys and falls back when advice is unusable.
type ReturnAllocation struct {
	Story  string `json:"story"`
	Change string `json:"change,omitempty"`
}

// Implement references retained story and aggregate engineering proof.
type Implement struct {
	ReturnAllocation []ReturnAllocation             `json:"return_allocation,omitempty"`
	Stories          []ImplementationStory          `json:"stories,omitempty"`
	AggregateChecks  *agent.EngineeringContribution `json:"aggregate_checks,omitempty"`
	// Deviations are the decisions a story worker made where the plan was
	// silent, one short line each: what was chosen, why, file:line.
	Deviations []string `json:"deviations,omitempty"`
	// Triage is the test manager's verdict on a failing suite. Only a
	// coordinator agent sends it, and only with a completed result.
	Triage *ImplementTriage `json:"triage,omitempty"`
}

// The verdicts of a failure triage.
const (
	TriageTestWrong     = "test_wrong"
	TriageProductWrong  = "product_wrong"
	TriageSpansStories  = "spans_stories"
	TriageFlaky         = "flaky"
	MaxTriageTests      = 100
	MaxTriageTextBytes  = 4000
	MaxTriageFieldBytes = 500
)

// TriageVerdicts is the closed set of triage verdicts.
var TriageVerdicts = []string{TriageTestWrong, TriageProductWrong, TriageSpansStories, TriageFlaky}

// ImplementTriage is the test manager's verdict on the failing tests of a
// suite or nightly run. The factory routes it; the agent never edits a test.
type ImplementTriage struct {
	Verdict   string   `json:"verdict"`
	Tests     []string `json:"tests"`
	Reasoning string   `json:"reasoning"`
	Behaviour string   `json:"behaviour,omitempty"`
	Criterion string   `json:"criterion,omitempty"`
	Location  string   `json:"location,omitempty"`
	Story     string   `json:"story,omitempty"`
	Seed      int64    `json:"seed,omitempty"`
	Issue     string   `json:"issue,omitempty"`
}

// Bounds of the deviations an Implement result may record.
const (
	MaxImplementDeviations     = 20
	MaxImplementDeviationBytes = 500
)

// ImplementationStory reports work against an authorized frozen story.
type ImplementationStory struct {
	Story       string                         `json:"story"`
	Outcome     string                         `json:"outcome"`
	Reason      string                         `json:"reason,omitempty"`
	Engineering *agent.EngineeringContribution `json:"engineering,omitempty"`
	Assessment  *agent.AssessmentContribution  `json:"assessment,omitempty"`
}

// Validate contains reference-only assessments of selected stories.
type Validate struct {
	Stories []AssessmentStory `json:"stories,omitempty"`
	// Repair is the report of the one write-access repair agent. It is valid
	// only under the repair role binding and never together with stories.
	Repair *ValidateRepair `json:"repair,omitempty"`
	// Report is the reporter's owner summary. It is valid only under the
	// reporter scope and never together with stories or a repair report.
	Report *ValidateReport `json:"report,omitempty"`
}

// Repair responses. The factory measures the real change; the agent explains it.
const (
	RepairResponseRepaired = "repaired"
	RepairResponseHandback = "handback"
	RepairResponseBlocked  = "blocked"
)

// RepairResponses is the closed set of repair responses.
var RepairResponses = []string{RepairResponseRepaired, RepairResponseHandback, RepairResponseBlocked}

// RepairUnknownCause is the cause to report when it cannot be found.
const RepairUnknownCause = "unknown"

// ValidateRepair reports what the repair agent found and did. Git holds the
// change; the agent does not echo code.
type ValidateRepair struct {
	Response string          `json:"response"`
	Reason   string          `json:"reason,omitempty"`
	Failures []RepairFailure `json:"failures,omitempty"`
}

// RepairFailure is one failing suite command as the repair agent understood it.
// A repaired failure names the files changed and what was fixed; a handed-back
// one names the objective Implement must carry out.
type RepairFailure struct {
	Command      string           `json:"command"`
	Observed     string           `json:"observed"`
	Cause        string           `json:"cause"`
	Locations    []RepairLocation `json:"locations,omitempty"`
	Expected     string           `json:"expected,omitempty"`
	Objective    string           `json:"objective,omitempty"`
	FilesChanged []string         `json:"files_changed,omitempty"`
	// ChangeKinds declares the risky kinds of change (package, dependency,
	// schema, api) the repair made; the factory also measures what it can see.
	ChangeKinds []string `json:"change_kinds,omitempty"`
	Fixed       string   `json:"fixed,omitempty"`
}

// RepairLocation points at a line of the tested snapshot.
type RepairLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// AssessmentStory retains criterion and review findings without acceptance.
type AssessmentStory struct {
	Story      string                      `json:"story"`
	SnapshotID string                      `json:"snapshot_id"`
	Criteria   []agent.ContributionFinding `json:"criteria"`
	Reviews    []agent.ContributionFinding `json:"reviews"`
}
