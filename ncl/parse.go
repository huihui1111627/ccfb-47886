package ncl

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseError carries a 1-based line number for diagnostics.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string { return fmt.Sprintf("ncl: line %d: %s", e.Line, e.Msg) }

type parser struct {
	lines       []RawLine
	pos         int
	pendingNode Node // entry/item whose child/continuation may follow blanks
}

// Parse reads an NCL document. The returned CST retains every source byte,
// so Render(doc) equals the input for any document Parse accepts.
func Parse(source string) (*Document, error) {
	lines := SplitLines(source)
	p := &parser{lines: lines}
	doc := &Document{
		Lines:      lines,
		NewlineEOF: len(source) > 0 && source[len(source)-1] == '\n',
	}
	root, err := p.parseBlock("")
	if err != nil {
		return nil, err
	}
	if p.pos != len(lines) {
		return nil, &ParseError{Line: p.pos + 1, Msg: "unexpected line outside root block"}
	}
	doc.Root = root
	return doc, nil
}

// isBlankLine reports a line whose content is only whitespace.
func isBlankLine(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return true
}

// commentMarkerAt reports whether s begins a comment marker at byte offset i.
func commentMarkerAt(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	if s[i] == '#' {
		return true
	}
	return i+1 < len(s) && s[i] == '/' && s[i+1] == '/'
}

// parseBlock parses elements whose data lines are indented exactly wantIndent.
// It consumes all lines belonging to the block and stops at the first data or
// comment line whose indent is shallower than wantIndent.
func (p *parser) parseBlock(wantIndent string) (*Block, error) {
	b := &Block{Indent: wantIndent}
	var pending []Trivia

	flushFooter := func() {
		b.Footer = append(b.Footer, pending...)
		pending = nil
	}

	for p.pos < len(p.lines) {
		ln := p.lines[p.pos]
		if isBlankLine(ln.Content) {
			// A blank line may sit between a valueless node and its multiline
			// value opener / child block; peek before treating it as trivia.
			if p.pendingNode != nil {
				j := p.pos + 1
				for j < len(p.lines) && isBlankLine(p.lines[j].Content) {
					j++
				}
				if j < len(p.lines) {
					peek := p.lines[j]
					pind := leadingSpaces(peek.Content)
					if len(pind) > len(p.pendingNode.nodeIndent()) &&
						sameIndentKind(pind, p.pendingNode.nodeIndent()) {
						save := p.pos
						p.pos = j
						if err := p.attachChild(p.pendingNode); err != nil {
							return nil, err
						}
						if p.pos != j {
							// attachChild consumed the deeper lines.
							continue
						}
						p.pos = save
					}
				}
			}
			pending = append(pending, &Blank{Line: p.pos, Text: ln.Content, EOL: ln.EOL})
			p.pos++
			continue
		}
		indent := leadingSpaces(ln.Content)
		rest := ln.Content[len(indent):]
		if commentMarkerAt(rest, 0) {
			switch {
			case indent == wantIndent:
				pending = append(pending, &Comment{Line: p.pos, Text: ln.Content, EOL: ln.EOL})
				p.pos++
			case len(indent) > len(wantIndent) && sameIndentKind(indent, wantIndent):
				// A deeper comment is only legal inside the child block of the
				// most recent node; attachChild opens that block.
				if err := p.attachChild(b.lastNode()); err != nil {
					return nil, err
				}
			default:
				flushFooter()
				return b, nil
			}
			continue
		}

		// Data line.
		if indent != wantIndent {
			if len(indent) < len(wantIndent) || !sameIndentKind(indent, wantIndent) {
				flushFooter()
				return b, nil // dedent: parent continues
			}
			return nil, &ParseError{Line: p.pos + 1, Msg: fmt.Sprintf("bad indentation %q: block uses %q", indent, wantIndent)}
		}

		// Split pending trivia: trailing same-indent comments attach to the
		// new node; a blank breaks the chain, so everything before it and the
		// blank itself move to the block footer.
		var leading []Trivia
		for len(pending) > 0 {
			last := pending[len(pending)-1]
			if _, ok := last.(*Comment); ok {
				leading = append([]Trivia{last}, leading...)
				pending = pending[:len(pending)-1]
				continue
			}
			break
		}
		b.Footer = append(b.Footer, pending...)
		pending = nil

		var node Node
		var err error
		if rest[0] == '-' && (len(rest) == 1 || rest[1] == ' ' || rest[1] == '\t') {
			node, err = p.parseItem(indent)
		} else {
			node, err = p.parseEntry(indent)
		}
		if err != nil {
			return nil, err
		}
		b.Elements = append(b.Elements, Element{Node: node, Leading: leading})
		p.pendingNode = node
	}
	flushFooter()
	return b, nil
}

