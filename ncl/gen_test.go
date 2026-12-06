package ncl

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
)

// genConfig builds a random but always-valid NCL document with a controlled
// vocabulary, then returns the document text together with a description of
// every path it contains, so tests can target real nodes.
type genConfig struct {
	text        string
	scalarPaths []string // paths ending in scalar entries
	listPaths   []string // paths ending in list blocks
	listSizes   map[string]int
	model       map[string]any
}

type genStyle struct {
	indent  string // one indent step
	sep     string
	gap     string
	crlf    bool
	trailNL bool
}

var genWords = []string{
	"canteen", "window", "noodle", "salt", "chef", "menu", "quota", "stove",
	"rice", "soup", "token", "oven", "lunch", "bread", "spice", "dough",
}
var genComments = []string{
	"# 临时改成这个,等月底恢复",
	"// 张师傅让加的",
	"# 2023-07-11 上线",
	"# 注意:别删",
	"// deprecated, kept for rollback",
	"# 与街道平台对齐",
}

func genStyleFor(r *rand.Rand) genStyle {
	st := genStyle{sep: ":", gap: " ", trailNL: true}
	switch r.Intn(3) {
	case 0:
		st.indent = "  "
	case 1:
		st.indent = "    "
	case 2:
		st.indent = "\t"
	}
	if r.Intn(4) == 0 {
		st.sep = "="
	}
	if r.Intn(3) == 0 {
		st.gap = "  "
	}
	st.crlf = r.Intn(3) == 0
	return st
}

func (s genStyle) eol() string {
	if s.crlf {
		return "\r\n"
	}
	return "\n"
}

type genBuilder struct {
	r           *rand.Rand
	st          genStyle
	sb          strings.Builder
	model       map[string]any
	scalarPaths []string
	listPaths   []string
	listSizes   map[string]int
}

func (g *genBuilder) line(indent int, text string) {
	for i := 0; i < indent; i++ {
		g.sb.WriteString(g.st.indent)
	}
	g.sb.WriteString(text)
	g.sb.WriteString(g.st.eol())
}

func (g *genBuilder) maybeComment(indent int, chance float64) {
	if g.r.Float64() < chance {
		g.line(indent, genComments[g.r.Intn(len(genComments))])
	}
}

func (g *genBuilder) maybeBlank(chance float64) {
	if g.r.Float64() < chance {
		g.sb.WriteString(g.st.eol())
	}
}

func (g *genBuilder) genKey() string {
	return genWords[g.r.Intn(len(genWords))] + "-" + itoa(g.r.Intn(9999))
}

func (g *genBuilder) genScalar() (string, any) {
	switch g.r.Intn(6) {
	case 0:
		n := g.r.Int63n(10000)
		return itoa(int(n)), n
	case 1:
		f := float64(g.r.Intn(1000)) / 10
		return fmt.Sprintf("%.1f", f), f
	case 2:
		b := g.r.Intn(2) == 0
		if b {
			return "true", true
		}
		return "false", false
	case 3:
		return "null", nil
	case 4:
		s := genWords[g.r.Intn(len(genWords))]
		q := []string{`"` + s + `"`, `'` + s + `'`}[g.r.Intn(2)]
		return q, s
	default:
		// bare string
		s := genWords[g.r.Intn(len(genWords))]
		return s, s
	}
}

// genBlock emits a block at the given indent depth and records the model.
// Key uniqueness is enforced for the whole subtree so generated paths resolve
// unambiguously during edit tests.
func (g *genBuilder) genBlock(indent int, m map[string]any, path string, depth int) {
	n := 2 + g.r.Intn(4)
	used := map[string]bool{}
	for i := 0; i < n; i++ {
		g.maybeBlank(0.25)
		g.maybeComment(indent, 0.5)
		key := g.genKey()
		for used[key] {
			key = g.genKey()
		}
		used[key] = true
		childPath := joinPath(path, key)
		roll := g.r.Intn(10)
		switch {
		case depth < 3 && roll < 2:
			// nested map
			g.line(indent, key+g.st.sep)
			child := map[string]any{}
			m[key] = child
			g.genBlock(indent+1, child, childPath, depth+1)
		case depth < 3 && roll < 4:
			// list
			sz := 1 + g.r.Intn(4)
			g.line(indent, key+g.st.sep)
			g.genList(indent+1, sz, childPath, used)
			m[key] = []any{} // marker; exact values checked separately
			g.listPaths = append(g.listPaths, childPath)
			g.listSizes[childPath] = sz
		default:
			raw, val := g.genScalar()
			text := key + g.st.sep + g.st.gap + raw
			if g.r.Intn(2) == 0 {
				text += "  " + genComments[g.r.Intn(len(genComments))]
			}
			g.line(indent, text)
			m[key] = val
			g.scalarPaths = append(g.scalarPaths, childPath)
		}
	}
}

