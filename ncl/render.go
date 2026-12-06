package ncl

import "strings"

// Render reconstructs the document bytes from the CST. Because every node
// stores physical line positions and every trivia line stores its exact
// content, rendering an unmodified document is a simple line join — hence
// byte-identical to the parser input.
func Render(doc *Document) string {
	return JoinLines(doc.Lines)
}

// renderEntryLine rebuilds one entry's key line using the node's recorded
// spelling. Used only when inserting brand-new entries.
func renderEntryLine(e *Entry, eol EOL) RawLine {
	var sb strings.Builder
	sb.WriteString(e.Indent)
	sb.WriteString(e.KeyRaw)
	sb.WriteString(e.Sep)
	sb.WriteString(e.Gap)
	if e.Value != nil && e.Value.Line == e.Line && e.Value.EndLine == e.Line {
		sb.WriteString(e.Value.Raw)
	}
	sb.WriteString(e.Trailing)
	sb.WriteString(e.Comment)
	return RawLine{Content: sb.String(), EOL: eol}
}

func renderItemLine(it *Item, eol EOL) RawLine {
	var sb strings.Builder
	sb.WriteString(it.Indent)
	sb.WriteByte('-')
	sb.WriteString(it.BulletGap)
	if it.Value != nil && it.Value.Line == it.Line && it.Value.EndLine == it.Line {
		sb.WriteString(it.Value.Raw)
	}
	sb.WriteString(it.Trailing)
	sb.WriteString(it.Comment)
	return RawLine{Content: sb.String(), EOL: eol}
}
