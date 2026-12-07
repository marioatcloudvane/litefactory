package turn

import (
	"strings"
	"testing"
)

func TestParseValidateCommand(t *testing.T) {
	head := strings.Repeat("a", 40)
	cases := []struct {
		body string
		want ValidateCommand
	}{
		{"ship", ValidateCommand{Name: ValidateShipCommand}},
		{"  Ship. ", ValidateCommand{Name: ValidateShipCommand}},
		{"/validate-ship", ValidateCommand{Name: ValidateShipCommand}},
		{"/validate-ship 0123456789ab -- looks good", ValidateCommand{Name: ValidateShipCommand, Guidance: "looks good"}},
		{"/validate-implement", ValidateCommand{Name: ValidateImplementCommand}},
		{"/validate-implement make the button blue\nand bigger", ValidateCommand{Name: ValidateImplementCommand, Guidance: "make the button blue\n\nand bigger"}},
		{"/return keep the old API", ValidateCommand{Name: ValidateReturnCommand, Guidance: "keep the old API"}},
		{"/validate-check AC-002 pass", ValidateCommand{Name: ValidateCheckCommand, Criterion: "AC-002", Verdict: "pass", Evidence: "checked by the owner"}},
		{"/validate-check story-001:AC-002 fail -- the link is broken", ValidateCommand{Name: ValidateCheckCommand, Criterion: "story-001:AC-002", Verdict: "fail", Evidence: "the link is broken"}},
		{"/validate-check 0123456789ab story-001:AC-002 pass -- ok", ValidateCommand{Name: ValidateCheckCommand, Criterion: "story-001:AC-002", Verdict: "pass", Evidence: "ok"}},
		{"/validate-push", ValidateCommand{Name: ValidatePushCommand}},
		{"/validate-merge", ValidateCommand{Name: ValidateMergeCommand}},
		{"/validate-merge 12 " + head, ValidateCommand{Name: ValidateMergeCommand, PR: 12, Head: head}},
		{"/validate-close", ValidateCommand{Name: ValidateCloseCommand}},
		{"/validate-close #4 5", ValidateCommand{Name: ValidateCloseCommand, Issues: []int{4, 5}}},
	}
	for _, c := range cases {
		got, err := ParseValidateCommand(c.body)
		if err != nil {
			t.Errorf("%q: %v", c.body, err)
			continue
		}
		if got.Name != c.want.Name || got.Criterion != c.want.Criterion || got.Verdict != c.want.Verdict || got.Evidence != c.want.Evidence ||
			got.Guidance != c.want.Guidance || got.PR != c.want.PR || got.Head != c.want.Head || len(got.Issues) != len(c.want.Issues) {
			t.Errorf("%q: got %+v want %+v", c.body, got, c.want)
		}
	}
	for _, bad := range []string{"", "shipping it", "/validate-check AC-001", "/validate-check AC-001 maybe", "/return", "/validate-merge 12 nothex", "/validate-repair x"} {
		if _, err := ParseValidateCommand(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestIsValidateShipWord(t *testing.T) {
	for body, want := range map[string]bool{"ship": true, "SHIP": true, "`ship`": true, "ship!": true, "ship it": false, "/ship": false, "": false} {
		if got := IsValidateShipWord(body); got != want {
			t.Errorf("%q: %v", body, got)
		}
	}
}
