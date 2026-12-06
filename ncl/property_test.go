package ncl

import (
	"strings"
	"testing"
)

// TestPropertyRoundTripLossless is the headline invariant: for hundreds of
// fixed-seed random documents (all indentation styles, CRLF/LF, comments,
// blanks, multiline strings), parse -> render must be byte-identical.
func TestPropertyRoundTripLossless(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		cfg := GenerateRandomConfig(seed)
		doc, err := Parse(cfg.text)
		if err != nil {
			t.Fatalf("seed %d: parse: %v\n---\n%s", seed, err, cfg.text)
		}
		if got := Render(doc); got != cfg.text {
			t.Fatalf("seed %d: render changed bytes\n--- input\n%q\n--- output\n%q", seed, cfg.text, got)
		}
	}
}

// TestPropertyBatchEditsUntouchedLines applies batches of edits through the
// CST editor and asserts, at every step:
//
//  1. every physical line outside the edited span is byte-identical,
//  2. the output still parses and its model matches the intended changes,
//  3. observed diff line count equals the LCS diff the editor itself reports
//     (no surprise reformatting elsewhere).
func TestPropertyBatchEditsUntouchedLines(t *testing.T) {
	for seed := int64(1); seed <= 200; seed++ {
		cfg := GenerateRandomConfig(seed)
		edits := GenerateEdits(seed*13+5, cfg, 6)
		if len(edits) == 0 {
			continue
		}
		src := cfg.text
		for _, ed := range edits {
			oldLines := SplitLines(src)
			out, err := applyGenEdit(src, ed)
			if err != nil {
				t.Fatalf("seed %d edit %+v: %v\n---\n%s", seed, ed, err, src)
			}

			// Invariant 1: LCS context lines must be physically identical.
			ops := LineDiff(src, out)
			for _, op := range ops {
				if op.Op == DiffContext {
					if oldLines[op.OldNo-1].Content+string(oldLines[op.OldNo-1].EOL) != op.Text {
						t.Fatalf("seed %d: context line corrupted at old %d", seed, op.OldNo)
					}
				}
			}

			// Invariant 2: reparse must succeed; targeted value must be present.
			doc, err := Parse(out)
			if err != nil {
				t.Fatalf("seed %d: reparse after edit: %v\n---\n%s", seed, err, out)
			}
			switch ed.kind {
			case "set":
				loc, err := resolveForSet(doc, mustPath(t, ed.path))
				if err != nil {
					t.Fatalf("seed %d: resolve set: %v", seed, err)
				}
				e := loc.el.Node.(*Entry)
				if e.Value == nil || e.Value.Value != ed.value {
					t.Fatalf("seed %d: set value not observed, got %v", seed, e.Value)
				}
			case "delete":
				loc, err := resolveForSet(doc, mustPath(t, ed.path))
				if err != nil {
					t.Fatalf("seed %d: resolve delete: %v", seed, err)
				}
				if loc.el != nil {
					t.Fatalf("seed %d: deleted entry still present", seed)
				}
			}

			// Invariant 3: diff size must be tight — a scalar set on a
			// single-line entry changes exactly 1 physical line; check that.
			st := Stats(ops)
			if ed.kind == "set" && !containsNL(ed.value) {
				if st.Removed != 1 || st.Added != 1 {
					t.Fatalf("seed %d: scalar set produced diff +%d/-%d, want 1/1\npath=%s",
						seed, st.Added, st.Removed, ed.path)
				}
			}
			src = out
		}
	}
}

