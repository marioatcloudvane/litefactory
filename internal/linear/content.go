package linear

import (
	"encoding/json"
	"errors"
	"html"
	"regexp"
	"strconv"
	"strings"
)

// Representation versions the lossless visible factory metadata format.
const Representation = "linear-markdown/v1"
const metadataFence = "```litefactory-metadata-v1"

func managedMarker(line string) bool {
	return (strings.HasPrefix(line, "<!-- lf:") || strings.HasPrefix(line, "<!-- litefactory:")) && strings.HasSuffix(line, " -->")
}

const metadataFooter = "+++ Factory metadata"
const relocatedMetadataFence = "```litefactory-metadata-v2"

type relocatedMarker struct {
	Line  int    `json:"line"`
	Value string `json:"value"`
	CR    bool   `json:"cr,omitempty"`
}

type relocatedMetadata struct {
	Lines   int               `json:"lines"`
	Markers []relocatedMarker `json:"markers"`
}

// EncodeContent moves standalone markers into one collapsed footer. Line
// positions preserve the exact canonical body used by ownership and recovery.
func EncodeContent(body string) string {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	metadata := relocatedMetadata{Lines: len(lines)}
	fence := ""
	for index, line := range lines {
		marker := strings.TrimSuffix(line, "\r")
		if fence == "" && managedMarker(marker) {
			metadata.Markers = append(metadata.Markers, relocatedMarker{Line: index, Value: strings.TrimSuffix(strings.TrimPrefix(marker, "<!-- "), " -->"), CR: marker != line})
		} else {
			out = append(out, line)
			fence = nextContentFence(fence, line)
		}
	}
	if len(metadata.Markers) == 0 {
		return body
	}
	// This struct contains only integers, strings and booleans; Marshal cannot fail.
	encoded, _ := json.Marshal(metadata)
	return strings.Join(out, "\n") + "\n\n" + metadataFooter + "\n" + relocatedMetadataFence + "\n" + string(encoded) + "\n```\n+++"
}

// decodeRelocatedMetadata accepts only our footer, never an ordinary collapsible
// section. Counts and ordered positions reject truncation and ambiguous layouts.
func decodeRelocatedMetadata(lines []string, index int) (string, error) {
	invalid := errors.New("linear: invalid relocated provider metadata representation")
	start, end := index-1, index+3
	// Linear may add blank lines around fenced code in a collapsible section
	// and a final newline. These belong to the envelope, not canonical prose.
	if start >= 0 && strings.TrimSuffix(lines[start], "\r") == "" {
		start--
	}
	if end < len(lines) && strings.TrimSuffix(lines[end], "\r") == "" {
		end++
	}
	last := len(lines) - 1
	if last >= 0 && strings.TrimSuffix(lines[last], "\r") == "" {
		last--
	}
	if start < 2 || end != last || index+2 >= len(lines) || strings.TrimSuffix(lines[start], "\r") != metadataFooter ||
		strings.TrimSuffix(lines[start-1], "\r") != "" || strings.TrimSuffix(lines[index+2], "\r") != "```" || strings.TrimSuffix(lines[end], "\r") != "+++" {
		return "", invalid
	}
	var metadata relocatedMetadata
	payload := strings.TrimSuffix(lines[index+1], "\r")
	if err := json.Unmarshal([]byte(payload), &metadata); err != nil {
		return "", invalid
	}
	canonical, _ := json.Marshal(metadata)
	if string(canonical) != payload || len(metadata.Markers) == 0 {
		return "", invalid
	}
	prose := lines[:start-1]
	// An empty visible body has no lines, unlike a retained empty canonical line.
	if metadata.Lines == len(metadata.Markers) && len(prose) == 1 && prose[0] == "" {
		prose = nil
	}
	previous := -1
	for _, marker := range metadata.Markers {
		if marker.Line <= previous || marker.Line >= metadata.Lines || strings.ContainsAny(marker.Value, "\r\n") || !managedMarker("<!-- "+marker.Value+" -->") {
			return "", invalid
		}
		previous = marker.Line
	}
	if metadata.Lines != len(prose)+len(metadata.Markers) {
		// Linear normalizes Markdown (it drops blank lines, for example), so the
		// recorded line positions no longer fit. Factory markers only lead or
		// trail a body: restore the leading run in front and the rest after the
		// prose. Content comparison is Linear-equivalence, not byte equality.
		return relocateNormalized(prose, metadata.Markers), nil
	}
	out := make([]string, 0, metadata.Lines)
	m, p := 0, 0
	for line := 0; line < metadata.Lines; line++ {
		if m < len(metadata.Markers) && metadata.Markers[m].Line == line {
			marker := metadata.Markers[m]
			value := "<!-- " + marker.Value + " -->"
			if marker.CR {
				value += "\r"
			}
			out = append(out, value)
			m++
		} else {
			out = append(out, prose[p])
			p++
		}
	}
	return strings.Join(out, "\n"), nil
}

