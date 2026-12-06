package ncl

// blockStyle describes the conventions observed inside a block, used to make
// newly inserted lines match the surrounding file.
type blockStyle struct {
	indentStep string // extra indentation one level deeper than the block
	sep        string // ":" or "="
	gap        string // whitespace between separator and value
	bulletGap  string // whitespace after "-"
	eol        EOL
	usesTabs   bool
}

// detectBlockStyle inspects a block and its children to infer local style.
// parentIndentStep is the step known from the parent relationship (may be "").
func detectBlockStyle(b *Block, lines []RawLine, parentStep string) blockStyle {
	st := blockStyle{
		indentStep: parentStep,
		sep:        ":",
		gap:        " ",
		bulletGap:  " ",
		eol:        dominantEOL(lines),
	}
	if st.eol == EOLNone {
		st.eol = EOLLF
	}
	// Separator / gap / bullet gap from existing entries and items.
	for _, el := range b.Elements {
		switch n := el.Node.(type) {
		case *Entry:
			st.sep = n.Sep
			if n.Gap != "" {
				st.gap = n.Gap
			}
			if n.Indent != "" && n.Indent[0] == '\t' {
				st.usesTabs = true
			}
			if n.Child != nil && len(n.Child.Elements) > 0 {
				childInd := n.Child.Indent
				if len(childInd) > len(n.Indent) {
					st.indentStep = childInd[len(n.Indent):]
				}
			}
		case *Item:
			if n.BulletGap != "" {
				st.bulletGap = n.BulletGap
			}
			if n.Indent != "" && n.Indent[0] == '\t' {
				st.usesTabs = true
			}
			if n.Child != nil && len(n.Child.Elements) > 0 {
				childInd := n.Child.Indent
				base := n.Indent + " " // bullet column +1
				if len(childInd) > len(n.Indent) {
					st.indentStep = childInd[len(n.Indent):]
				}
				_ = base
			}
		}
	}
	// Derive indent step from sibling indentation differences when missing.
	if st.indentStep == "" {
		st.indentStep = inferStep(b)
	}
	if st.indentStep == "" {
		if st.usesTabs {
			st.indentStep = "\t"
		} else {
			st.indentStep = "  "
		}
	}
	return st
}

func inferStep(b *Block) string {
	baseLen := len(b.Indent)
	for _, el := range b.Elements {
		n := el.Node
		if ch := childBlockOf(n); ch != nil && len(ch.Indent) > baseLen {
			return ch.Indent[baseLen:]
		}
	}
	return ""
}

func dominantEOL(lines []RawLine) EOL {
	var lf, crlf int
	for _, l := range lines {
		switch l.EOL {
		case EOLLF:
			lf++
		case EOLCRLF:
			crlf++
		}
	}
	if crlf > lf {
		return EOLCRLF
	}
	return EOLLF
}

// childIndent returns the indentation a newly created child block should use.
func (st blockStyle) childIndent(parentIndent string) string {
	return parentIndent + st.indentStep
}

// itemContentIndent returns the indentation of block-item child lines,
// i.e. one column past "-" plus the block indent step.
func (st blockStyle) itemContentIndent(itemIndent string) string {
	return itemIndent + " " + st.indentStep
}
