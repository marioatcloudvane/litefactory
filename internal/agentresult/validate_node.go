package agentresult

// ValidateResponseDone is the response of a reviewer that finished its assessment.
const ValidateResponseDone = "done"

// DecodeValidateNode reads back the retained node of the Validate reviewer. The
// application result was judged once, when the agent submitted it; this reads
// the envelope only. A reviewer answers done with a completed result, or blocked
// with an unfinished one.
func DecodeValidateNode(data []byte, ctx Context) (ResearchNode, Diagnostics) {
	d := newDiagnostics()
	if len(data) > MaxResearchNodeBytes {
		add(&d, "$", "limit", "node JSON at most 1 MiB", "oversized", "Reduce the node output.")
		d.Complete = false
		d.UncheckedPaths = append(d.UncheckedPaths, "$")
		finish(&d)
		return ResearchNode{}, d
	}
	var node ResearchNode
	d = Decode(data, &node)
	if !d.Valid {
		return ResearchNode{}, d
	}
	if node.Version != 1 {
		add(&d, "$.version", "version", "1", "unsupported version", "Use node schema version 1.")
	}
	if ctx.Mode != "validate" {
		add(&d, "$", "scope", "Validate invocation", "different mode", "Use the factory-selected Validate mode.")
	}
	want := ValidateResponseDone
	if node.Result.Outcome != "completed" {
		want = "blocked"
	}
	if node.Response != want {
		add(&d, "$.response", "consistency", "done for a completed assessment, blocked otherwise", "inconsistent result", "A reviewer answers done with a completed result.")
	}
	finish(&d)
	if !d.Valid {
		return ResearchNode{}, d
	}
	return node, d
}