func relocateNormalized(prose []string, markers []relocatedMarker) string {
	render := func(m relocatedMarker) string {
		value := "<!-- " + m.Value + " -->"
		if m.CR {
			value += "\r"
		}
		return value
	}
	out := make([]string, 0, len(prose)+len(markers))
	leading := 0
	for leading < len(markers) && markers[leading].Line == leading {
		out = append(out, render(markers[leading]))
		leading++
	}
	out = append(out, prose...)
	for _, m := range markers[leading:] {
		out = append(out, render(m))
	}
	return strings.Join(out, "\n")
}

// DecodeContent reverses only the exact versioned metadata form. Arbitrary prose,
// spacing and owner edits remain byte-for-byte; malformed factory fences fail.
func DecodeContent(body string) (string, error) {
	lines := strings.Split(body, "\n")
	f := ""
	legacy := false
	for index, line := range lines {
		if f == "" && strings.TrimSuffix(line, "\r") == relocatedMetadataFence {
			if legacy {
				return "", errors.New("linear: mixed provider metadata representations")
			}
			return decodeRelocatedMetadata(lines, index)
		}
		if f == "" && strings.TrimSuffix(line, "\r") == metadataFence {
			legacy = true
		}
		f = nextContentFence(f, line)
	}
	out := make([]string, 0, len(lines))
	fence := ""
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		if fence != "" || strings.TrimSuffix(line, "\r") != metadataFence {
			out = append(out, line)
			fence = nextContentFence(fence, line)
			continue
		}
		if index+2 >= len(lines) || strings.TrimSuffix(lines[index+2], "\r") != "```" {
			return "", errors.New("linear: incomplete provider metadata representation")
		}
		marker := "<!-- " + strings.TrimSuffix(lines[index+1], "\r") + " -->"
		if !managedMarker(marker) {
			return "", errors.New("linear: invalid provider metadata representation")
		}
		cr := strings.TrimPrefix(lines[index+2], "```")
		out = append(out, marker+cr)
		index += 2
	}
	return strings.Join(out, "\n"), nil
}

func nextContentFence(current, line string) string {
	trimmed := strings.TrimSpace(line)
	if current != "" {
		if strings.HasPrefix(trimmed, current) && strings.Trim(trimmed, string(current[0])) == "" {
			return ""
		}
		return current
	}
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		index := 0
		for index < len(trimmed) && trimmed[index] == trimmed[0] {
			index++
		}
		return trimmed[:index]
	}
	return ""
}

// ContentEquivalent accepts only bounded, understood Markdown presentation
// changes. Metadata stays exact; raw provider content still owns the revision.
func ContentEquivalent(expected, observed string) bool {
	if expected == observed {
		return true
	}
	if len(expected) > 1<<20 || len(observed) > 1<<20 {
		return false
	}
	return comparableContent(expected) == comparableContent(observed)
}

