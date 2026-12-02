package turn

import (
	"strings"
	"unicode"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/commandtext"
)

// SpikeCommand names the original explicit work command.
const SpikeCommand = "/spike"

// DoctorCommand starts or continues the Doctor on a stopped task. Any text
// after it is the owner's guidance for the Doctor.
const DoctorCommand = "/doctor"

// ScheduleCommand names the factory-only scheduling control.
const ScheduleCommand = "/schedule"

// ConfirmCommand names the factory-only confirmation control (US-12): the
// only comment grammar that can apply a stored conflict-resolution
// proposal. Like [ScheduleCommand] it never spawns an agent run.
const ConfirmCommand = "/confirm"

// bareInstructions is the instruction a work command carries when the owner
// writes it bare. A bare "/implement" means "carry on with the approved work";
// the issue itself says what that work is, so the default only names the
// mode's job. Bare "/validate" is absent on purpose: it still draws the reply
// asking for text until the Validate rework settles its grammar.
var bareInstructions = map[string]string{
	SpikeCommand: "Work on the request described in this issue.",
	"/research":  "Research the request described in this issue.",
	"/plan":      "Plan the request described in this issue.",
	"/implement": "Implement the approved stories, continuing from where the work stopped.",
}

// PlanControlCommands are the owner's graph Plan controls on the parent issue:
// promoting a proposed story set, approving the assembled plan, requesting a
// new story and approving the one whole plan with a bare `/approve`. They are not modes; the graph Plan runtime interprets the
// comment body exactly, so the parser only has to deliver it to a Plan turn.
var PlanControlCommands = []string{"/approve-plan", "/approve-plan-set", "/plan-new-story", PlanApproveCommand}

// CommandKind is what a comment body turned out to be asking for.
//
// Every kind advances the watermark once it has been handled. Consuming the
// comment is what stops the daemon from reprocessing it on the next tick, and
// that has to happen whether the comment started a run, drew a reply or was
// ignored.
type CommandKind int

const (
	// KindNone is a body with nothing in it — empty or whitespace only. It is
	// recorded and ignored: no reply, no run.
	//
	// Free text used to land here too. It no longer does: an owner who writes
	// a sentence is asking for something, and [KindFreeText] acts on it.
	KindNone CommandKind = iota

	// KindSpike is an actionable work command ("/spike", "/research", "/plan",
	// "/implement" or "/validate"). Written bare, it carries its mode's
	// default instruction from [bareInstructions] ("/validate" excepted).
	KindSpike

	// KindFreeText is an owner comment that opens with something other than a
	// command token. It spawns a run whose mode the daemon resolves before the
	// turn starts.
	KindFreeText

	// KindSpikeEmpty is a bare "/validate" with no text after it. It draws a
	// reply asking for text and spawns nothing. Every other work command run
	// bare takes its default from [bareInstructions] instead.
	KindSpikeEmpty

	// KindSchedule is a Litefactory-owned control command. It never starts an
	// agent run; its grammar is parsed separately with an injected receipt time
	// and timezone before later factory code persists or refuses it.
	KindSchedule

	// KindConfirm is a Litefactory-owned control command (US-12): the
	// confirmation grammar that applies a stored conflict-resolution
	// proposal. Its grammar is parsed separately, by internal/confirm, and
	// it never starts an agent run — the same discipline [KindSchedule]
	// already holds. Ownership is checked after parsing, not by this
	// package.
	KindConfirm

	// KindUnknown is any slash command outside Litefactory's active vocabulary.
	KindUnknown

	// KindPlanControl is one of [PlanControlCommands]. It starts a Plan turn
	// only for a session admitted to graph Plan; the daemon answers it as an
	// unknown command everywhere else. Text is the whole trimmed body, because
	// the graph Plan runtime matches the exact command text.
	KindPlanControl

	// KindValidateControl is one of [ValidateControlCommands]: the owner's
	// verdict, finding choice, push, merge, close or ship confirmation for a Validate
	// run. Like a Plan control it starts a turn only for a session that has a
	// Validate graph; everywhere else it is answered as an unknown command. Text
	// is the whole trimmed body, because the Validate resolve step matches the
	// exact grammar and the report revision itself.
	KindValidateControl

	// KindJudge requests an isolated advisory assessment of saved work.
	KindJudge

	// KindDoctor is "/doctor [guidance]": start the Doctor on this task. The
	// text may be empty; the Doctor then works from the task's evidence.
	KindDoctor
)

