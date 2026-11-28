package turn

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/cloudvane/litefactory/internal/config"
)

// JudgeCommandOptions carries bounded owner intent, never shell instructions.
type JudgeCommandOptions struct {
	Target string `json:"target,omitempty"`
	Focus  string `json:"focus,omitempty"`
	config.JudgeOptions
}

// ParseJudgeOptions accepts quoted values without expansion or execution.
func ParseJudgeOptions(text string) (JudgeCommandOptions, error) {
	var out JudgeCommandOptions
	if len(text) > 16384 {
		return out, errors.New("judge settings exceed 16384 bytes")
	}
	// Only setting values interpret wrapping quotes. Free text stays literal.
	runes := []rune(text)
	seen := map[string]bool{}
	var free []string
	freeStart := -1
	for i := 0; i < len(runes); {
		if unicode.IsSpace(runes[i]) {
			i++
			continue
		}
		start := i
		for i < len(runes) && !unicode.IsSpace(runes[i]) && runes[i] != '=' {
			i++
		}
		name := string(runes[start:i])
		if !strings.HasPrefix(name, "--") {
			if freeStart < 0 {
				freeStart = start
			}
			for i < len(runes) && !unicode.IsSpace(runes[i]) {
				i++
			}
			continue
		}
		if freeStart >= 0 {
			free = append(free, strings.TrimSpace(string(runes[freeStart:start])))
			freeStart = -1
		}
		switch name {
		case "--target", "--agent", "--model", "--thinking", "--focus":
		default:
			return out, fmt.Errorf("unknown judge setting %q", name)
		}
		if seen[name] {
			return out, fmt.Errorf("duplicate judge setting %s", name)
		}
		seen[name] = true
		equal := i < len(runes) && runes[i] == '='
		if equal {
			i++
		} else {
			for i < len(runes) && unicode.IsSpace(runes[i]) {
				i++
			}
			if i == len(runes) || strings.HasPrefix(string(runes[i:]), "--") {
				return out, fmt.Errorf("judge setting %s requires a value", name)
			}
		}
		value, end := judgeSettingValue(runes, i)
		i = end
		if strings.TrimSpace(value) == "" {
			return out, fmt.Errorf("judge setting %s requires a value", name)
		}
		switch name {
		case "--target":
			out.Target = value
		case "--agent":
			out.Agent = value
		case "--model":
			out.Model = value
		case "--thinking":
			out.Thinking = config.Thinking(value)
		case "--focus":
			out.Focus = value
		}
	}
	if freeStart >= 0 {
		free = append(free, strings.TrimSpace(string(runes[freeStart:])))
	}
	if len(free) > 0 {
		if seen["--focus"] {
			return out, errors.New("duplicate judge focus: give free text or --focus, not both")
		}
		out.Focus = strings.Join(free, " ")
	}
	if out.Agent != "" && out.Agent != "claude" && out.Agent != "codex" && out.Agent != "other" {
		return out, errors.New("judge agent must be claude, codex or other")
	}
	return out, nil
}

// judgeSettingValue removes wrapping quotes only when a matching quote ends
// the value. Unmatched quotes and apostrophes within a value remain literal.
func judgeSettingValue(text []rune, start int) (string, int) {
	if start < len(text) && (text[start] == '\'' || text[start] == '"') {
		for i := start + 1; i < len(text); i++ {
			if text[i] == text[start] && (i+1 == len(text) || unicode.IsSpace(text[i+1])) {
				return string(text[start+1 : i]), i + 1
			}
		}
	}
	end := start
	for end < len(text) && !unicode.IsSpace(text[end]) {
		end++
	}
	return string(text[start:end]), end
}
