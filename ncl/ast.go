package ncl

// TokenKind classifies a scalar token by its literal spelling.
type TokenKind int

const (
	TokBare         TokenKind = iota // unquoted word (may decode to int/bool/… or string)
	TokSingle                        // '…'
	TokDouble                        // "…"
	TokTripleSingle                  // '''…'''
	TokTripleDouble                  // """…"""
)

// Token is a scalar value with its exact source spelling.
type Token struct {
	Kind    TokenKind
	Raw     string // exact source bytes of the token (including quotes)
	Value   any    // decoded value: string, int64, float64, bool, nil
	Line    int    // first physical line (0-based)
	EndLine int    // last physical line (0-based); equals Line for single-line tokens
	Col     int    // byte column of the first token byte on Line
	EndCol  int    // byte column just past the token on EndLine
}

// Comment is a full-line comment trivia line.
type Comment struct {
	Line int    // physical line, 0-based
	Text string // full line content including indentation and marker
	EOL  EOL
}

// Blank is a trivia line containing only whitespace (or nothing).
type Blank struct {
	Line int
	Text string // exact whitespace content
	EOL  EOL
}

// Node is either an *Entry or an *Item, the two data-bearing element kinds.
type Node interface {
	nodeSpan() (start, end int)
	nodeIndent() string
}

// Entry is a "key: value" line, optionally owning a deeper child block.
type Entry struct {
	Indent   string // exact leading whitespace of the key line
	KeyRaw   string // exact key spelling (bare word or quoted literal)
	Key      string // decoded key
	KeyKind  TokenKind
	Sep      string // ":" or "="
	Gap      string // exact whitespace between separator and value ("" allowed)
	Value    *Token // nil when the entry has no value on its line
	Trailing string // exact whitespace between value/":" and the trailing comment
	Comment  string // full trailing comment text including marker; "" when none
	Line     int    // physical line of the key, 0-based
	EndLine  int    // last physical line occupied by value (multiline strings)
	Child    *Block // nil when no deeper block follows
}

func (e *Entry) nodeSpan() (int, int) { return e.Line, e.EndLine }
func (e *Entry) nodeIndent() string   { return e.Indent }

// Item is one "- …" list element: either a scalar item or a block item.
type Item struct {
	Indent    string // whitespace before "-"
	BulletGap string // exact whitespace between "-" and an inline scalar
	Value     *Token // nil for a block item / bare "-" line
	Trailing  string
	Comment   string
	Line      int // physical line of "-", 0-based
	EndLine   int
	Child     *Block // block item; nil for scalar items
}

func (it *Item) nodeSpan() (int, int) { return it.Line, it.EndLine }
func (it *Item) nodeIndent() string   { return it.Indent }

// Block is a sequence of data nodes interleaved with trivia. The elements
// preserve physical order; trivia physically inside the block but after the
// last node lives in Footer.
type Block struct {
	Indent   string // expected indentation of entries/items directly in this block
	Elements []Element
	Footer   []Trivia // comments/blanks after the last node, in physical order
}

// Element is one positioned member of a block.
type Element struct {
	Node    Node     // *Entry or *Item
	Leading []Trivia // comments attached to this node (same-indent comments
	// with no blank line between); blanks never appear here
}

// Trivia is either *Comment or *Blank.
type Trivia interface{ triviaLine() int }

func (c *Comment) triviaLine() int { return c.Line }
func (b *Blank) triviaLine() int   { return b.Line }

// Document is the parse result. Root is the top-level block (Indent == "").
type Document struct {
	Root       *Block
	Lines      []RawLine
	NewlineEOF bool // true when source ends in a newline
}

// FirstLine / LastLine helpers ------------------------------------------------

func childBlockOf(n Node) *Block {
	switch v := n.(type) {
	case *Entry:
		return v.Child
	case *Item:
		return v.Child
	}
	return nil
}

func (el Element) startLine() int {
	s, _ := el.Node.nodeSpan()
	if len(el.Leading) > 0 {
		if l := el.Leading[0].triviaLine(); l < s {
			s = l
		}
	}
	return s
}

// fullEnd returns the last physical line owned by the node including children.
func fullEnd(n Node) int {
	_, end := n.nodeSpan()
	switch v := n.(type) {
	case *Entry:
		if v.Child != nil {
			if e := blockEnd(v.Child); e > end {
				end = e
			}
		}
	case *Item:
		if v.Child != nil {
			if e := blockEnd(v.Child); e > end {
				end = e
			}
		}
	}
	return end
}

func blockEnd(b *Block) int {
	end := -1
	for _, el := range b.Elements {
		if e := fullEnd(el.Node); e > end {
			end = e
		}
	}
	for _, t := range b.Footer {
		if l := t.triviaLine(); l > end {
			end = l
		}
	}
	return end
}
