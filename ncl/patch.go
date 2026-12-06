package ncl

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// PatchOp is one line-level operation in a patch. The sequence of ops is a
// complete, self-locating description of the old -> new transformation:
// applying it is a single linear replay with no position guessing.
type PatchOp struct {
	// Kind is " " (context, line present in both), "+" (added) or "-" (removed).
	Kind string `json:"kind"`
	// Text is the exact physical line including its EOL.
	Text string `json:"text"`
}

// Patch is the self-describing, independently applicable artifact. The Ops
// sequence is the full LCS alignment of source and target, so a patch can be
// replayed forward (apply) or backward (revert) purely from its own contents,
// guarded by SHA256 checksums on both ends.
type Patch struct {
	Format       string    `json:"format"` // always "ncl-patch/1"
	SourceSHA    string    `json:"source_sha256"`
	TargetSHA    string    `json:"target_sha256"`
	NewlineAtEOF bool      `json:"newline_at_eof"`
	Ops          []PatchOp `json:"ops"`
}

// MakePatch builds a patch from old -> new. Both documents must be valid NCL;
// the patch itself only operates on physical lines.
func MakePatch(oldSrc, newSrc string) (*Patch, error) {
	if _, err := Parse(oldSrc); err != nil {
		return nil, fmt.Errorf("patch source parse: %w", err)
	}
	if _, err := Parse(newSrc); err != nil {
		return nil, fmt.Errorf("patch target parse: %w", err)
	}
	diff := LineDiff(oldSrc, newSrc)
	ops := make([]PatchOp, 0, len(diff))
	for _, d := range diff {
		ops = append(ops, PatchOp{Kind: string(d.Op), Text: d.Text})
	}
	return &Patch{
		Format:       "ncl-patch/1",
		SourceSHA:    sha256hex(oldSrc),
		TargetSHA:    sha256hex(newSrc),
		NewlineAtEOF: len(newSrc) > 0 && newSrc[len(newSrc)-1] == '\n',
		Ops:          ops,
	}, nil
}

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// MarshalPatch serializes the patch as indented JSON.
func MarshalPatch(p *Patch) ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

// UnmarshalPatch parses a patch JSON document.
func UnmarshalPatch(data []byte) (*Patch, error) {
	var p Patch
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if p.Format != "ncl-patch/1" {
		return nil, fmt.Errorf("patch: unsupported format %q", p.Format)
	}
	return &p, nil
}

// ApplyPatch replays the patch forward over source. Every context and removed
// line must match the source byte-for-byte in order; the reconstructed target
// is then checksum-verified, so any mismatch errors out without partial output.
func ApplyPatch(source string, p *Patch) (string, error) {
	if got := sha256hex(source); got != p.SourceSHA {
		return "", fmt.Errorf("patch: source checksum mismatch (want %s got %s)", p.SourceSHA, got)
	}
	srcLines := lineTexts(source)
	out, err := replay(srcLines, p.Ops, false)
	if err != nil {
		return "", err
	}
	if got := sha256hex(out); got != p.TargetSHA {
		return "", fmt.Errorf("patch: result checksum mismatch (want %s got %s)", p.TargetSHA, got)
	}
	return out, nil
}

// RevertPatch replays the patch backward over target, restoring exact source.
func RevertPatch(target string, p *Patch) (string, error) {
	if got := sha256hex(target); got != p.TargetSHA {
		return "", fmt.Errorf("patch: target checksum mismatch (want %s got %s)", p.TargetSHA, got)
	}
	tgtLines := lineTexts(target)
	out, err := replay(tgtLines, p.Ops, true)
	if err != nil {
		return "", err
	}
	if got := sha256hex(out); got != p.SourceSHA {
		return "", fmt.Errorf("patch: revert checksum mismatch (want %s got %s)", p.SourceSHA, got)
	}
	return out, nil
}

// replay walks the op sequence alongside the input lines. In forward mode the
// input is the source (" " and "-" lines must match it); in reverse mode the
// input is the target (" " and "+" lines must match it). Output is assembled
// from the opposite side.
func replay(input []string, ops []PatchOp, reverse bool) (string, error) {
	var b []byte
	cursor := 0
	matchKind := " "
	skipKind := "-"
	emitKind := "+"
	if reverse {
		skipKind = "+"
		emitKind = "-"
	}
	for _, op := range ops {
		switch op.Kind {
		case matchKind:
			if cursor >= len(input) || input[cursor] != op.Text {
				return "", fmt.Errorf("patch: context mismatch at input line %d", cursor+1)
			}
			b = append(b, op.Text...)
			cursor++
		case skipKind:
			if cursor >= len(input) || input[cursor] != op.Text {
				return "", fmt.Errorf("patch: removed-line mismatch at input line %d", cursor+1)
			}
			cursor++ // consume but do not emit
		case emitKind:
			b = append(b, op.Text...)
		default:
			return "", fmt.Errorf("patch: unknown op kind %q", op.Kind)
		}
	}
	if cursor != len(input) {
		return "", fmt.Errorf("patch: %d trailing input line(s) not covered", len(input)-cursor)
	}
	return string(b), nil
}

func lineTexts(src string) []string {
	ls := SplitLines(src)
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Content + string(l.EOL)
	}
	return out
}