// withoutProseBlankLines normalizes blank-line layout outside fences the way
// Linear stores it: runs of blank lines collapse to one, leading and trailing
// blank lines go, and blank lines next to factory markers go (relocated markers
// lose their surroundings). A single blank line between prose stays, since it
// separates paragraphs. Blank lines between list items go: Linear
// stores lists tight.
func withoutProseBlankLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	fence := ""
	blank := false
	for _, line := range lines {
		next := nextContentFence(fence, line)
		if fence == "" && next == "" && strings.TrimSpace(line) == "" {
			blank = true
			fence = next
			continue
		}
		_, listed := contentListItem(line)
		previousListed := false
		if len(out) > 0 {
			_, previousListed = contentListItem(out[len(out)-1])
		}
		// Linear stores lists tight: a blank line between two list items is
		// dropped (seen on MAR-12's technical draft, 2026-10-14).
		if blank && len(out) > 0 && !managedMarker(out[len(out)-1]) && !managedMarker(line) && (!listed || !previousListed) {
			out = append(out, "")
		}
		blank = false
		out = append(out, line)
		fence = next
	}
	return out
}

// contentLinkDestination is an http(s) link destination in angle brackets,
// the form the story renderer writes and Linear stores; its "<" opens no HTML.
var contentLinkDestination = regexp.MustCompile(`\]\(<https?://[^\s<>]*>\)`)

var contentTableRule = regexp.MustCompile(`^:?-{2,}:?$`)

func comparableContent(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(body, "\n")
	// Unknown HTML and inline code can span lines. Do not interpret their
	// whitespace or escapes with the plain-prose rules below.
	story := managedStoryDocument(lines)
	fence := ""
	for i, line := range lines {
		next := nextContentFence(fence, line)
		// The story renderer writes a line break inside a field as <br>;
		// in a story line it is compared as one token, not as unknown HTML.
		if story && fence == "" && next == "" && !managedMarker(line) {
			line = storyLineBreak.ReplaceAllString(line, "<br>")
			// Linear stores table-cell breaks as numeric newlines (#1540).
			// Keep them in the row; decoding to LF would split the table.
			if strings.HasPrefix(line, "|") {
				line = strings.ReplaceAll(line, "&#10;", "<br>")
			}
			lines[i] = line
		}
		probe := contentLinkDestination.ReplaceAllString(line, "]()")
		if story {
			// An escaped or referenced backtick or '<' is a literal
			// character, Linear's stored form of the renderer's entity
			// (#1576), not inline code or HTML.
			probe = strings.ReplaceAll(storyText(probe), "<br>", "")
		}
		// A table row is one line, so inline code or HTML inside its cells
		// cannot span lines; its cells keep those characters untouched.
		if fence == "" && next == "" && !managedMarker(line) && !strings.HasPrefix(line, "|") &&
			(strings.ContainsAny(probe, "`<") || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")) {
			return body
		}
		// Classify scaffold headings after the already-supported single-space
		// normalization, while retaining hard breaks, metadata and code bytes.
		if fence == "" && next == "" && !managedMarker(line) && strings.HasSuffix(line, " ") && !strings.HasSuffix(line, "  ") && !strings.HasSuffix(line, "\\ ") {
			lines[i] = strings.TrimSuffix(line, " ")
		}
		fence = next
	}
	lines, scaffold := comparableScaffoldSpacing(lines)
	if !uniformContentLists(lines) {
		return body
	}
	fence = ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		next := nextContentFence(fence, line)
		if fence != "" || next != "" || managedMarker(line) {
			fence = next
			continue
		}
		// Like the owned Plan scaffold parser, accept only explicit outer pipes
		// and fixed column counts. Preserve alignment and reject ambiguous cells.
		if i+1 < len(lines) {
			header, ok := contentTableCells(line)
			rules, ruleOK := contentTableCells(lines[i+1])
			if ok && ruleOK && len(header) == len(rules) {
				valid := true
				for _, rule := range rules {
					valid = valid && contentTableRule.MatchString(rule)
				}
				if valid {
					end := i + 2
					rows := [][]string{header, rules}
					for end < len(lines) && strings.HasPrefix(lines[end], "|") {
						cells, cellOK := contentTableCells(lines[end])
						if !cellOK || len(cells) != len(header) {
							valid = false
							break
						}
						rows = append(rows, cells)
						end++
					}
					if valid {
						for j, rule := range rules {
							rules[j] = "---"
							if strings.HasPrefix(rule, ":") {
								rules[j] = ":" + rules[j]
							}
							if strings.HasSuffix(rule, ":") {
								rules[j] += ":"
							}
						}
						// Story rows are reduced to their text in one pass below.
						for j, cells := range rows {
							lines[i+j] = "|" + strings.Join(cells, "|") + "|"
						}
						i = end - 1
						continue
					}
				}
			}
		}
		if !scaffold {
			line = redundantContentEscapes(line)
		}
		// The story renderer encodes punctuation as character references and
		// Linear stores the decoded characters in every line shape, so a story
		// line is compared decoded in full.
		// Linear also escapes those literal inline markers on prose and list
		// lines, as it does in table cells.
		// Linear may also escape any punctuation, store entities by name and
		// turn quotes typographic (#1576): story lines compare as their text.
		if story && !strings.HasPrefix(line, "|") {
			line = storyText(line)
		}
		line = comparableEmphasisLine(line)
		if depth, ok := contentListItem(line); ok {
			line = line[:depth] + "-" + line[depth+1:]
			// Linear stores a checked item as [X]; our tick writes [x].
			if strings.HasPrefix(line[depth+2:], "[X] ") {
				line = line[:depth+2] + "[x]" + line[depth+5:]
			}
		}
		lines[i] = line
	}
	if story {
		fence = ""
		for i, line := range lines {
			next := nextContentFence(fence, line)
			if fence == "" && next == "" && strings.HasPrefix(line, "|") {
				lines[i] = storyTableRowText(line)
			}
			fence = next
		}
	}
	return strings.Join(withoutProseBlankLines(lines), "\n")
}

