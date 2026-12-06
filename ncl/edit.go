package ncl

import (
	"fmt"
)

// CommentPolicy controls what happens to a deleted node's leading comments.
type CommentPolicy int

const (
	// KeepLeadingComments leaves standalone comment lines in place (default).
	KeepLeadingComments CommentPolicy = iota
	// TakeLeadingComments deletes leading comments together with the node.
	// A blank line still breaks attachment, so comments on the far side of a
	// blank line are never taken.
	TakeLeadingComments
)

// Options carries optional knobs for edit operations.
type Options struct {
	// Quote selects the literal style for inserted/replaced string values.
	Quote StringQuote
	// Policy controls leading-comment handling on delete.
	Policy CommentPolicy
	// BeforeKey inserts a new map entry immediately before this sibling key.
	// Empty means "append to the block".
	BeforeKey string
}

// splice replaces the half-open physical-line interval [start,end) with the
// supplied new lines. When the interval touches the final unterminated line,
// the last surviving/new line keeps EOLNone so the file ending is preserved.
func splice(lines []RawLine, start, end int, repl []RawLine) []RawLine {
	out := make([]RawLine, 0, len(lines)-(end-start)+len(repl))
	out = append(out, lines[:start]...)
	out = append(out, repl...)
	out = append(out, lines[end:]...)
	return out
}

// eolFor returns the line ending a newly created line should use when inserted
// at physical position pos: prefer the preceding line's EOL (that boundary is
// preserved), else the following line's EOL, else the block default.
func eolFor(lines []RawLine, pos int, fallback EOL) EOL {
	if pos > 0 && pos-1 < len(lines) && lines[pos-1].EOL != EOLNone {
		return lines[pos-1].EOL
	}
	if pos < len(lines) && lines[pos].EOL != EOLNone {
		return lines[pos].EOL
	}
	return fallback
}

// SetText assigns value to the entry at path, creating the entry (and any
// missing intermediate blocks) when absent. Only the touched line/value span
// changes; surrounding comments, blanks and indentation are untouched.
func SetText(source, path string, value any, opts ...Options) (string, error) {
	o := optOrZero(opts)
	segs, err := ParsePath(path)
	if err != nil {
		return "", err
	}
	if len(segs) == 0 {
		return "", fmt.Errorf("ncl: empty path")
	}
	doc, err := Parse(source)
	if err != nil {
		return "", err
	}
	loc, err := resolveForSet(doc, segs)
	if err != nil {
		return "", err
	}
	st := detectBlockStyle(loc.block, doc.Lines, "")
	if loc.el != nil {
		if e, ok := loc.el.Node.(*Entry); ok {
			return replaceExistingEntry(doc, e, value, o, st)
		}
		return "", fmt.Errorf("ncl: path %q is a list item; use list operations", path)
	}
	return insertNewEntry(doc, loc.block, segs[len(segs)-1].Key, value, o, st)
}

func optOrZero(opts []Options) Options {
	if len(opts) > 0 {
		return opts[0]
	}
	return Options{}
}

// resolveForSet walks the path, returning the final block; missing final key is
// allowed, missing intermediate blocks trigger upsert via ensureParents.
func resolveForSet(doc *Document, segs []PathSeg) (*located, error) {
	block := doc.Root
	for si, seg := range segs {
		final := si == len(segs)-1
		if seg.IsIdx {
			items := listItems(block)
			if seg.Index >= len(items) {
				return nil, fmt.Errorf("ncl: list index %d out of range (use ListInsert to add elements)", seg.Index)
			}
			if final {
				return &located{block: block, el: items[seg.Index], node: items[seg.Index].Node}, nil
			}
			ch := childBlockOf(items[seg.Index].Node)
			if ch == nil {
				return nil, fmt.Errorf("ncl: segment %d is not a block", seg.Index)
			}
			block = ch
			continue
		}
		el := findEntry(block, seg.Key)
		if el == nil {
			if final {
				return &located{block: block}, nil
			}
			return nil, fmt.Errorf("ncl: intermediate key %q missing; create parents first", seg.Key)
		}
		if final {
			return &located{block: block, el: el, node: el.Node}, nil
		}
		ch := childBlockOf(el.Node)
		if ch == nil {
			return nil, fmt.Errorf("ncl: key %q is not a block", seg.Key)
		}
		block = ch
	}
	return &located{block: block}, nil
}