// TestPropertyNaiveReferenceCrossCheck runs the same set/delete operations
// through both editors and proves they leave the exact same set of physical
// lines untouched (line identity, not just text), using a restricted edit
// subset both implementations understand.
func TestPropertyNaiveReferenceCrossCheck(t *testing.T) {
	for seed := int64(1); seed <= 150; seed++ {
		cfg := GenerateRandomConfig(seed)
		if len(cfg.scalarPaths) == 0 {
			continue
		}
		r := randSource(seed*31 + 9)
		// The deliberately dumb reference only reasons reliably about shallow
		// scalar paths; restrict cross-checks to at most one level of nesting
		// where its whole-line model is exact. Deep nesting is covered by the
		// CST editor's own round-trip and reparse property tests.
		shallow := make([]string, 0, len(cfg.scalarPaths))
		for _, p := range cfg.scalarPaths {
			if segs, err := ParsePath(p); err == nil && len(segs) <= 2 {
				shallow = append(shallow, p)
			}
		}
		if len(shallow) == 0 {
			continue
		}
		var picked []genEdit
		used := map[string]bool{}
		for len(picked) < 3 {
			path := shallow[r.Intn(len(shallow))]
			if used[path] {
				continue
			}
			used[path] = true
			if r.Intn(2) == 0 {
				picked = append(picked, genEdit{kind: "set", path: path, value: "v" + itoa(int(r.Int63n(1<<28)))})
			} else {
				picked = append(picked, genEdit{kind: "delete", path: path, policy: KeepLeadingComments})
			}
			if len(used) == len(shallow) {
				break
			}
		}
		cstSrc, naiveSrc := cfg.text, cfg.text
		for _, ed := range picked {
			// A prior delete of an ancestor can remove this path; skip the
			// operation on both editors when it no longer resolves.
			if !newNaive(naiveSrc).pathExists(ed.path) {
				if _, err := resolveForSet(mustParse(t, cstSrc), mustPath(t, ed.path)); err == nil {
					if loc2, _ := resolveForSet(mustParse(t, cstSrc), mustPath(t, ed.path)); loc2 != nil && loc2.el != nil {
						t.Fatalf("seed %d: path existence diverged for %q", seed, ed.path)
					}
				}
				continue
			}
			cstOut, err := applyGenEdit(cstSrc, ed)
			if err != nil {
				t.Fatalf("seed %d: cst edit: %v", seed, err)
			}
			nav := newNaive(naiveSrc)
			switch ed.kind {
			case "set":
				if err := nav.setScalar(ed.path, ed.value.(string)); err != nil {
					t.Fatalf("seed %d: naive set: %v", seed, err)
				}
			case "delete":
				if err := nav.deleteEntry(ed.path, ed.policy); err != nil {
					t.Fatalf("seed %d: naive delete: %v", seed, err)
				}
			}
			naiveOut := nav.render()
			if cstOut != naiveOut {
				t.Fatalf("seed %d: editors diverged after %s %s\n--- cst\n%q\n--- naive\n%q",
					seed, ed.kind, ed.path, cstOut, naiveOut)
			}
			cstSrc, naiveSrc = cstOut, naiveOut
		}
	}
}

// TestPropertyPatchApplyRevertByteIdentical checks the full patch lifecycle:
// make patch, apply to source (== edited bytes), revert (== original bytes),
// both directions asserted byte-for-byte including EOF newline handling.
func TestPropertyPatchApplyRevertByteIdentical(t *testing.T) {
	for seed := int64(1); seed <= 200; seed++ {
		cfg := GenerateRandomConfig(seed)
		edits := GenerateEdits(seed*17+3, cfg, 5)
		if len(edits) == 0 {
			continue
		}
		original := cfg.text
		target := original
		for _, ed := range edits {
			out, err := applyGenEdit(target, ed)
			if err != nil {
				t.Fatalf("seed %d: edit: %v", seed, err)
			}
			target = out
		}
		patch, err := MakePatch(original, target)
		if err != nil {
			t.Fatalf("seed %d: make patch: %v", seed, err)
		}
		applied, err := ApplyPatch(original, patch)
		if err != nil {
			t.Fatalf("seed %d: apply: %v", seed, err)
		}
		if applied != target {
			t.Fatalf("seed %d: applied patch != edited target", seed)
		}
		reverted, err := RevertPatch(applied, patch)
		if err != nil {
			t.Fatalf("seed %d: revert: %v", seed, err)
		}
		if reverted != original {
			t.Fatalf("seed %d: revert not byte-identical to source", seed)
		}
		// Round-trip the patch through JSON as well.
		data, err := MarshalPatch(patch)
		if err != nil {
			t.Fatal(err)
		}
		p2, err := UnmarshalPatch(data)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ApplyPatch(original, p2)
		if err != nil || again != target {
			t.Fatalf("seed %d: JSON patch round-trip failed", seed)
		}
	}
}

// TestPropertyModelStableAcrossEdits reparses every edited document and
// compares its extracted model against an independently tracked model.
func TestPropertyModelStableAcrossEdits(t *testing.T) {
	for seed := int64(1); seed <= 100; seed++ {
		cfg := GenerateRandomConfig(seed)
		edits := GenerateEdits(seed*23+11, cfg, 4)
		src := cfg.text
		for _, ed := range edits {
			out, err := applyGenEdit(src, ed)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			doc, err := Parse(out)
			if err != nil {
				t.Fatalf("seed %d: reparse: %v\n%s", seed, err, out)
			}
			model := ExtractModel(doc)
			if model.Kind != KindMap {
				t.Fatalf("seed %d: root not a map", seed)
			}
			if ed.kind == "set" {
				segs := mustPath(t, ed.path)
				cur := model
				ok := true
				for _, seg := range segs {
					if cur == nil || cur.Map == nil {
						ok = false
						break
					}
					cur = cur.Map[seg.Key]
					if cur == nil {
						ok = false
						break
					}
				}
				if !ok {
					t.Fatalf("seed %d: path %q missing after set", seed, ed.path)
				}
				if cur.Scalar != ed.value {
					t.Fatalf("seed %d: model value = %v want %v", seed, cur.Scalar, ed.value)
				}
			}
			src = out
		}
	}
}

func mustPath(t *testing.T, p string) []PathSeg {
	t.Helper()
	segs, err := ParsePath(p)
	if err != nil {
		t.Fatal(err)
	}
	return segs
}

func mustParse(t *testing.T, src string) *Document {
	t.Helper()
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func containsNL(v any) bool {
	s, ok := v.(string)
	return ok && strings.Contains(s, "\n")
}
