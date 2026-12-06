package ncl

import (
	"strings"
	"testing"
)

// TestCommentOwnershipCases pins down every attachment rule in SPEC.md §4
// with hand-built documents rather than random generation.
func TestCommentOwnershipCases(t *testing.T) {
	// Case 1: a same-indent comment directly above a node with no blank line
	// is that node's leading comment.
	src := "# lead\na: 1\n"
	doc := mustParse(t, src)
	a := findEntry(doc.Root, "a")
	if len(a.Leading) != 1 {
		t.Fatalf("case 1: expected 1 leading comment, got %d", len(a.Leading))
	}

	// Case 2: a blank line breaks attachment; the comment becomes block footer.
	src2 := "# orphan\n\na: 1\n"
	doc2 := mustParse(t, src2)
	a2 := findEntry(doc2.Root, "a")
	if len(a2.Leading) != 0 {
		t.Fatalf("case 2: blank must detach leading comment, got %d", len(a2.Leading))
	}
	if len(doc2.Root.Footer) == 0 {
		t.Fatalf("case 2: detached comment should be block footer")
	}

	// Case 3: a trailing comment always belongs to the node's line and dies
	// with it on delete, regardless of policy.
	src3 := "a: 1 # tail\nb: 2\n"
	out3, err := DeleteText(src3, "a", Options{Policy: KeepLeadingComments})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out3, "tail") {
		t.Fatalf("case 3: trailing comment must be deleted:\n%s", out3)
	}

	// Case 4: leading comment kept under KeepLeadingComments.
	src4 := "# keep-me\na: 1\n"
	out4, err := DeleteText(src4, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out4, "# keep-me") {
		t.Fatalf("case 4: leading comment should survive:\n%s", out4)
	}

	// Case 5: leading comment removed under TakeLeadingComments.
	out5, err := DeleteText(src4, "a", Options{Policy: TakeLeadingComments})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out5, "# keep-me") {
		t.Fatalf("case 5: leading comment should be taken:\n%s", out5)
	}

	// Case 6: a blank line protects a comment on its far side even under the
	// take policy.
	src6 := "# protected\n\na: 1\n"
	out6, err := DeleteText(src6, "a", Options{Policy: TakeLeadingComments})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out6, "# protected") {
		t.Fatalf("case 6: blank-bounded comment must survive:\n%s", out6)
	}

	// Case 7: list item comments attach to the following item at bullet indent.
	src7 := "xs:\n  # leads item two\n  - one\n  - two\n"
	doc7 := mustParse(t, src7)
	items := listItems(findEntry(doc7.Root, "xs").Node.(*Entry).Child)
	if len(items[0].Leading) != 1 {
		t.Fatalf("case 7: comment should lead the first item")
	}
	if items[0].Node.(*Item).Value.Value != "one" {
		t.Fatalf("case 7: comment attached to wrong item")
	}

	// Case 8: inserting a list element must not steal the next item's
	// leading comment.
	out8, err := ListInsertText(src7, "xs", 1, "one-half")
	if err != nil {
		t.Fatal(err)
	}
	doc8 := mustParse(t, out8)
	items8 := listItems(findEntry(doc8.Root, "xs").Node.(*Entry).Child)
	if len(items8) != 3 {
		t.Fatalf("case 8: want 3 items, got %d", len(items8))
	}
	two := items8[2].Node.(*Item)
	if two.Value.Value != "two" || len(items8[2].Leading) != 0 {
		t.Fatalf("case 8: item-two ownership wrong after insert")
	}

	// Case 9: blanks are never deleted by any remove operation.
	src9 := "a: 1\n\n\nb: 2\n"
	out9, err := DeleteText(src9, "a", Options{Policy: TakeLeadingComments})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out9, "\n") < 3 {
		t.Fatalf("case 9: blank lines must be retained:\n%q", out9)
	}

	// Case 10: a '#' inside a quoted string is not a comment and survives edits.
	src10 := `msg: "a # not a comment"
x: 1
`
	out10, err := SetText(src10, "x", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out10, `"a # not a comment"`) {
		t.Fatalf("case 10: in-string # must be untouched:\n%s", out10)
	}

	// Case 11: // is also a valid comment marker and follows the same rules.
	src11 := "// slash comment\na: 1\n"
	doc11 := mustParse(t, src11)
	if len(findEntry(doc11.Root, "a").Leading) != 1 {
		t.Fatalf("case 11: // comment should attach as leading trivia")
	}

	// Case 12: a deeper-indented comment inside a node's block is deleted
	// together with the whole node.
	src12 := "a:\n  # inner\n  b: 1\nc: 2\n"
	out12, err := DeleteText(src12, "a")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out12, "# inner") {
		t.Fatalf("case 12: inner block comment must go with node:\n%s", out12)
	}
}

// TestMultilineStringOwnership verifies triple-quoted bodies are opaque to
// the editor: comment markers and indentation inside them are never parsed or
// moved, and edits elsewhere leave every body byte intact.
func TestMultilineStringOwnership(t *testing.T) {
	src := "note:\n  \"\"\"\n  # looks like a comment\n  key: looks-like-config\n  \"\"\"\nafter: 1\n"
	doc := mustParse(t, src)
	note := findEntry(doc.Root, "note").Node.(*Entry)
	body := note.Value.Value.(string)
	if !strings.Contains(body, "# looks like a comment") {
		t.Fatalf("multiline body not verbatim: %q", body)
	}
	out, err := SetText(src, "after", 9)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "# looks like a comment") ||
		!strings.Contains(out, "key: looks-like-config") {
		t.Fatalf("multiline body altered by unrelated edit:\n%s", out)
	}
	if Render(mustParse(t, out)) != out {
		t.Fatal("edited document not round-trip stable")
	}
}