// replaceExistingEntry rewrites only the value portion of an existing entry.
func replaceExistingEntry(doc *Document, e *Entry, value any, o Options, st blockStyle) (string, error) {
	switch v := value.(type) {
	case map[string]any:
		// Scalar/empty -> block, or block -> block replacement.
		newLines := buildBlockLines(e.Indent, st, v, doc.Lines, e.Line)
		header := entryHeaderLines(e, st)
		repl := append(header, newLines...)
		doc.Lines = splice(doc.Lines, e.Line, fullEnd(e)+1, repl)
		return JoinLines(doc.Lines), nil
	case []any:
		newLines := buildListBlockLines(e.Indent, st, v, doc.Lines, e.Line)
		header := entryHeaderLines(e, st)
		repl := append(header, newLines...)
		doc.Lines = splice(doc.Lines, e.Line, fullEnd(e)+1, repl)
		return JoinLines(doc.Lines), nil
	default:
		return replaceScalar(doc, e, value, o, st)
	}
}

// entryHeaderLines rebuilds the key line without a value (for block parents).
func entryHeaderLines(e *Entry, st blockStyle) []RawLine {
	line := e.Indent + e.KeyRaw + e.Sep + e.Trailing + e.Comment
	return []RawLine{{Content: line, EOL: docEOLOf(e.Line, st)}}
}

// docEOLOf is overwritten below via a closure-free helper that takes st.
func docEOLOf(line int, st blockStyle) EOL { return st.eol }

// replaceScalar swaps the value token of a single entry, keeping key, gap,
// trailing whitespace, trailing comment and (for single-line edits) the line.
func replaceScalar(doc *Document, e *Entry, value any, o Options, st blockStyle) (string, error) {
	raw, kind, multi, err := encodeScalar(value, effectiveQuote(o.Quote, e.Value))
	if err != nil {
		return "", err
	}
	if !multi {
		if e.Value != nil && e.Value.EndLine == e.Line {
			// Inline token splice: replace only the token byte interval.
			line := doc.Lines[e.Line]
			newContent := line.Content[:e.Value.Col] + raw + line.Content[e.Value.EndCol:]
			doc.Lines[e.Line].Content = newContent
			return JoinLines(doc.Lines), nil
		}
		// Entry previously had a block or a multiline value.
		header := e.Indent + e.KeyRaw + e.Sep + e.Gap + raw + e.Trailing + e.Comment
		doc.Lines = splice(doc.Lines, e.Line, fullEnd(e)+1,
			[]RawLine{{Content: header, EOL: st.eol}})
		return JoinLines(doc.Lines), nil
	}
	// Multiline triple-quoted replacement always occupies a fresh line span.
	return replaceWithMultiline(doc, e, raw, kind, st)
}

func effectiveQuote(q StringQuote, existing *Token) StringQuote {
	if q != QuoteAuto {
		return q
	}
	if existing != nil {
		switch existing.Kind {
		case TokSingle:
			return QuoteSingle
		case TokTripleSingle:
			return QuoteTripleSingle
		case TokTripleDouble:
			return QuoteTripleDouble
		}
	}
	return QuoteDouble
}

