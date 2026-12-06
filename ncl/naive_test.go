package ncl

import (
	"strings"
)

// naiveEditor is the deliberately dumb reference implementation required by
// the spec: it never builds a CST. It cuts the file into physical lines and
// performs every edit by locating the target line with simple textual scans,
// then splicing whole lines. The fancy CST editor must produce exactly the
// same "untouched lines" set as this code.
//
// It supports only the subset of operations the property tests need and only
// single-line scalar values; that is enough to cross-check line ownership.
type naiveEditor struct {
	lines []RawLine
}

func newNaive(src string) *naiveEditor {
	return &naiveEditor{lines: SplitLines(src)}
}

func (n *naiveEditor) render() string { return JoinLines(n.lines) }

// indentOf returns the leading whitespace of physical line i.
func (n *naiveEditor) indentOf(i int) string {
	return leadingSpaces(n.lines[i].Content)
}

// findEntryLine scans for an entry "key:" at exactly indent, restricted to
// the [lo,hi) physical range so sibling keys inside nested blocks (which can
// share a name) cannot be matched from an outer level.
func (n *naiveEditor) findEntryLineIn(key, indent string, lo, hi int) int {
	for i := lo; i < hi; i++ {
		l := n.lines[i]
		if leadingSpaces(l.Content) != indent {
			continue
		}
		rest := l.Content[len(indent):]
		at := findSeparator(rest)
		if at < 0 {
			continue
		}
		if strings.TrimSpace(rest[:at]) == key {
			return i
		}
	}
	return -1
}

func (n *naiveEditor) findEntryLine(key, indent string) int {
	return n.findEntryLineIn(key, indent, 0, len(n.lines))
}

// blockRange returns the [lo,hi) lines strictly nested under the entry at
// parentLine (indent is that entry's own indentation).
func (n *naiveEditor) blockRange(parentLine int, indent string) (int, int) {
	lo, hi := parentLine+1, len(n.lines)
	for i := lo; i < len(n.lines); i++ {
		if isBlankLine(n.lines[i].Content) {
			continue
		}
		if len(leadingSpaces(n.lines[i].Content)) <= len(indent) {
			hi = i
			break
		}
	}
	return lo, hi
}

