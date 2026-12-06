// Package ncl implements a lossless reader/rewriter for the NCL configuration
// format (see docs/SPEC.md). "Lossless" means that rendering an unmodified
// document reproduces the input byte-for-byte: every comment, blank line,
// indentation run, quote style and line ending is preserved in the CST.
package ncl

// EOL is the line-ending sequence attached to a physical line. The trailing
// "\r" of a CRLF line is kept inside EOL rather than inside the line content,
// so all column-based byte splicing works on content without CR noise while
// rendering restores the exact original bytes.
type EOL string

const (
	EOLNone EOL = "" // final line without a trailing newline
	EOLLF   EOL = "\n"
	EOLCRLF EOL = "\r\n"
)

// RawLine is one physical line of the source. Content excludes the EOL;
// EOL carries the exact original ending (EOLNone for a final unterminated line).
type RawLine struct {
	Content string
	EOL     EOL
}

// SplitLines cuts source into physical lines, preserving every byte.
// An empty input yields no lines. A source ending in "\n" yields a final
// line whose EOL is the newline; the empty string after the last newline
// is not materialized as a separate line.
func SplitLines(source string) []RawLine {
	if source == "" {
		return nil
	}
	var out []RawLine
	start := 0
	for i := 0; i < len(source); i++ {
		if source[i] == '\n' {
			content := source[start:i]
			eol := EOLLF
			if len(content) > 0 && content[len(content)-1] == '\r' {
				content = content[:len(content)-1]
				eol = EOLCRLF
			}
			out = append(out, RawLine{Content: content, EOL: eol})
			start = i + 1
		}
	}
	if start < len(source) {
		out = append(out, RawLine{Content: source[start:], EOL: EOLNone})
	}
	return out
}

// JoinLines is the exact inverse of SplitLines for unmodified line slices.
func JoinLines(lines []RawLine) string {
	buf := make([]byte, 0, 64)
	for _, l := range lines {
		buf = append(buf, l.Content...)
		buf = append(buf, string(l.EOL)...)
	}
	return string(buf)
}

// leadingSpaces returns the run of leading whitespace characters.
func leadingSpaces(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

// isIndentChar reports whether b may appear in an indentation run.
func isIndentChar(b byte) bool { return b == ' ' || b == '\t' }

// commentStart returns the byte offset of the "outside-string" comment marker
// (# or //) at or after from in s, honoring single/double/triple quoted spans.
// Returns -1 when no comment is present.
func commentStart(s string, from int) int {
	i := from
	for i < len(s) {
		c := s[i]
		if c == '"' || c == '\'' {
			// Quoted span: triple quotes consume until the matching triple,
			// single quotes until the matching quote ('' is an escaped quote).
			if i+2 < len(s) && s[i+1] == c && s[i+2] == c {
				j := i + 3
				for j < len(s) {
					if j+2 < len(s) && s[j] == c && s[j+1] == c && s[j+2] == c {
						j += 3
						i = j
						goto next
					}
					j++
				}
				// Unterminated: rest of line is string, no comment.
				return -1
			}
			j := i + 1
			if c == '"' {
				for j < len(s) && s[j] != '"' {
					if s[j] == '\\' && j+1 < len(s) {
						j += 2
						continue
					}
					j++
				}
			} else {
				for j < len(s) && s[j] != '\'' {
					if s[j] == '\'' && j+1 < len(s) && s[j+1] == '\'' {
						j += 2
						continue
					}
					j++
				}
			}
			if j >= len(s) {
				return -1
			}
			i = j + 1
			continue
		}
		if c == '#' {
			return i
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			return i
		}
		i++
	next:
	}
	return -1
}
