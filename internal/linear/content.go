package linear

import (
	"encoding/json"
	"errors"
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
		// prose.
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