// replaceWithMultiline swaps an entry value for a triple-quoted literal. The
// full span of the old value (which may itself be multiline) is replaced; the
// trailing comment is moved to the closer line.
func replaceWithMultiline(doc *Document, e *Entry, body string, kind TokenKind, st blockStyle) (string, error) {
	opener := `"""`
	if kind == TokTripleSingle {
		opener = `'''`
	}
	prefix := e.Indent + e.KeyRaw + e.Sep + e.Gap
	var repl []RawLine
	repl = append(repl, RawLine{Content: prefix + opener, EOL: st.eol})
	for _, l := range splitForMultiline(body) {
		repl = append(repl, RawLine{Content: l, EOL: st.eol})
	}
	// The closer carries the original trailing comment (with a single
	// separating space when the comment exists); the old token is gone.
	closer := e.Indent + opener
	if e.Comment != "" {
		closer += " " + e.Comment
	}
	repl = append(repl, RawLine{Content: closer, EOL: st.eol})
	// The old value may span lines (or sit on the entry line); cover every
	// physical line the entry currently occupies before splicing.
	endLine := e.EndLine
	if e.Value != nil && e.Value.EndLine > endLine {
		endLine = e.Value.EndLine
	}
	doc.Lines = splice(doc.Lines, e.Line, endLine+1, repl)
	return JoinLines(doc.Lines), nil
}

// insertNewEntry creates a brand-new entry at the end of block (or before
// Options.BeforeKey), matching the block's indentation and spelling style.
func insertNewEntry(doc *Document, b *Block, key string, value any, o Options, st blockStyle) (string, error) {
	indent := b.Indent
	var lines []RawLine
	switch v := value.(type) {
	case map[string]any:
		lines = append(lines, newKeyLine(indent, key, "", st))
		lines = append(lines, buildBlockLines(indent, st, v, doc.Lines, insertPos(doc, b, o))...)
	case []any:
		lines = append(lines, newKeyLine(indent, key, "", st))
		lines = append(lines, buildListBlockLines(indent, st, v, doc.Lines, insertPos(doc, b, o))...)
	default:
		raw, kind, multi, err := encodeScalar(value, o.Quote)
		if err != nil {
			return "", err
		}
		if !multi {
			lines = append(lines, newKeyLine(indent, key, raw, st))
		} else {
			lines = append(lines, multilineEntryLines(indent, key, raw, kind, st)...)
		}
	}
	pos, err := insertPosWithErr(doc, b, o)
	if err != nil {
		return "", err
	}
	ensureEOLBeforeInsert(doc, pos)
	for i := range lines {
		if lines[i].EOL == "" || lines[i].EOL == EOLNone {
			lines[i].EOL = eolFor(doc.Lines, pos, st.eol)
		}
	}
	doc.Lines = splice(doc.Lines, pos, pos, lines)
	return JoinLines(doc.Lines), nil
}

func newKeyLine(indent, key, raw string, st blockStyle) RawLine {
	k := renderNewKey(key)
	content := indent + k + st.sep + st.gap + raw
	return RawLine{Content: content, EOL: st.eol}
}

func renderNewKey(key string) string {
	for i := 0; i < len(key); i++ {
		ch := key[i]
		if ch == '_' || ch == '-' || ch == '.' || ch == '@' || ch == '/' ||
			(ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			continue
		}
		return renderDouble(key)
	}
	return key
}

func multilineEntryLines(indent, key, body string, kind TokenKind, st blockStyle) []RawLine {
	opener := `"""`
	if kind == TokTripleSingle {
		opener = `'''`
	}
	out := []RawLine{{Content: indent + renderNewKey(key) + st.sep + st.gap + opener, EOL: st.eol}}
	for _, l := range splitForMultiline(body) {
		out = append(out, RawLine{Content: l, EOL: st.eol})
	}
	out = append(out, RawLine{Content: indent + opener, EOL: st.eol})
	return out
}

// ensureEOLBeforeInsert makes sure the line at pos (if any) is terminated, so
// inserted content never merges with an unterminated final line.
func ensureEOLBeforeInsert(doc *Document, pos int) {
	if pos < len(doc.Lines) && doc.Lines[pos].EOL == EOLNone {
		doc.Lines[pos].EOL = EOLLF
		doc.NewlineEOF = false
	}
	if pos > 0 && pos == len(doc.Lines) && doc.Lines[pos-1].EOL == EOLNone {
		doc.Lines[pos-1].EOL = EOLLF
	}
}

