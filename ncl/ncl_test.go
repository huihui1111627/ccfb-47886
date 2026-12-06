package ncl

import (
	"strings"
	"testing"
)

func TestSplitJoinRoundtrip(t *testing.T) {
	cases := []string{
		"",
		"a: 1\n",
		"a: 1",
		"a: 1\r\nb: 2\r\n",
		"a: 1\r\nb: 2",
		"\n\n",
		"# c\r\n",
		"line\n\nlast",
	}
	for _, src := range cases {
		lines := SplitLines(src)
		if got := JoinLines(lines); got != src {
			t.Fatalf("split/join mismatch for %q: got %q", src, got)
		}
	}
}

const sampleDoc = `# 食堂一号配置
name: "社区一食堂"
# 营业时间
hours:
  open: "06:30"      # 早餐开始
  close: '20:00'
servers:
  - 10.0.0.1
  - 10.0.0.2          # 备用节点
  - host: db-1
    port: 5432
notice:
  """
  红烧肉周五供应
  # 这不是注释,是字符串内容
  """
ratio: 0.85
enabled: true
empty: ~
`

func TestParseRenderByteIdentical(t *testing.T) {
	doc, err := Parse(sampleDoc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := Render(doc); got != sampleDoc {
		t.Fatalf("render not byte-identical\nwant %q\n got %q", sampleDoc, got)
	}
}

func TestParseStructure(t *testing.T) {
	doc, err := Parse(sampleDoc)
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Root
	if len(root.Elements) != 7 {
		t.Fatalf("root elements = %d, want 7", len(root.Elements))
	}
	// Leading comment attached to name? No: a blank-free comment directly
	// above "name" attaches to it.
	if len(root.Elements[0].Leading) != 1 {
		t.Fatalf("name should have 1 leading comment, got %d", len(root.Elements[0].Leading))
	}
	hours := findEntry(root, "hours")
	if hours == nil {
		t.Fatal("hours missing")
	}
	hb := hours.Node.(*Entry).Child
	if hb == nil || len(hb.Elements) != 2 {
		t.Fatalf("hours child block wrong: %+v", hb)
	}
	open := findEntry(hb, "open").Node.(*Entry)
	if open.Value.Value != "06:30" || open.Comment == "" {
		t.Fatalf("open entry wrong: %+v", open)
	}
	servers := findEntry(root, "servers").Node.(*Entry).Child
	items := listItems(servers)
	if len(items) != 3 {
		t.Fatalf("servers items = %d", len(items))
	}
	if items[1].Node.(*Item).Comment == "" {
		t.Fatalf("second server trailing comment lost")
	}
	if items[2].Node.(*Item).Child == nil {
		t.Fatal("third server should be a block item")
	}
	notice := findEntry(root, "notice").Node.(*Entry)
	if notice.Value == nil || notice.Value.EndLine != notice.Line+4 {
		t.Fatalf("multiline token span wrong: %+v", notice.Value)
	}
	if !strings.Contains(notice.Value.Value.(string), "# 这不是注释") {
		t.Fatalf("multiline content not verbatim: %q", notice.Value.Value)
	}
	ratio := findEntry(root, "ratio").Node.(*Entry)
	if ratio.Value.Value != 0.85 {
		t.Fatalf("ratio decode = %v", ratio.Value.Value)
	}
}

func TestSetScalarOnlyTouchesOneLine(t *testing.T) {
	out, err := SetText(sampleDoc, "hours.open", "07:00")
	if err != nil {
		t.Fatal(err)
	}
	before := strings.Split(sampleDoc, "\n")
	after := strings.Split(out, "\n")
	if len(before) != len(after) {
		t.Fatalf("line count changed: %d -> %d", len(before), len(after))
	}
	diffLines := 0
	for i := range before {
		if before[i] != after[i] {
			diffLines++
			if i != 4 { // open is the 5th physical line (0-based 4)
				t.Fatalf("unexpected change at line %d: %q -> %q", i+1, before[i], after[i])
			}
		}
	}
	if diffLines != 1 {
		t.Fatalf("want exactly 1 changed line, got %d", diffLines)
	}
	if !strings.Contains(after[4], "# 早餐开始") {
		t.Fatalf("trailing comment lost: %q", after[4])
	}
	doc, err := Parse(out)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	v := findEntry(findEntry(doc.Root, "hours").Node.(*Entry).Child, "open").Node.(*Entry).Value
	if v.Value != "07:00" {
		t.Fatalf("new value = %v", v.Value)
	}
}

func TestSetPreservesQuoteAndSpacing(t *testing.T) {
	src := "a: \"x\"  # keep\nb = 1\n"
	out, err := SetText(src, "a", "y")
	if err != nil {
		t.Fatal(err)
	}
	want := "a: \"y\"  # keep\nb = 1\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
}

func TestSetNewKeyInheritsStyle(t *testing.T) {
	src := "root:\n  a: 1\n  b: 2\n"
	out, err := SetText(src, "root.c", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "  c: 3\n") {
		t.Fatalf("new key style wrong:\n%s", out)
	}
	if _, err := Parse(out); err != nil {
		t.Fatalf("reparse: %v", err)
	}
}

func TestSetUpsertNested(t *testing.T) {
	src := "top:\n  a: 1\n"
	// Intermediate missing -> error, must create explicitly first.
	if _, err := SetText(src, "top.new.deep", 1); err == nil {
		t.Fatal("expected error for missing intermediate")
	}
	out, err := SetText(src, "top.new", map[string]any{"deep": 1})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	nested := findEntry(findEntry(doc.Root, "top").Node.(*Entry).Child, "new").Node.(*Entry).Child
	if got := findEntry(nested, "deep").Node.(*Entry).Value.Value; got != int64(1) {
		t.Fatalf("nested value = %v", got)
	}
}

func TestDeleteCommentPolicies(t *testing.T) {
	src := "a: 1\n# note about b\nb: 2\n\n# orphan\nc: 3\n"
	// Default: keep leading comment.
	out, err := DeleteText(src, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "# note about b") {
		t.Fatalf("leading comment should be kept:\n%s", out)
	}
	// Take policy: leading comment goes, blank-bounded comment stays.
	out2, err := DeleteText(src, "b", Options{Policy: TakeLeadingComments})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out2, "# note about b") {
		t.Fatalf("leading comment should be taken:\n%s", out2)
	}
	if !strings.Contains(out2, "# orphan") {
		t.Fatalf("blank-bounded comment must survive:\n%s", out2)
	}
	// Trailing comment always goes with the node.
	src2 := "a: 1 # inline\nb: 2\n"
	out3, err := DeleteText(src2, "a")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out3, "inline") {
		t.Fatalf("trailing comment must be deleted:\n%s", out3)
	}
}

