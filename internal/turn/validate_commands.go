package turn

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/cloudvane/litefactory/internal/commandtext"
	"github.com/cloudvane/litefactory/internal/store"
)

// The Validate owner commands. None needs a report revision or a digest: a
// command always applies to the run that is waiting for the owner now.
const (
	ValidateCheckCommand = "/validate-check"
	ValidatePushCommand  = "/validate-push"
	ValidateMergeCommand = "/validate-merge"
	ValidateCloseCommand = "/validate-close"
	ValidateShipCommand  = "/validate-ship"
	// ValidateImplementCommand sends the findings back to Implement.
	ValidateImplementCommand = "/validate-implement"
	// ValidateReturnCommand sends the work back to Implement with the owner's
	// explanation; it is /validate-implement with required text.
	ValidateReturnCommand = "/return"
)

// ValidateShipWord is the plain one-word reply that ships the waiting report.
const ValidateShipWord = "ship"

// ValidateControlCommands lists the Validate owner commands.
var ValidateControlCommands = []string{ValidateCheckCommand, ValidatePushCommand, ValidateMergeCommand, ValidateCloseCommand, ValidateShipCommand, ValidateImplementCommand, ValidateReturnCommand}

// IsValidateControlCommand reports whether a command token is one of them.
func IsValidateControlCommand(name string) bool {
	for _, c := range ValidateControlCommands {
		if name == c {
			return true
		}
	}
	return false
}

// IsValidateShipWord says the body is the plain word "ship" and nothing else.
func IsValidateShipWord(body string) bool {
	return strings.EqualFold(strings.Trim(strings.TrimSpace(body), "`.!"), ValidateShipWord)
}

// validateCommandLimit bounds a command line; validateBodyLimit the whole
// comment, guidance included.
const (
	validateCommandLimit = 2048
	validateBodyLimit    = 65536
)

// ValidateCommand is one parsed owner command.
type ValidateCommand struct {
	Name string
	// Check
	Criterion string
	Verdict   string
	Evidence  string
	// Implement, return and ship: the owner's free text.
	Guidance string
	// Merge: optional; when given they must match the recorded pull request.
	PR   int
	Head string
	// Close: optional; when given they must match the issues to close.
	Issues []int
}

var (
	validateCriterionPattern = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.-]{0,63}:)?[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	validateHeadPattern      = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	// validateRevisionPattern is a report revision from an older report. It is
	// accepted in front of the arguments and ignored.
	validateRevisionPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)
	validateIssueNumber     = regexp.MustCompile(`^[0-9]{1,9}$`)
)

// ParseValidateCommand parses an owner reply:
//
//	ship
//	/validate-ship [-- note]
//	/validate-implement [text]
//	/return <text>
//	/validate-check <criterion> pass|fail [-- note]
//	/validate-push
//	/validate-merge [<pr number> <head sha>]
//	/validate-close [<issue number>...]
//
// A 12-character revision from an older report may follow the command; it is
// ignored. Text after the arguments, on the same line or below, is the
// owner's note or guidance.
func ParseValidateCommand(body string) (ValidateCommand, error) {
	body = strings.TrimSpace(commandtext.Normalize(body))
	var c ValidateCommand
	if body == "" || len(body) > validateBodyLimit || strings.ContainsRune(body, 0) {
		return c, errors.New("a Validate command is at most 64 KiB")
	}
	if IsValidateShipWord(body) {
		return ValidateCommand{Name: ValidateShipCommand}, nil
	}
	line, below, _ := strings.Cut(body, "\n")
	line = strings.TrimSpace(line)
	if len(line) > validateCommandLimit {
		return c, errors.New("a Validate command line is at most 2048 characters")
	}
	head, note, _ := strings.Cut(line+" ", " -- ")
	fields := strings.Fields(head)
	if len(fields) < 1 {
		return c, errors.New("a Validate command needs an action")
	}
	c.Name = strings.ToLower(fields[0])
	if !IsValidateControlCommand(c.Name) {
		return c, fmt.Errorf("%q is not a Validate command", fields[0])
	}
	args := fields[1:]
	if len(args) > 0 && (validateRevisionPattern.MatchString(args[0]) || strings.HasPrefix(args[0], "d-")) {
		args = args[1:]
	}
	text := func(parts ...string) string {
		var kept []string
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				kept = append(kept, p)
			}
		}
		return strings.Join(kept, "\n\n")
	}
	switch c.Name {
	case ValidateCheckCommand:
		if len(args) < 2 || !validateCriterionPattern.MatchString(args[0]) || args[1] != store.VerdictPass && args[1] != store.VerdictFail {
			return c, errors.New("use /validate-check <criterion> pass|fail [-- what you checked]")
		}
		c.Criterion, c.Verdict = args[0], args[1]
		c.Evidence = text(strings.Join(args[2:], " "), note, below)
		if c.Evidence == "" {
			c.Evidence = "checked by the owner"
		}
	case ValidateMergeCommand:
		if len(args) >= 2 {
			n, err := strconv.Atoi(args[0])
			if err != nil || n < 1 || !validateHeadPattern.MatchString(args[1]) {
				return c, errors.New("use /validate-merge, or /validate-merge <pr number> <head sha>")
			}
			c.PR, c.Head = n, args[1]
		}
	case ValidateCloseCommand:
		seen := map[int]bool{}
		for _, a := range args {
			a = strings.TrimPrefix(a, "#")
			if !validateIssueNumber.MatchString(a) {
				break
			}
			n, _ := strconv.Atoi(a)
			if n < 1 || seen[n] {
				return c, errors.New("the issues are distinct positive numbers")
			}
			seen[n] = true
			c.Issues = append(c.Issues, n)
		}
	case ValidateReturnCommand:
		if c.Guidance = text(strings.Join(args, " "), note, below); c.Guidance == "" {
			return c, errors.New("/return needs text after the command")
		}
	default:
		c.Guidance = text(strings.Join(args, " "), note, below)
	}
	return c, nil
}