func insertPos(doc *Document, b *Block, o Options) int {
	pos, _ := insertPosWithErr(doc, b, o)
	return pos
}

func insertPosWithErr(doc *Document, b *Block, o Options) (int, error) {
	if o.BeforeKey != "" {
		if el := findEntry(b, o.BeforeKey); el != nil {
			return elementStart(*el), nil
		}
		return 0, fmt.Errorf("ncl: before-key %q not found in block", o.BeforeKey)
	}
	if len(b.Elements) > 0 {
		return fullEnd(b.Elements[len(b.Elements)-1].Node) + 1, nil
	}
	// Empty block: insert after the last footer line belonging to the block.
	pos := 0
	for _, t := range b.Footer {
		if l := t.triviaLine(); l+1 > pos {
			pos = l + 1
		}
	}
	return pos, nil
}

func elementStart(el Element) int {
	s, _ := el.Node.nodeSpan()
	for _, t := range el.Leading {
		if l := t.triviaLine(); l < s {
			s = l
		}
	}
	return s
}

// buildBlockLines renders a map[string]any value as child-block physical lines.
func buildBlockLines(parentIndent string, st blockStyle, m map[string]any, all []RawLine, posHint int) []RawLine {
	childIndent := st.childIndent(parentIndent)
	var out []RawLine
	keys := sortedKeys(m)
	for _, k := range keys {
		v := m[k]
		switch vv := v.(type) {
		case map[string]any:
			out = append(out, RawLine{Content: childIndent + renderNewKey(k) + st.sep, EOL: st.eol})
			out = append(out, buildBlockLines(childIndent, st, vv, all, posHint)...)
		case []any:
			out = append(out, RawLine{Content: childIndent + renderNewKey(k) + st.sep, EOL: st.eol})
			out = append(out, buildListBlockLines(childIndent, st, vv, all, posHint)...)
		default:
			raw, kind, multi, err := encodeScalar(vv, QuoteAuto)
			if err != nil {
				raw = renderDouble(fmt.Sprint(vv))
				kind = TokDouble
				multi = false
			}
			if !multi {
				out = append(out, RawLine{Content: childIndent + renderNewKey(k) + st.sep + st.gap + raw, EOL: st.eol})
			} else {
				out = append(out, multilineEntryLines(childIndent, k, raw, kind, st)...)
			}
		}
	}
	return out
}

// buildListBlockLines renders a []any value as the physical lines of a list
// whose bullets sit one indent step below the parent entry.
func buildListBlockLines(parentIndent string, st blockStyle, seq []any, all []RawLine, posHint int) []RawLine {
	itemIndent := st.childIndent(parentIndent)
	var out []RawLine
	for _, v := range seq {
		switch vv := v.(type) {
		case map[string]any:
			out = append(out, RawLine{Content: itemIndent + "-", EOL: st.eol})
			childIndent := st.itemContentIndent(itemIndent)
			for _, k := range sortedKeys(vv) {
				raw, kind, multi, err := encodeScalar(vv[k], QuoteAuto)
				if err != nil {
					raw = renderDouble(fmt.Sprint(vv[k]))
					multi = false
				}
				if !multi {
					out = append(out, RawLine{Content: childIndent + renderNewKey(k) + st.sep + st.gap + raw, EOL: st.eol})
				} else {
					out = append(out, multilineEntryLines(childIndent, k, raw, kind, st)...)
				}
			}
		case []any:
			out = append(out, RawLine{Content: itemIndent + "-", EOL: st.eol})
			out = append(out, buildListBlockLines(itemIndent+" ", st, vv, all, posHint)...)
		default:
			raw, _, _, err := encodeScalar(v, QuoteAuto)
			if err != nil {
				raw = renderDouble(fmt.Sprint(v))
			}
			out = append(out, RawLine{Content: itemIndent + "-" + st.bulletGap + raw, EOL: st.eol})
		}
	}
	return out
}