func (g *genBuilder) genList(indent, size int, path string, used map[string]bool) {
	for i := 0; i < size; i++ {
		g.maybeBlank(0.2)
		g.maybeComment(indent, 0.4)
		if g.r.Intn(4) == 0 {
			// block item
			g.line(indent, "-")
			cIndent := indent + 1
			for k := 0; k < 1+g.r.Intn(2); k++ {
				key := g.genKey()
				for used[key] {
					key = g.genKey()
				}
				used[key] = true
				raw, _ := g.genScalar()
				g.line(cIndent, key+g.st.sep+g.st.gap+raw)
			}
		} else {
			raw, _ := g.genScalar()
			text := "- " + raw
			if g.r.Intn(3) == 0 {
				text += "  " + genComments[g.r.Intn(len(genComments))]
			}
			g.line(indent, text)
		}
	}
}

// GenerateRandomConfig returns a randomized valid NCL document plus metadata.
func GenerateRandomConfig(seed int64) genConfig {
	r := rand.New(rand.NewSource(seed))
	st := genStyleFor(r)
	g := &genBuilder{
		r:         r,
		st:        st,
		model:     map[string]any{},
		listSizes: map[string]int{},
	}
	g.genBlock(0, g.model, "", 0)
	text := g.sb.String()
	if !st.trailNL || r.Intn(5) == 0 {
		text = strings.TrimRight(text, "\r\n")
	}
	// Same key can be regenerated in sibling blocks; de-duplicate path lists
	// so edit generators only target paths that are unique in the tree.
	g.scalarPaths = uniqueStrings(g.scalarPaths)
	g.listPaths = uniqueStrings(g.listPaths)
	return genConfig{
		text:        text,
		scalarPaths: g.scalarPaths,
		listPaths:   g.listPaths,
		listSizes:   g.listSizes,
		model:       g.model,
	}
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// genEdit is one planned operation against a generated document.
type genEdit struct {
	kind   string // set | delete | list-insert | list-remove
	path   string
	value  any
	index  int
	policy CommentPolicy
}

// GenerateEdits builds a batch of edits that remain internally consistent:
// deleted paths are not edited again, list indexes stay in range by tracking
// live sizes, inserted scalars use simple unique values.
func GenerateEdits(seed int64, cfg genConfig, maxEdits int) []genEdit {
	r := rand.New(rand.NewSource(seed + 777))
	var edits []genEdit
	dead := map[string]bool{}
	liveSize := map[string]int{}
	for k, v := range cfg.listSizes {
		liveSize[k] = v
	}
	n := 1 + r.Intn(maxEdits)
	for i := 0; i < n; i++ {
		switch r.Intn(4) {
		case 0, 1:
			if len(cfg.scalarPaths) == 0 {
				continue
			}
			path := cfg.scalarPaths[r.Intn(len(cfg.scalarPaths))]
			if dead[path] {
				continue
			}
			edits = append(edits, genEdit{
				kind:  "set",
				path:  path,
				value: "edited-" + itoa(int(r.Int63n(1<<30))),
			})
		case 2:
			if len(cfg.scalarPaths) == 0 {
				continue
			}
			path := cfg.scalarPaths[r.Intn(len(cfg.scalarPaths))]
			if dead[path] {
				continue
			}
			dead[path] = true
			edits = append(edits, genEdit{
				kind:   "delete",
				path:   path,
				policy: CommentPolicy(r.Intn(2)),
			})
		default:
			if len(cfg.listPaths) == 0 {
				continue
			}
			path := cfg.listPaths[r.Intn(len(cfg.listPaths))]
			size := liveSize[path]
			if r.Intn(2) == 0 {
				idx := r.Intn(size + 1)
				edits = append(edits, genEdit{
					kind:  "list-insert",
					path:  path,
					index: idx,
					value: "item-" + itoa(int(r.Int63n(1<<30))),
				})
				liveSize[path] = size + 1
			} else if size > 0 {
				idx := r.Intn(size)
				edits = append(edits, genEdit{
					kind:   "list-remove",
					path:   path,
					index:  idx,
					policy: CommentPolicy(r.Intn(2)),
				})
				liveSize[path] = size - 1
			}
		}
	}
	return edits
}

// applyGenEdit runs one generated edit through the public API.
func applyGenEdit(src string, e genEdit) (string, error) {
	switch e.kind {
	case "set":
		return SetText(src, e.path, e.value)
	case "delete":
		return DeleteText(src, e.path, Options{Policy: e.policy})
	case "list-insert":
		return ListInsertText(src, e.path, e.index, e.value)
	case "list-remove":
		return ListRemoveText(src, e.path, e.index, Options{Policy: e.policy})
	}
	return src, fmt.Errorf("unknown edit kind %q", e.kind)
}

// modelKeys returns sorted map keys (test helper).
func modelKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func randSource(seed int64) *rand.Rand { return rand.New(rand.NewSource(seed)) }
