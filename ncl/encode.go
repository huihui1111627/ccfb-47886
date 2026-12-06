package ncl

import (
	"fmt"
	"strconv"
	"strings"
)

// StringQuote controls how string values are rendered when replacing a value
// or inserting a new one.
type StringQuote int

const (
	// QuoteAuto keeps the existing quote style on replace; on insert it uses
	// double quotes, upgrading to triple quotes when the string contains '\n'.
	QuoteAuto StringQuote = iota
	QuoteDouble
	QuoteSingle
	QuoteTripleDouble
	QuoteTripleSingle
)

// encodeScalar renders a Go value into NCL literal text (without indentation).
// Supported Go types: nil, bool, int/int64 variants, float64/32, string.
// Anything else falls back to fmt.Sprintf("%v").
func encodeScalar(v any, q StringQuote) (raw string, kind TokenKind, multiline bool, err error) {
	switch val := v.(type) {
	case nil:
		return "null", TokBare, false, nil
	case bool:
		if val {
			return "true", TokBare, false, nil
		}
		return "false", TokBare, false, nil
	case int:
		return strconv.Itoa(val), TokBare, false, nil
	case int64:
		return strconv.FormatInt(val, 10), TokBare, false, nil
	case int32:
		return strconv.FormatInt(int64(val), 10), TokBare, false, nil
	case float64:
		return strconv.FormatFloat(val, 'g', -1, 64), TokBare, false, nil
	case float32:
		return strconv.FormatFloat(float64(val), 'g', -1, 32), TokBare, false, nil
	case string:
		return encodeString(val, q)
	default:
		return fmt.Sprintf("%v", val), TokBare, false, nil
	}
}

func encodeString(s string, q StringQuote) (string, TokenKind, bool, error) {
	hasNL := strings.Contains(s, "\n")
	switch q {
	case QuoteAuto, QuoteDouble:
		if hasNL {
			if err := tripleRepresentable(s, '"'); err != nil {
				return "", 0, false, err
			}
			return s, TokTripleDouble, true, nil
		}
		return renderDouble(s), TokDouble, false, nil
	case QuoteSingle:
		if hasNL {
			if err := tripleRepresentable(s, '\''); err != nil {
				return "", 0, false, err
			}
			return s, TokTripleSingle, true, nil
		}
		return "'" + strings.ReplaceAll(s, "'", "''") + "'", TokSingle, false, nil
	case QuoteTripleDouble:
		if err := tripleRepresentable(s, '"'); err != nil {
			return "", 0, false, err
		}
		return s, TokTripleDouble, true, nil
	case QuoteTripleSingle:
		if err := tripleRepresentable(s, '\''); err != nil {
			return "", 0, false, err
		}
		return s, TokTripleSingle, true, nil
	}
	return "", 0, false, fmt.Errorf("ncl: unknown quote mode %d", q)
}

// tripleRepresentable rejects strings that contain their own closing
// delimiter at line start, which would make the verbatim literal ambiguous.
func tripleRepresentable(s string, q byte) error {
	closer := string([]byte{q, q, q})
	if !strings.Contains(s, closer) {
		return nil
	}
	return fmt.Errorf("ncl: string contains %s and cannot be represented as a triple-quoted literal", closer)
}

func renderDouble(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// multilineLines builds the physical line contents (no EOL attached) for a
// triple-quoted value: opener line tail, verbatim content lines, closer line.
func multilineLines(indent, gap, raw string, kind TokenKind) []string {
	q := byte('"')
	if kind == TokTripleSingle {
		q = '\''
	}
	opener := string([]byte{q, q, q})
	var out []string
	out = append(out, gap+opener)
	body := raw
	lines := splitForMultiline(body)
	out = append(out, lines...)
	out = append(out, indent+opener)
	return out
}

func splitForMultiline(s string) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}