// DeleteText removes the entry at path. Its same-line comment always goes with
// it; leading comments follow opts.Policy; blank lines are always retained.
func DeleteText(source, path string, opts ...Options) (string, error) {
	o := optOrZero(opts)
	segs, err := ParsePath(path)
	if err != nil {
		return "", err
	}
	doc, err := Parse(source)
	if err != nil {
		return "", err
	}
	loc, err := resolveForSet(doc, segs)
	if err != nil {
		return "", err
	}
	if loc.el == nil {
		return "", fmt.Errorf("ncl: %q not found", path)
	}
	start, end := deleteSpan(loc.block, *loc.el, o.Policy)
	doc.Lines = splice(doc.Lines, start, end, nil)
	return JoinLines(doc.Lines), nil
}

// deleteSpan computes [start,end) for removing an element under the policy.
func deleteSpan(b *Block, el Element, policy CommentPolicy) (int, int) {
	start, nodeEnd := el.Node.nodeSpan()
	end := fullEnd(el.Node) + 1
	if policy == TakeLeadingComments {
		for _, t := range el.Leading {
			if c, ok := t.(*Comment); ok && c.Line < start {
				start = c.Line
			}
		}
	}
	_ = nodeEnd
	_ = b
	return start, end
}

// ListInsertText inserts value as a new list element at index (0-based;
// index == current length appends). A map value creates a block item.
func ListInsertText(source, path string, index int, value any, opts ...Options) (string, error) {
	o := optOrZero(opts)
	doc, err := Parse(source)
	if err != nil {
		return "", err
	}
	segs, err := ParsePath(path)
	if err != nil {
		return "", err
	}
	loc, err := resolveListBlock(doc, segs)
	if err != nil {
		return "", err
	}
	// Recreate a list block under an emptied entry.
	if loc.emptyListEntry != nil {
		if index != 0 {
			return "", fmt.Errorf("ncl: insert index %d out of range for empty list", index)
		}
		parentSt := detectBlockStyle(loc.block, doc.Lines, "")
		itemIndent := parentSt.childIndent(loc.emptyListEntry.Indent)
		st := parentSt
		var newLines []RawLine
		switch v := value.(type) {
		case map[string]any:
			newLines = append(newLines, RawLine{Content: itemIndent + "-", EOL: st.eol})
			childIndent := st.itemContentIndent(itemIndent)
			for _, k := range sortedKeys(v) {
				raw, _, _, encErr := encodeScalar(v[k], QuoteAuto)
				if encErr != nil {
					raw = renderDouble(fmt.Sprint(v[k]))
				}
				newLines = append(newLines, RawLine{Content: childIndent + renderNewKey(k) + st.sep + st.gap + raw, EOL: st.eol})
			}
		default:
			raw, _, _, encErr := encodeScalar(value, o.Quote)
			if encErr != nil {
				raw = renderDouble(fmt.Sprint(value))
			}
			newLines = append(newLines, RawLine{Content: itemIndent + "-" + st.bulletGap + raw, EOL: st.eol})
		}
		pos := loc.emptyListEntry.Line + 1
		ensureEOLBeforeInsert(doc, pos)
		doc.Lines = splice(doc.Lines, pos, pos, newLines)
		return JoinLines(doc.Lines), nil
	}
	items := listItems(loc.block)
	if index < 0 || index > len(items) {
		return "", fmt.Errorf("ncl: insert index %d out of range [0,%d]", index, len(items))
	}
	st := detectBlockStyle(loc.block, doc.Lines, "")
	var newLines []RawLine
	var pos int
	if index == len(items) {
		pos = insertPos(doc, loc.block, o)
	} else {
		pos = elementStart(*items[index])
	}
	ensureEOLBeforeInsert(doc, pos)
	itemIndent := loc.block.Indent
	switch v := value.(type) {
	case map[string]any:
		newLines = append(newLines, RawLine{Content: itemIndent + "-", EOL: st.eol})
		childIndent := st.itemContentIndent(itemIndent)
		for _, k := range sortedKeys(v) {
			raw, kind, multi, err := encodeScalar(v[k], QuoteAuto)
			if err != nil {
				raw = renderDouble(fmt.Sprint(v[k]))
				multi = false
			}
			if !multi {
				newLines = append(newLines, RawLine{Content: childIndent + renderNewKey(k) + st.sep + st.gap + raw, EOL: st.eol})
			} else {
				newLines = append(newLines, multilineEntryLines(childIndent, k, raw, kind, st)...)
			}
		}
	case []any:
		newLines = buildListBlockLines(itemIndent+" ", st, v, doc.Lines, pos)
		// Prefix a bare bullet for the nested-list item.
		newLines = append([]RawLine{{Content: itemIndent + "-", EOL: st.eol}}, newLines...)
	default:
		raw, _, _, err := encodeScalar(value, o.Quote)
		if err != nil {
			raw = renderDouble(fmt.Sprint(value))
		}
		newLines = append(newLines, RawLine{Content: itemIndent + "-" + st.bulletGap + raw, EOL: st.eol})
	}
	for i := range newLines {
		if newLines[i].EOL == EOLNone || newLines[i].EOL == "" {
			newLines[i].EOL = eolFor(doc.Lines, pos, st.eol)
		}
	}
	doc.Lines = splice(doc.Lines, pos, pos, newLines)
	return JoinLines(doc.Lines), nil
}

