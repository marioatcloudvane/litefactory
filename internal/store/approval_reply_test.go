package store

import "testing"

func TestIsApprovalReplyAcceptsOnlyTheFixedShipSet(t *testing.T) {
	for _, tc := range []struct {
		body, token string
		want        bool
	}{
		{"ship", "ship", true},
		{"SHIP", "ship", true},
		{" ship it! ", "ship", true},
		{"Ship  it.", "ship", true},
		{"ship?", "ship", true},
		{"ship it", "ship", true},
		{"ship please", "ship", false},
		{"don't ship", "ship", false},
		{"shipit", "ship", false},
		{"ship it now", "ship", false},
		{"ship it later", "ship", false},
		{"", "ship", false},
		{"!", "ship", false},
		{"ship", "", false},
		{"", "", false},
		{"done!", "done", true},
		{"done it", "done", false},
	} {
		if got := IsApprovalReply(tc.body, tc.token); got != tc.want {
			t.Errorf("IsApprovalReply(%q, %q) = %v, want %v", tc.body, tc.token, got, tc.want)
		}
	}
}

func TestIsApprovalReplyOwnerBatch(t *testing.T) {
	const first = "Owner comment 4503599629591311 (2026-11-17T05:58:21Z):\n"
	const second = "\n\nOwner comment 4503599629591313 (2026-11-16T21:54:01Z):\n"
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"reported", first + "ship" + second + "Ship", true},
		{"trimmed", first + "  SHIP " + second + "\tship\n", true},
		{"mixed", first + "ship" + second + "please change this", false},
		{"empty", first + "ship" + second, false},
		{"preamble", "please wait\n" + first + "ship" + second + "ship", false},
		{"trailer", first + "ship" + second + "ship\nnot yet", false},
		{"malformed", "Owner comment nope (yesterday):\nship" + second + "ship", false},
		{"single header", first + "ship", false},
		{"nonexact command", first + "ship it!" + second + "ship", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsApprovalReply(tc.body, "ship"); got != tc.want {
				t.Fatalf("approval = %v, want %v", got, tc.want)
			}
		})
	}
}