func TestListInsertRemoveAndCommentOwnership(t *testing.T) {
	src := "xs:\n  - one\n  # belongs to two\n  - two\n  - three\n"
	out, err := ListInsertText(src, "xs", 1, "one-half")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(out)
	if err != nil {
		t.Fatalf("reparse: %v\n%s", err, out)
	}
	items := listItems(findEntry(doc.Root, "xs").Node.(*Entry).Child)
	if len(items) != 4 {
		t.Fatalf("items = %d", len(items))
	}
	// The comment "# belongs to two" must still lead the "two" item.
	two := items[2]
	if two.Node.(*Item).Value.Value != "two" || len(two.Leading) != 1 {
		t.Fatalf("comment ownership broken after insert: %+v", two)
	}
	// Remove "two" with keep policy: its leading comment stays in place.
	out2, err := ListRemoveText(out, "xs", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2, "# belongs to two") {
		t.Fatalf("kept leading comment lost:\n%s", out2)
	}
	// Take policy removes it.
	out3, err := ListRemoveText(out, "xs", 2, Options{Policy: TakeLeadingComments})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out3, "# belongs to two") {
		t.Fatalf("leading comment should be taken:\n%s", out3)
	}
}

func TestCRLFPreserved(t *testing.T) {
	src := "a: 1\r\nb: 2\r\n"
	out, err := SetText(src, "a", 9)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a: 9\r\n") {
		t.Fatalf("CRLF not preserved: %q", out)
	}
	out2, err := SetText(src, "c", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2, "c: 3\r\n") {
		t.Fatalf("new line should use CRLF: %q", out2)
	}
}

func TestNoTrailingNewlinePreserved(t *testing.T) {
	src := "a: 1\nb: 2"
	out, err := SetText(src, "a", 9)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(out, "\n") {
		t.Fatalf("newline appeared at EOF: %q", out)
	}
	if out != "a: 9\nb: 2" {
		t.Fatalf("got %q", out)
	}
}

func TestMultilineStringUntouched(t *testing.T) {
	src := "msg:\n  \"\"\"\n  line1\n  line2 # not a comment\n  \"\"\"\nother: x\n"
	out, err := SetText(src, "other", "y")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	doc2, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	before := findEntry(doc.Root, "msg").Node.(*Entry).Value.Value
	after := findEntry(doc2.Root, "msg").Node.(*Entry).Value.Value
	if before != after {
		t.Fatalf("multiline content changed: %q vs %q", before, after)
	}
}

func TestReplaceWithMultiline(t *testing.T) {
	src := "note: \"short\" # tail\n"
	out, err := SetText(src, "note", "a\nb")
	if err != nil {
		t.Fatal(err)
	}
	want := "note: \"\"\"\na\nb\n\"\"\" # tail\n"
	if out != want {
		t.Fatalf("multiline replacement:\n got %q\nwant %q", out, want)
	}
	doc, err := Parse(out)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	v := findEntry(doc.Root, "note").Node.(*Entry).Value
	// Verbatim semantics: the newline before the closer is part of the body.
	if v.Value != "a\nb\n" {
		t.Fatalf("value = %q", v.Value)
	}
}