// String renders the kind for logs and test failures.
func (k CommandKind) String() string {
	switch k {
	case KindNone:
		return "none"
	case KindSpike:
		return "spike"
	case KindFreeText:
		return "free_text"
	case KindSpikeEmpty:
		return "spike_empty"
	case KindSchedule:
		return "schedule"
	case KindConfirm:
		return "confirm"
	case KindUnknown:
		return "unknown"
	case KindPlanControl:
		return "plan_control"
	case KindValidateControl:
		return "validate_control"
	case KindJudge:
		return "judge"
	case KindDoctor:
		return "doctor"
	default:
		return "invalid"
	}
}

// Command is the result of parsing one comment body: what the comment asked
// for, and the text attached to the command.
//
// It is a value, not a tuple of booleans, because two callers consume it — the
// daemon, deciding whether to start a turn, and the reply path, deciding what
// to post — and they must not be able to disagree about what the comment said.
type Command struct {
	// Kind is what the body asked for.
	Kind CommandKind

	// Name is the command token in canonical lowercase form, including the
	// leading slash, for example "/spike" or "/plan". It is empty for
	// [KindNone] and [KindFreeText], neither of which named a command.
	//
	// This is the lowercased token rather than what the author typed, and its
	// character set is restricted by the parser, so a reply may quote it
	// without smuggling markup out of a comment body and back into one.
	Name string

	// Text is the instruction the comment carries, with surrounding whitespace
	// trimmed: the argument to /spike for [KindSpike], the whole body for
	// [KindFreeText], and the unparsed scheduling control for [KindSchedule].
	// Newlines are kept, so a multi-line request keeps its shape. It is non-empty
	// exactly when a run spawns, except that schedule controls retain their text
	// for the factory-only grammar.
	//
	// Any [AskTag] line the body carried has been removed. The tag is
	// litefactory's own control vocabulary and asked for nothing; what is left
	// here is what the owner asked for (AC-A1.8).
	Text string

	// Tagged says the body carried the [AskTag] line: the owner opted this run
	// in to asking questions rather than guessing.
	//
	// It is a fact about the body and nothing more. It is set on every kind,
	// including the ones that spawn no run, because it says what the comment
	// contained and not what was done about it. [questionPermission] combines
	// the mode default, this opt-in and explicit current no-question instructions.
	Tagged bool
}

// Spawns reports whether this command starts a run. A Plan control spawns a
// Plan turn only where the daemon admits it; see [KindPlanControl].
func (c Command) Spawns() bool {
	return c.Kind == KindSpike || c.Kind == KindFreeText || c.Kind == KindPlanControl || c.Kind == KindValidateControl || c.Kind == KindDoctor
}

// NeedsReply reports whether this command should draw a comment back. The
// kinds that act — a spike and free text — are answered by the run report, and
// an empty body is answered with silence.
func (c Command) NeedsReply() bool {
	switch c.Kind {
	case KindSpikeEmpty, KindUnknown:
		return true
	case KindNone, KindSpike, KindFreeText, KindSchedule, KindConfirm, KindPlanControl, KindValidateControl, KindJudge, KindDoctor:
		return false
	default:
		return false
	}
}