// contentEmphasisLine is a paragraph that is one plain emphasized span,
// written _text_ or *text*, with no further emphasis, escapes or code inside.
var contentEmphasisLine = regexp.MustCompile(`^([_*])([^\s_*\\]|[^\s_*\\][^_*\\]*[^\s_*\\])([_*])$`)

// comparableEmphasisLine writes a whole-line emphasis span in one form. Linear
// stores _text_ as *text* (the "First draft in progress" line of every Plan
// story shell, #1298); both delimiters render the same italic. Only a line that
// is a single plain span is touched, so mixed or nested emphasis stays exact.
func comparableEmphasisLine(line string) string {
	m := contentEmphasisLine.FindStringSubmatch(line)
	if m == nil || m[1] != m[3] {
		return line
	}
	return "*" + m[2] + "*"
}

func contentTableCells(line string) ([]string, bool) {
	// Linear escapes a literal underscore as \_ ; it is the same character.
	line = strings.ReplaceAll(strings.TrimRight(line, " "), `\_`, "_")
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") || len(line) < 2 || strings.ContainsAny(line, "\\`") {
		return nil, false
	}
	cells := strings.Split(line[1:len(line)-1], "|")
	for i := range cells {
		cells[i] = strings.Trim(cells[i], " \t")
	}
	return cells, true
}

// Only punctuation that cannot introduce inline structure here is unescaped.
// Paired backslashes, links, code and block-leading punctuation stay literal.
func redundantContentEscapes(line string) string {
	if strings.ContainsAny(line, "[]:@") || (strings.Contains(line, "www.") || strings.Contains(line, `www\.`)) {
		return line
	}
	var out strings.Builder
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) {
			next := line[i+1]
			if i > 0 && strings.ContainsRune("!.,?", rune(next)) && ((line[i-1] >= 'a' && line[i-1] <= 'z') || (line[i-1] >= 'A' && line[i-1] <= 'Z')) {
				out.WriteByte(next)
			} else {
				out.WriteByte(line[i])
				out.WriteByte(next)
			}
			i++
		} else {
			out.WriteByte(line[i])
		}
	}
	return out.String()
}

// Recognize only unambiguous unordered items. Indentation is never rewritten.
func contentListItem(line string) (int, bool) {
	depth := len(line) - len(strings.TrimLeft(line, " "))
	if depth > 3 || len(line) < depth+3 || !strings.ContainsRune("-*+", rune(line[depth])) || line[depth+1] != ' ' || line[depth+2] == ' ' {
		return 0, false
	}
	if strings.Trim(line[depth:], " -*+") == "" {
		return 0, false
	}
	return depth, true
}

// Switching marker within a run can split Markdown lists; keep that grouping
// significant rather than flattening all bullet punctuation indiscriminately.
func uniformContentLists(lines []string) bool {
	markers := map[int]byte{}
	fence := ""
	for _, line := range lines {
		next := nextContentFence(fence, line)
		if fence != "" || next != "" {
			fence = next
			clear(markers)
			continue
		}
		if line == "" {
			continue
		}
		depth, ok := contentListItem(line)
		if !ok {
			clear(markers)
			continue
		}
		if prior, exists := markers[depth]; exists && prior != line[depth] {
			return false
		}
		for d := range markers {
			if d > depth {
				delete(markers, d)
			}
		}
		markers[depth] = line[depth]
	}
	return true
}

var scaffoldStoryMarker = regexp.MustCompile(`^<!-- lf:plan-story parent=[0-9]+ key=[a-zA-Z0-9_-]+ -->$`)
var scaffoldRequestMarker = regexp.MustCompile(`^<!-- lf:plan-request digest=[0-9a-f]{64} -->$`)

// Only the full factory scaffold permits the observed block spacing changes.
// Unknown Markdown keeps its paragraph and loose-list boundaries untouched.
func comparableScaffoldSpacing(lines []string) ([]string, bool) {
	if len(lines) < 8 || !scaffoldStoryMarker.MatchString(lines[0]) {
		return lines, false
	}
	request := 1
	if lines[request] == "" {
		request++
	}
	if !scaffoldRequestMarker.MatchString(lines[request]) {
		return lines, false
	}
	start := request + 1
	if lines[start] == "" {
		start++
	}
	if lines[start] != "# Userstory" {
		return lines, false
	}
	end := len(lines) - 1
	if lines[end] == "" {
		end--
	}
	payload := strings.TrimSuffix(strings.TrimPrefix(lines[end], "<!-- lf:plan-content v=1 data="), " -->")
	if !strings.HasPrefix(lines[end], "<!-- lf:plan-content v=1 data=") || !strings.HasSuffix(lines[end], " -->") || !json.Valid([]byte(payload)) {
		return lines, false
	}
	headings := []string{"# Userstory", "## What this story solves", "## Scope", "# Task", "# Acceptance Criterias", "# Architecture"} //nolint:misspell // Exact heading emitted by the existing story renderer.
	positions := make([]int, 0, len(headings))
	for i := start; i < end; i++ {
		if strings.HasPrefix(lines[i], "#") {
			if len(positions) >= len(headings) || lines[i] != headings[len(positions)] {
				return lines, false
			}
			positions = append(positions, i)
		}
	}
	if len(positions) != len(headings) {
		return lines, false
	}
	// Notes in the initial scaffold are single plain items. Never collapse
	// paragraph boundaries for multiline, nested or inline-structured items.
	simpleNote := func(line string) bool {
		depth, ok := contentListItem(line)
		return ok && depth == 0 && !strings.ContainsAny(line[2:], "*_`[]<>\\") && !strings.HasSuffix(line, "  ")
	}
	out := []string{lines[0], lines[request], lines[start]}
	for i := start + 1; i <= end; i++ {
		if lines[i] == "" {
			j := i
			for j < end && lines[j] == "" {
				j++
			}
			count := j - i
			if count <= 2 && (strings.HasPrefix(lines[j], "#") || j == end) {
				out = append(out, "")
				i = j - 1
				continue
			}
			if count == 1 && i > start+1 && i < positions[1] && simpleNote(lines[i-1]) && simpleNote(lines[j]) {
				continue
			}
		}
		out = append(out, lines[i])
	}
	if end < len(lines)-1 {
		out = append(out, "")
	}
	return out, true
}