func (b *Block) lastNode() Node {
	if len(b.Elements) == 0 {
		return nil
	}
	return b.Elements[len(b.Elements)-1].Node
}

// sameIndentKind reports whether indent extends base using one character kind.
func sameIndentKind(indent, base string) bool {
	if !strings.HasPrefix(indent, base) {
		return false
	}
	extra := indent[len(base):]
	if extra == "" {
		return true
	}
	ch := extra[0]
	if ch != ' ' && ch != '\t' {
		return false
	}
	for i := 0; i < len(extra); i++ {
		if extra[i] != ch {
			return false
		}
	}
	return true
}

// findSeparator locates the ":" or "=" separating key from value outside quotes.
func findSeparator(s string) int {
	i := 0
	for i < len(s) {
		c := s[i]
		if c == '"' || c == '\'' {
			if i+2 < len(s) && s[i+1] == c && s[i+2] == c {
				j := i + 3
				for j < len(s) && !(j+2 < len(s) && s[j] == c && s[j+1] == c && s[j+2] == c) {
					j++
				}
				i = j + 3
				continue
			}
			q := c
			j := i + 1
			for j < len(s) && s[j] != q {
				if q == '"' && s[j] == '\\' && j+1 < len(s) {
					j += 2
					continue
				}
				if q == '\'' && s[j] == '\'' && j+1 < len(s) && s[j+1] == '\'' {
					j += 2
					continue
				}
				j++
			}
			i = j + 1
			continue
		}
		if c == ':' || c == '=' {
			return i
		}
		i++
	}
	return -1
}

func (p *parser) parseEntry(indent string) (Node, error) {
	lineNo := p.pos
	content := p.lines[lineNo].Content
	rest := content[len(indent):]
	sepAt := findSeparator(rest)
	if sepAt < 0 {
		return nil, &ParseError{Line: lineNo + 1, Msg: "missing ':' or '=' separator"}
	}
	keyRaw := rest[:sepAt]
	key, keyKind, err := parseKey(keyRaw, lineNo)
	if err != nil {
		return nil, err
	}
	e := &Entry{
		Indent:  indent,
		KeyRaw:  keyRaw,
		Key:     key,
		KeyKind: keyKind,
		Sep:     string(rest[sepAt]),
		Line:    lineNo,
		EndLine: lineNo,
	}
	after := rest[sepAt+1:]
	firstNS := 0
	for firstNS < len(after) && (after[firstNS] == ' ' || after[firstNS] == '\t') {
		firstNS++
	}
	e.Gap = after[:firstNS]
	cAt := commentStart(after, firstNS)
	if cAt >= 0 {
		e.Comment = after[cAt:]
		e.Trailing = after[firstNS:cAt]
	} else {
		e.Trailing = after[firstNS:]
	}
	valCol := len(indent) + sepAt + 1 + firstNS
	hasValue := false
	if cAt >= 0 {
		hasValue = firstNS < cAt
	} else {
		hasValue = firstNS < len(after)
	}
	if hasValue {
		var tok *Token
		var consumed int
		var err error
		// A triple-quote opener ending the line starts a multiline literal.
		if isTripleOpener(content, valCol) {
			q := content[valCol]
			tok, consumed, err = p.readTriple(lineNo, valCol, q)
		} else {
			tok, consumed, err = p.readToken(lineNo, valCol)
		}
		if err != nil {
			return nil, err
		}
		e.Value = tok
		e.EndLine = tok.EndLine
		p.pos = consumed + 1
	} else {
		p.pos++
	}
	if err := p.attachChild(e); err != nil {
		return nil, err
	}
	return e, nil
}