// ParseCommand classifies the body of a forge comment.
//
// Only the first non-whitespace token is considered (AC-2.18). A "/spike"
// halfway down a comment is prose, not an instruction — a comment discussing
// what to spike must not become one. Leading whitespace and blank lines before
// the token are skipped. A whole first-line single-backtick command span is
// unwrapped for interpretation; provider and stored bodies remain unchanged.
//
// Matching is case-insensitive: phone keyboards capitalise the first word of a
// message, and "/Spike" is a typo the tool should absorb rather than answer
// with "unknown command". There is no command whose meaning depends on case,
// so nothing is lost.
//
// A token only counts as a command if it is a slash followed by a plain word
// — letters, digits, underscores and hyphens. That keeps a comment opening
// with a path such as "/usr/bin/security is on the PATH" as free text, and it
// bounds what [Command.Name] can contain.
//
// A body that names no command at all is [KindFreeText] and carries the whole
// body as its instruction. Only a body with nothing in it is [KindNone].
//
// # The ask tag
//
// [AskTag] is read here and nowhere else, and that is the point of reading it
// here: this is the single choke point every text-carrying path goes through,
// so the tag is found and removed once for the issue body and the comment
// alike. It is taken off the body before the body is tokenised, which is what
// makes the awkward shapes fall out rather than needing to be special-cased:
//
//   - a comment that is nothing but the tag classifies as [KindNone] — no run,
//     no reply, the comment consumed (AC-A1.9). Left in, it would have become
//     free text with an empty instruction, and BuildPrompt would have refused it
//     with ErrInvalidPrompt: a run that died on a validation error naming
//     nothing the owner could act on;
//   - "/spike do X" with a tag line under it keeps its argument and loses the
//     tag, so the tag cannot reach [harness.PromptInput.Instruction] on the
//     spike path either (AC-A1.8, F-15);
//   - a "/spike" whose whole argument was the tag is a bare "/spike" and runs
//     with its default instruction from [bareInstructions].
//
// The tag is remembered in [Command.Tagged] whatever the body then turns out to
// be. Whether the run may actually ask is that bit AND the mode; see
// [modeMayAsk].
//
// ParseCommand never fails. Every body classifies as something, because every
// comment the daemon reads has to be disposed of one way or another — and the
// tag parser cannot fail either, precisely so that contract still holds.
func ParseCommand(body string) Command {
	if commandtext.DiscussionSummary(body) {
		return Command{Kind: KindNone}
	}
	body = commandtext.Normalize(body)
	tagged := HasAskTag(body)
	if tagged {
		body = stripAskTag(body)
	}

	token, rest := firstToken(body)
	if !isCommandToken(token) {
		// firstToken returns an empty token only for a body that is entirely
		// whitespace, which is the one thing there is nothing to act on in.
		if token == "" {
			return Command{Kind: KindNone, Tagged: tagged}
		}
		return Command{Kind: KindFreeText, Text: strings.TrimSpace(body), Tagged: tagged}
	}

	name := strings.ToLower(token)
	switch name {
	case SpikeCommand, "/research", "/plan", "/implement", "/validate":
		text := strings.TrimSpace(rest)
		if text == "" {
			text = bareInstructions[name]
		}
		if text == "" {
			return Command{Kind: KindSpikeEmpty, Name: name, Tagged: tagged}
		}
		return Command{Kind: KindSpike, Name: name, Text: text, Tagged: tagged}
	case DoctorCommand:
		return Command{Kind: KindDoctor, Name: name, Text: strings.TrimSpace(rest), Tagged: tagged}
	case "/judge":
		return Command{Kind: KindJudge, Name: name, Text: strings.TrimSpace(rest), Tagged: tagged}
	case ScheduleCommand:
		return Command{Kind: KindSchedule, Name: name, Text: strings.TrimSpace(rest), Tagged: tagged}
	case ConfirmCommand:
		return Command{Kind: KindConfirm, Name: name, Text: strings.TrimSpace(rest), Tagged: tagged}
	case PlanControlCommands[0], PlanControlCommands[1], PlanControlCommands[2], PlanControlCommands[3]:
		return Command{Kind: KindPlanControl, Name: name, Text: strings.TrimSpace(body), Tagged: tagged}
	case ValidateRepairCommand, ValidateCheckCommand, ValidateFindingCommand, ValidatePushCommand, ValidateMergeCommand, ValidateCloseCommand, ValidateShipCommand, ValidateImplementCommand, ValidateReturnCommand, ValidateFactoryBugCommand:
		return Command{Kind: KindValidateControl, Name: name, Text: strings.TrimSpace(body), Tagged: tagged}
	default:
		return Command{Kind: KindUnknown, Name: name, Tagged: tagged}
	}
}

// Mode returns the concrete mode named by an actionable slash command.
func (c Command) Mode() (agent.Mode, bool) {
	if c.Kind == KindPlanControl {
		return agent.ModePlan, true
	}
	if c.Kind == KindValidateControl {
		return agent.ModeValidate, true
	}
	if c.Kind == KindDoctor {
		return agent.ModeDoctor, true
	}
	if c.Kind != KindSpike || len(c.Name) < 2 {
		return "", false
	}
	return agent.ParseMode(c.Name[1:])
}

// firstToken splits off the first whitespace-delimited token of body and
// returns it with everything after it. Both are empty for a body that is
// entirely whitespace.
func firstToken(body string) (token, rest string) {
	start := strings.IndexFunc(body, func(r rune) bool { return !unicode.IsSpace(r) })
	if start < 0 {
		return "", ""
	}
	body = body[start:]

	end := strings.IndexFunc(body, unicode.IsSpace)
	if end < 0 {
		return body, ""
	}
	return body[:end], body[end:]
}

// isCommandToken reports whether token is a slash followed by a plain word.
func isCommandToken(token string) bool {
	word, ok := strings.CutPrefix(token, "/")
	if !ok || word == "" {
		return false
	}
	for i, r := range word {
		alphanumeric := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		interiorPunctuation := i > 0 && (r == '-' || r == '_')
		if !alphanumeric && !interiorPunctuation {
			return false
		}
	}
	return true
}