// managedStoryDocument reports a factory Plan story body (story and request
// markers first), the only content whose punctuation entities are decoded.
func managedStoryDocument(lines []string) bool {
	if len(lines) < 2 || !scaffoldStoryMarker.MatchString(lines[0]) {
		return false
	}
	request := 1
	if lines[request] == "" && len(lines) > 2 {
		request++
	}
	return scaffoldRequestMarker.MatchString(lines[request])
}

// storyLineBreak is the renderer's <br> in the forms Linear may store it:
// as written, with a self-closing slash, or escaped as literal text (#1521).
var storyLineBreak = regexp.MustCompile(`\\?<br ?/?\\?>|&lt;br ?/?&gt;`)

var punctuationEntity = regexp.MustCompile(`&#([0-9]{2,3});`)

// decodeEntities turns the renderer's decimal entities for ASCII punctuation
// (&#46; &#123; …) back into the characters Linear stores. Hex and named
// references, letters, digits and anything outside ASCII punctuation stay
// encoded.
func decodeEntities(s string) string {
	return punctuationEntity.ReplaceAllStringFunc(s, func(entity string) string {
		n, err := strconv.ParseUint(entity[2:len(entity)-1], 10, 7)
		if err != nil {
			return entity
		}
		c := rune(n)
		if c > ' ' && c < 127 && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return string(c)
		}
		return entity
	})
}