// attachChild claims following deeper-indented lines as parent's child block.
// A deeper line that is solely a triple-quote opener is instead a multiline
// value continuation of the parent entry/item. Blank lines are skipped only
// for the look-ahead decision; they remain owned by the enclosing block.
func (p *parser) attachChild(parent Node) error {
	if parent == nil {
		// Deeper-indented line with no possible parent: malformed.
		return &ParseError{Line: p.pos + 1, Msg: "unexpected indentation"}
	}
	parentIndent := parent.nodeIndent()
	j := p.pos
	for j < len(p.lines) && isBlankLine(p.lines[j].Content) {
		j++
	}
	if j >= len(p.lines) {
		return nil
	}
	ln := p.lines[j]
	ind := leadingSpaces(ln.Content)
	if len(ind) <= len(parentIndent) || !sameIndentKind(ind, parentIndent) {
		return nil
	}
	rest := ln.Content[len(ind):]
	// Multiline value whose opener sits alone on a deeper line: legal only
	// for entries/items that currently have no inline value.
	if len(rest) >= 3 {
		q := rest[0]
		if (q == '"' || q == '\'') && rest[1] == q && rest[2] == q {
			if e, ok := parent.(*Entry); ok && e.Value == nil {
				tok, consumed, err := p.readTriple(j, len(ind), q)
				if err != nil {
					return err
				}
				e.Value = tok
				e.EndLine = tok.EndLine
				p.pos = consumed + 1
				// A multiline value leaves no child block; stop unless
				// yet deeper lines follow (they would be a syntax error
				// surfaced by the enclosing block parser).
				if p.pos >= len(p.lines) {
					return nil
				}
				nextInd := leadingSpaces(p.lines[p.pos].Content)
				if len(nextInd) <= len(parentIndent) {
					return nil
				}
				return nil
			}
			if it, ok := parent.(*Item); ok && it.Value == nil {
				tok, consumed, err := p.readTriple(j, len(ind), q)
				if err != nil {
					return err
				}
				it.Value = tok
				it.EndLine = tok.EndLine
				p.pos = consumed + 1
				return nil
			}
		}
	}
	p.pos = j // do not consume the boundary blanks; child starts at first deep line
	child, err := p.parseBlock(ind)
	if err != nil {
		return err
	}
	p.pendingNode = nil
	switch v := parent.(type) {
	case *Entry:
		v.Child = child
	case *Item:
		v.Child = child
	}
	if e := blockEnd(child); e > fullEndLine(parent) {
		setFullEnd(parent, e)
	}
	return nil
}

func fullEndLine(n Node) int {
	_, end := n.nodeSpan()
	return end
}

func setFullEnd(n Node, end int) {
	switch v := n.(type) {
	case *Entry:
		v.EndLine = end
	case *Item:
		v.EndLine = end
	}
}

func (p *parser) parseItem(indent string) (Node, error) {
	lineNo := p.pos
	content := p.lines[lineNo].Content
	rest := content[len(indent):] // starts with "-"
	it := &Item{Indent: indent, Line: lineNo, EndLine: lineNo}

	after := rest[1:]
	bg := 0
	for bg < len(after) && (after[bg] == ' ' || after[bg] == '\t') {
		bg++
	}
	it.BulletGap = after[:bg]

	cAt := commentStart(after, bg)
	if cAt >= 0 {
		it.Comment = after[cAt:]
		it.Trailing = after[bg:cAt]
	} else {
		it.Trailing = after[bg:]
	}
	if cAt < 0 && bg < len(after) || cAt >= 0 && bg < cAt {
		valCol := len(indent) + 1 + bg
		var tok *Token
		var consumed int
		var err error
		if isTripleOpener(content, valCol) {
			tok, consumed, err = p.readTriple(lineNo, valCol, content[valCol])
		} else {
			tok, consumed, err = p.readToken(lineNo, valCol)
		}
		if err != nil {
			return nil, err
		}
		it.Value = tok
		it.EndLine = tok.EndLine
		p.pos = consumed + 1
	} else {
		p.pos++
	}
	if err := p.attachChild(it); err != nil {
		return nil, err
	}
	return it, nil
}

// isTripleOpener reports whether content[col:] begins with a triple-quote
// opener that ends the line (only whitespace/comments after it).
func isTripleOpener(content string, col int) bool {
	if col+2 >= len(content) {
		return false
	}
	q := content[col]
	if q != '"' && q != '\'' {
		return false
	}
	if content[col+1] != q || content[col+2] != q {
		return false
	}
	tail := strings.TrimLeft(content[col+3:], " \t")
	return tail == "" || commentMarkerAt(tail, 0)
}

// readToken reads a scalar token starting at (lineNo, col).
func (p *parser) readToken(lineNo, col int) (*Token, int, error) {
	content := p.lines[lineNo].Content
	c := content[col]
	if c == '"' || c == '\'' {
		if col+2 < len(content) && content[col+1] == c && content[col+2] == c {
			return p.readTriple(lineNo, col, c)
		}
		return p.readQuoted(lineNo, col, c)
	}
	return p.readBare(lineNo, col)
}

func (p *parser) readBare(lineNo, col int) (*Token, int, error) {
	content := p.lines[lineNo].Content
	end := col
	for end < len(content) {
		ch := content[end]
		if ch == ' ' || ch == '\t' || ch == '#' {
			break
		}
		if ch == '/' && end+1 < len(content) && content[end+1] == '/' {
			break
		}
		end++
	}
	raw := content[col:end]
	return &Token{Kind: TokBare, Raw: raw, Value: decodeBare(raw),
		Line: lineNo, EndLine: lineNo, Col: col, EndCol: end}, lineNo, nil
}

func decodeBare(raw string) any {
	switch raw {
	case "null", "~":
		return nil
	case "true":
		return true
	case "false":
		return false
	}
	if i, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return f
	}
	return raw
}