// setScalar replaces only the byte interval of the value token on the entry's
// key line, mirroring the CST editor's single-line behavior, then re-parses
// nothing: it re-scans from scratch on the next operation.
func (n *naiveEditor) setScalar(path string, value string) error {
	segs, err := ParsePath(path)
	if err != nil {
		return err
	}
	indent := ""
	line := -1
	lo, hi := 0, len(n.lines)
	for si, seg := range segs {
		if seg.IsIdx {
			return errNaiveUnsupported
		}
		line = n.findEntryLineIn(seg.Key, indent, lo, hi)
		if line < 0 {
			return errNaiveMissing
		}
		if si < len(segs)-1 {
			indent = n.childIndent(line, indent)
			lo, hi = n.blockRange(line, leadingSpaces(n.lines[line].Content))
		}
	}
	l := n.lines[line]
	rest := l.Content[len(indent):]
	at := findSeparator(rest)
	after := rest[at+1:]
	firstNS := 0
	for firstNS < len(after) && (after[firstNS] == ' ' || after[firstNS] == '\t') {
		firstNS++
	}
	valCol := len(indent) + at + 1 + firstNS
	cAt := commentStart(after, firstNS)
	endCol := len(l.Content)
	if cAt >= 0 {
		endCol = len(indent) + at + 1 + cAt
		// trim trailing spaces before comment out of the value span
		for endCol > valCol && (l.Content[endCol-1] == ' ' || l.Content[endCol-1] == '\t') {
			endCol--
		}
	}
	encoded := renderDouble(value)
	if valCol < len(l.Content) && l.Content[valCol] == '\'' {
		encoded = "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	n.lines[line].Content = l.Content[:valCol] + encoded + l.Content[endCol:]
	return nil
}

// childIndentInRange returns the shallowest indent strictly deeper than
// parentIndent within the [lo,hi) physical range.
func (n *naiveEditor) childIndentInRange(parentIndent string, lo, hi int) string {
	best := ""
	for i := lo; i < hi; i++ {
		if isBlankLine(n.lines[i].Content) {
			continue
		}
		ind := leadingSpaces(n.lines[i].Content)
		if len(ind) <= len(parentIndent) {
			continue
		}
		if best == "" || len(ind) < len(best) {
			best = ind
		}
	}
	if best != "" {
		return best
	}
	return parentIndent + "  "
}

// childIndent returns the indentation of the block nested directly under the
// entry at parentLine.
func (n *naiveEditor) childIndent(parentLine int, parentIndent string) string {
	lo, hi := n.blockRange(parentLine, parentIndent)
	return n.childIndentInRange(parentIndent, lo, hi)
}

// pathExists reports whether every segment of path resolves to an existing
// entry within its proper block range.
func (n *naiveEditor) pathExists(path string) bool {
	segs, err := ParsePath(path)
	if err != nil {
		return false
	}
	indent := ""
	lo, hi := 0, len(n.lines)
	for _, seg := range segs {
		if seg.IsIdx {
			return false
		}
		line := n.findEntryLineIn(seg.Key, indent, lo, hi)
		if line < 0 {
			return false
		}
		indent = n.childIndent(line, indent)
		lo, hi = n.blockRange(line, leadingSpaces(n.lines[line].Content))
	}
	return true
}

// deleteEntry removes the entry's own physical lines (and trailing comment is
// on the same line so it goes automatically). Leading comments are handled per
// policy; blanks are never removed.
func (n *naiveEditor) deleteEntry(path string, policy CommentPolicy) error {
	segs, err := ParsePath(path)
	if err != nil {
		return err
	}
	indent := ""
	line := -1
	lo, hi := 0, len(n.lines)
	for si, seg := range segs {
		if seg.IsIdx {
			return errNaiveUnsupported
		}
		line = n.findEntryLineIn(seg.Key, indent, lo, hi)
		if line < 0 {
			return errNaiveMissing
		}
		if si < len(segs)-1 {
			indent = n.childIndent(line, indent)
			lo, hi = n.blockRange(line, leadingSpaces(n.lines[line].Content))
		}
	}
	// Limit the owned span to the enclosing block's end so same-indent
	// siblings can never be swallowed by a deep target entry.
	_, spanEnd := n.nodeLineSpan(line, indent)
	if spanEnd > hi {
		spanEnd = hi
	}
	start, end := line, spanEnd
	if policy == TakeLeadingComments {
		for k := start - 1; k >= 0; k-- {
			c := n.lines[k].Content
			if isBlankLine(c) {
				break
			}
			ind := leadingSpaces(c)
			if ind == indent && commentMarkerAt(c[len(ind):], 0) {
				start = k
				continue
			}
			break
		}
	}
	n.lines = splice(n.lines, start, end, nil)
	return nil
}

// nodeLineSpan returns [lineNo,end) for the data node at lineNo: the entry
// line plus every subsequent line indented strictly deeper than it. A run of
// blank lines is skipped while a deeper line still follows; the blank run
// itself stays outside the span (blanks are block trivia, never node-owned).
func (n *naiveEditor) nodeLineSpan(lineNo int, indent string) (int, int) {
	end := lineNo + 1
	for end < len(n.lines) {
		if isBlankLine(n.lines[end].Content) {
			k := end
			for k < len(n.lines) && isBlankLine(n.lines[k].Content) {
				k++
			}
			if k >= len(n.lines) || len(leadingSpaces(n.lines[k].Content)) <= len(indent) {
				break
			}
			end = k
			continue
		}
		if len(leadingSpaces(n.lines[end].Content)) <= len(indent) {
			break
		}
		end++
	}
	return lineNo, end
}

// listInsert appends a scalar bullet line at the end of the list block,
// matching its bullet indentation and EOL style.
func (n *naiveEditor) listInsert(path string, value string) error {
	segs, err := ParsePath(path)
	if err != nil {
		return err
	}
	indent := ""
	parentLine := -1
	for _, seg := range segs {
		if seg.IsIdx {
			return errNaiveUnsupported
		}
		parentLine = n.findEntryLine(seg.Key, indent)
		if parentLine < 0 {
			return errNaiveMissing
		}
		indent = n.childIndent(parentLine, indent)
	}
	// Find end of list block: lines at indent starting with "-".
	pos := parentLine + 1
	for pos < len(n.lines) {
		c := n.lines[pos].Content
		if isBlankLine(c) {
			pos++
			continue
		}
		ind := leadingSpaces(c)
		if ind == indent && strings.HasPrefix(c[len(ind):], "-") {
			pos++
			continue
		}
		break
	}
	eol := EOLLF
	if pos > 0 && n.lines[pos-1].EOL != EOLNone {
		eol = n.lines[pos-1].EOL
	}
	n.lines = splice(n.lines, pos, pos, []RawLine{{
		Content: indent + "- " + value,
		EOL:     eol,
	}})
	return nil
}

var (
	errNaiveUnsupported = &naiveErr{"naive: unsupported operation"}
	errNaiveMissing     = &naiveErr{"naive: path not found"}
)

type naiveErr struct{ msg string }

func (e *naiveErr) Error() string { return e.msg }