// storyText reduces a factory story line to its text, the canonical form
// both sides are compared in. The renderer writes punctuation as entities;
// Linear stores it as characters, Markdown-escaped or not, as named or
// numeric references, and may turn quotes typographic (#1576). A literal
// character (escaped or referenced) compares equal to the plain one, except
// that a literal '<' or backtick stays encoded: raw, those start HTML or code,
// which renders differently. A referenced line break stays a reference,
// distinct from <br>. Words, digits and line order stay exact.
func storyText(line string) string {
	var b strings.Builder
	literal := func(r rune) {
		switch r {
		case '<':
			b.WriteString("&lt;")
		case '`':
			b.WriteString("&#96;")
		case '\n':
			b.WriteString("&#10;")
		case '\r':
			b.WriteString("&#13;")
		default:
			b.WriteRune(r)
		}
	}
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) && strings.IndexByte(asciiPunctuation, line[i+1]) >= 0 {
			i++
			literal(rune(line[i]))
			continue
		}
		if line[i] == '&' {
			if end := strings.IndexByte(line[i:min(len(line), i+34)], ';'); end > 0 {
				if decoded := html.UnescapeString(line[i : i+end+1]); decoded != line[i:i+end+1] {
					for _, r := range decoded {
						literal(r)
					}
					i += end
					continue
				}
			}
		}
		b.WriteByte(line[i])
	}
	return storyTypography.Replace(b.String())
}

const asciiPunctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

var storyTypography = strings.NewReplacer("\u00a0", " ", "\u201c", `"`, "\u201d", `"`, "\u201e", `"`, "\u2018", "'", "\u2019", "'", "\u201a", "'")

// storyTableRowText compares a factory story table row by its text. Linear
// stores an escaped cell pipe (\| or &#124;) as a bare "|", which changes the
// cell count, so rows are reduced to their cell texts in order, with rule cells
// canonical and each line reduced to its text by storyText.
func storyTableRowText(line string) string {
	// A row is one line, so a cell backtick cannot open code across lines;
	// Linear escapes the renderer's bare ones (\`), so both compare equal.
	line = strings.ReplaceAll(storyText(line), "&#96;", "`")
	var cells []string
	for _, cell := range strings.Split(line, "|") {
		cell = strings.Join(strings.Fields(cell), " ")
		if cell == "" {
			continue
		}
		if contentTableRule.MatchString(cell) {
			cell = "---"
		}
		cells = append(cells, cell)
	}
	return "|" + strings.Join(cells, " ") + "|"
}