func (p *parser) readQuoted(lineNo, col int, q byte) (*Token, int, error) {
	content := p.lines[lineNo].Content
	j := col + 1
	if q == '"' {
		for j < len(content) && content[j] != q {
			if content[j] == '\\' && j+1 < len(content) {
				j += 2
				continue
			}
			j++
		}
	} else {
		for j < len(content) && content[j] != q {
			if content[j] == '\'' && j+1 < len(content) && content[j+1] == '\'' {
				j += 2
				continue
			}
			j++
		}
	}
	if j >= len(content) {
		return nil, 0, &ParseError{Line: lineNo + 1, Msg: "unterminated string"}
	}
	raw := content[col : j+1]
	val, err := decodeQuoted(raw, q, lineNo)
	if err != nil {
		return nil, 0, err
	}
	kind := TokDouble
	if q == '\'' {
		kind = TokSingle
	}
	return &Token{Kind: kind, Raw: raw, Value: val,
		Line: lineNo, EndLine: lineNo, Col: col, EndCol: j + 1}, lineNo, nil
}

func decodeQuoted(raw string, q byte, lineNo int) (string, error) {
	body := raw[1 : len(raw)-1]
	if q == '\'' {
		return strings.ReplaceAll(body, "''", "'"), nil
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		if i+1 >= len(body) {
			return "", &ParseError{Line: lineNo + 1, Msg: "dangling escape"}
		}
		switch body[i+1] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case '0':
			b.WriteByte(0)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case '/':
			b.WriteByte('/')
		case 'u':
			if i+5 >= len(body) {
				return "", &ParseError{Line: lineNo + 1, Msg: "bad \\u escape"}
			}
			n, err := strconv.ParseUint(body[i+2:i+6], 16, 32)
			if err != nil {
				return "", &ParseError{Line: lineNo + 1, Msg: "bad \\u escape"}
			}
			b.WriteRune(rune(n))
			i += 4
		default:
			return "", &ParseError{Line: lineNo + 1, Msg: "unknown escape \\" + string(body[i+1:i+2])}
		}
		i++
	}
	return b.String(), nil
}

// readTriple reads a triple-quoted literal opened at (lineNo, col). The opener
// must be the last non-comment content of its line; the closer sits alone on
// its own line (indentation allowed). Content between is verbatim.
func (p *parser) readTriple(lineNo, col int, q byte) (*Token, int, error) {
	opener := string([]byte{q, q, q})
	first := p.lines[lineNo].Content
	if t := strings.TrimLeft(first[col+3:], " \t"); t != "" && !commentMarkerAt(t, 0) {
		return nil, 0, &ParseError{Line: lineNo + 1, Msg: "triple-quote opener must end its line"}
	}
	endLine := lineNo + 1
	for endLine < len(p.lines) {
		c := p.lines[endLine].Content
		ind := leadingSpaces(c)
		tail := c[len(ind):]
		if strings.HasPrefix(tail, opener) {
			if t := strings.TrimLeft(tail[3:], " \t"); t != "" && !commentMarkerAt(t, 0) {
				return nil, 0, &ParseError{Line: endLine + 1, Msg: "triple-quote closer must be alone on its line"}
			}
			var sb strings.Builder
			for k := lineNo + 1; k < endLine; k++ {
				sb.WriteString(p.lines[k].Content)
				sb.WriteString(string(p.lines[k].EOL))
			}
			sb.WriteString(c[:len(ind)])
			return &Token{
				Kind:    map[bool]TokenKind{true: TokTripleSingle, false: TokTripleDouble}[q == '\''],
				Raw:     first[col:] + "\n" + sb.String() + opener, // informational only
				Value:   sb.String(),
				Line:    lineNo,
				EndLine: endLine,
				Col:     col,
				EndCol:  len(ind) + 3,
			}, endLine, nil
		}
		endLine++
	}
	return nil, 0, &ParseError{Line: lineNo + 1, Msg: "unterminated triple-quoted string"}
}

func parseKey(raw string, lineNo int) (string, TokenKind, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0, &ParseError{Line: lineNo + 1, Msg: "empty key"}
	}
	c := raw[0]
	if c == '"' || c == '\'' {
		if len(raw) < 2 || raw[len(raw)-1] != c {
			return "", 0, &ParseError{Line: lineNo + 1, Msg: "bad quoted key"}
		}
		v, err := decodeQuoted(raw, c, lineNo)
		if err != nil {
			return "", 0, err
		}
		if c == '"' {
			return v, TokDouble, nil
		}
		return v, TokSingle, nil
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '_' || ch == '-' || ch == '.' || ch == '@' || ch == '/' ||
			(ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			continue
		}
		return "", 0, &ParseError{Line: lineNo + 1, Msg: "bare key contains special character " + string(ch) + "; quote it"}
	}
	return raw, TokBare, nil
}
