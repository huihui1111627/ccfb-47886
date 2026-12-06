package ncl

// Value models the decoded contents of a node.
type Value struct {
	// Scalar holds the decoded scalar (nil, bool, int64, float64, string).
	// It is nil for blocks and lists.
	Scalar any
	// Map is populated for entries whose value is a nested block.
	Map map[string]*Value
	// List is populated for list blocks; each element is itself a Value
	// (scalar item or block item).
	List []*Value
	Kind ValueKind
	// Path is the dotted path of this value within the model.
	Path string
	// Explicit is always true for values produced from a real document; it
	// exists to keep the type uniform across default-comparison merges.
	Explicit bool
}

type ValueKind int

const (
	KindScalar ValueKind = iota
	KindMap
	KindList
)

// ExtractModel decodes a document into a plain data tree (comments and
// formatting are intentionally dropped).
func ExtractModel(doc *Document) *Value {
	return blockToValue(doc.Root, "")
}

func blockToValue(b *Block, path string) *Value {
	hasEntry := false
	hasItem := false
	for _, el := range b.Elements {
		switch el.Node.(type) {
		case *Entry:
			hasEntry = true
		case *Item:
			hasItem = true
		}
	}
	if hasItem && !hasEntry {
		out := &Value{Kind: KindList, Path: path, Explicit: true}
		for _, el := range b.Elements {
			it := el.Node.(*Item)
			out.List = append(out.List, nodeToValue(it, path+"[]"))
		}
		return out
	}
	out := &Value{Kind: KindMap, Path: path, Explicit: true, Map: map[string]*Value{}}
	for _, el := range b.Elements {
		e := el.Node.(*Entry)
		childPath := joinPath(path, e.Key)
		out.Map[e.Key] = entryToValue(e, childPath)
	}
	return out
}

func entryToValue(e *Entry, path string) *Value {
	if e.Child != nil {
		return blockToValue(e.Child, path)
	}
	v := &Value{Kind: KindScalar, Path: path, Explicit: true}
	if e.Value != nil {
		v.Scalar = e.Value.Value
	}
	return v
}

func nodeToValue(it *Item, path string) *Value {
	if it.Child != nil {
		return blockToValue(it.Child, path)
	}
	v := &Value{Kind: KindScalar, Path: path, Explicit: true}
	if it.Value != nil {
		v.Scalar = it.Value.Value
	}
	return v
}

func joinPath(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

// ExplicitEntry records one path's status relative to the defaults.
type ExplicitEntry struct {
	Path   string
	Status ExplicitStatus
	// ExplicitValue / DefaultValue carry decoded scalars; blocks and lists
	// compare structurally and leave these nil.
	ExplicitValue any
	DefaultValue  any
}

type ExplicitStatus string

const (
	StatusExplicit      ExplicitStatus = "explicit"       // present, differs from default
	StatusExplicitEqual ExplicitStatus = "explicit-equal" // present, semantically equals default
	StatusDefault       ExplicitStatus = "default"        // absent, default applies
	StatusExtra         ExplicitStatus = "extra"          // present in file, unknown to defaults
)

// CompareDefaults walks the explicit document and the default document and
// reports the status of every path. Comparison is semantic: comments, quote
// style, indentation and number spelling are ignored.
func CompareDefaults(explicitDoc, defaultDoc *Document) []ExplicitEntry {
	exp := ExtractModel(explicitDoc)
	def := ExtractModel(defaultDoc)
	var out []ExplicitEntry
	compareValues(exp, def, "", &out)
	return out
}

func compareValues(exp, def *Value, path string, out *[]ExplicitEntry) {
	switch {
	case exp == nil && def == nil:
		return
	case exp == nil:
		collectDefault(def, path, out)
		return
	case def == nil:
		collectExtra(exp, path, out)
		return
	}
	if exp.Kind != def.Kind {
		*out = append(*out, ExplicitEntry{Path: path, Status: StatusExplicit})
		return
	}
	switch exp.Kind {
	case KindScalar:
		st := StatusExplicit
		if scalarEqual(exp.Scalar, def.Scalar) {
			st = StatusExplicitEqual
		}
		*out = append(*out, ExplicitEntry{
			Path: path, Status: st,
			ExplicitValue: exp.Scalar, DefaultValue: def.Scalar,
		})
	case KindMap:
		// Explicit keys first, in the explicit document's order.
		for _, k := range mapKeysInOrder(exp) {
			childPath := joinPath(path, k)
			if dv, ok := def.Map[k]; ok {
				compareValues(exp.Map[k], dv, childPath, out)
			} else {
				collectExtra(exp.Map[k], childPath, out)
			}
		}
		for _, k := range mapKeysInOrder(def) {
			if _, ok := exp.Map[k]; !ok {
				collectDefault(def.Map[k], joinPath(path, k), out)
			}
		}
	case KindList:
		*out = append(*out, ExplicitEntry{Path: path, Status: StatusExplicit})
		n := len(exp.List)
		if len(def.List) > n {
			n = len(def.List)
		}
		for i := 0; i < n; i++ {
			childPath := fmtIndex(path, i)
			var e, d *Value
			if i < len(exp.List) {
				e = exp.List[i]
			}
			if i < len(def.List) {
				d = def.List[i]
			}
			compareValues(e, d, childPath, out)
		}
	}
}

func collectDefault(v *Value, path string, out *[]ExplicitEntry) {
	switch v.Kind {
	case KindScalar:
		*out = append(*out, ExplicitEntry{Path: path, Status: StatusDefault, DefaultValue: v.Scalar})
	case KindMap:
		for _, k := range mapKeysInOrder(v) {
			collectDefault(v.Map[k], joinPath(path, k), out)
		}
	case KindList:
		for i, item := range v.List {
			collectDefault(item, fmtIndex(path, i), out)
		}
	}
}

func collectExtra(v *Value, path string, out *[]ExplicitEntry) {
	switch v.Kind {
	case KindScalar:
		*out = append(*out, ExplicitEntry{Path: path, Status: StatusExtra, ExplicitValue: v.Scalar})
	case KindMap:
		for _, k := range mapKeysInOrder(v) {
			collectExtra(v.Map[k], joinPath(path, k), out)
		}
	case KindList:
		for i, item := range v.List {
			collectExtra(item, fmtIndex(path, i), out)
		}
	}
}

func mapKeysInOrder(v *Value) []string {
	keys := make([]string, 0, len(v.Map))
	for k := range v.Map {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}

func fmtIndex(path string, i int) string {
	if path == "" {
		return "[" + itoa(i) + "]"
	}
	return path + "[" + itoa(i) + "]"
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	neg := i < 0
	if neg {
		i = -i
	}
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		b[pos] = '-'
	}
	return string(b[pos:])
}

// scalarEqual compares decoded scalar values, normalizing int/float numbers.
func scalarEqual(a, b any) bool {
	if an, aok := numberFloat(a); aok {
		if bn, bok := numberFloat(b); bok {
			return an == bn
		}
	}
	return a == b
}

func numberFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case int:
		return float64(n), true
	}
	return 0, false
}