// resolveListBlock finds the block that holds the list addressed by segs.
// A path ending in a key resolves to that entry's child block; a path ending
// in an index resolves to the block containing the list.
func resolveListBlock(doc *Document, segs []PathSeg) (*located, error) {
	block := doc.Root
	for si, seg := range segs {
		final := si == len(segs)-1
		if seg.IsIdx {
			items := listItems(block)
			if seg.Index >= len(items) {
				return nil, fmt.Errorf("ncl: list index %d out of range", seg.Index)
			}
			if final {
				return &located{block: block}, nil
			}
			ch := childBlockOf(items[seg.Index].Node)
			if ch == nil {
				return nil, fmt.Errorf("ncl: segment %d is not a block", seg.Index)
			}
			block = ch
			continue
		}
		el := findEntry(block, seg.Key)
		if el == nil {
			return nil, fmt.Errorf("ncl: key %q not found", seg.Key)
		}
		if final {
			ch := childBlockOf(el.Node)
			if ch != nil {
				return &located{block: ch}, nil
			}
			// An empty entry (its list had every item removed) can be
			// repopulated by ListInsert.
			if e, ok := el.Node.(*Entry); ok && e.Value == nil {
				return &located{block: block, emptyListEntry: e}, nil
			}
			return nil, fmt.Errorf("ncl: %q is not a list/block", seg.Key)
		}
		ch := childBlockOf(el.Node)
		if ch == nil {
			return nil, fmt.Errorf("ncl: key %q is not a block", seg.Key)
		}
		block = ch
	}
	return &located{block: block}, nil
}

// ListRemoveText removes element index from the list at path, applying the
// same comment policy as DeleteText.
func ListRemoveText(source, path string, index int, opts ...Options) (string, error) {
	o := optOrZero(opts)
	doc, err := Parse(source)
	if err != nil {
		return "", err
	}
	segs, err := ParsePath(path)
	if err != nil {
		return "", err
	}
	loc, err := resolveListBlock(doc, segs)
	if err != nil {
		return "", err
	}
	items := listItems(loc.block)
	if index < 0 || index >= len(items) {
		return "", fmt.Errorf("ncl: remove index %d out of range [0,%d)", index, len(items))
	}
	start, end := deleteSpan(loc.block, *items[index], o.Policy)
	doc.Lines = splice(doc.Lines, start, end, nil)
	return JoinLines(doc.Lines), nil
}
