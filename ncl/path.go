package ncl

import (
	"fmt"
	"strconv"
	"strings"
)

// PathSeg is one segment of a dotted/bracketed path.
type PathSeg struct {
	Key   string // set for map segments
	Index int    // set for list segments
	IsIdx bool
}

// ParsePath accepts "a.b[0].c", `a["weird.key"]` and "[0].name".
func ParsePath(p string) ([]PathSeg, error) {
	var segs []PathSeg
	i := 0
	needSep := false
	for i < len(p) {
		if needSep {
			if p[i] == '.' {
				i++
				needSep = false
				continue
			}
			return nil, fmt.Errorf("ncl: bad path %q at offset %d", p, i)
		}
		switch {
		case p[i] == '.':
			i++
			continue
		case p[i] == '[':
			end := strings.IndexByte(p[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("ncl: unterminated bracket in path %q", p)
			}
			inner := p[i+1 : i+end]
			i += end + 1
			if len(inner) > 0 && (inner[0] == '"' || inner[0] == '\'') {
				v, err := decodeQuoted(inner, inner[0], 0)
				if err != nil {
					return nil, fmt.Errorf("ncl: bad quoted key in path: %w", err)
				}
				segs = append(segs, PathSeg{Key: v})
			} else {
				n, err := strconv.Atoi(strings.TrimSpace(inner))
				if err != nil || n < 0 {
					return nil, fmt.Errorf("ncl: bad list index %q", inner)
				}
				segs = append(segs, PathSeg{Index: n, IsIdx: true})
			}
			needSep = true
		default:
			// Bare key until '.' or '['.
			j := i
			for j < len(p) && p[j] != '.' && p[j] != '[' {
				j++
			}
			segs = append(segs, PathSeg{Key: p[i:j]})
			i = j
			needSep = true
		}
	}
	return segs, nil
}

// located is the result of resolving a path.
type located struct {
	block  *Block   // block containing the final node
	el     *Element // element of the final node; nil when creating
	node   Node     // convenience: el.Node
	parent *Block   // same as block; kept for readability
	// emptyListEntry is set when a list path resolves to an entry whose child
	// block has been emptied (all items removed); ListInsert recreates it.
	emptyListEntry *Entry
}

// resolve walks segs through doc. Missing intermediate blocks are reported as
// an error (the editor creates them explicitly); the final node may be absent,
// in which case block is returned with el == nil.
func resolve(doc *Document, segs []PathSeg) (*located, error) {
	block := doc.Root
	var lastEl *Element
	for si, seg := range segs {
		final := si == len(segs)-1
		if seg.IsIdx {
			items := listItems(block)
			if seg.Index > len(items) || (seg.Index == len(items) && final) {
				if final {
					return &located{block: block, parent: block}, nil
				}
				return nil, fmt.Errorf("ncl: list index %d out of range", seg.Index)
			}
			if seg.Index >= len(items) {
				return nil, fmt.Errorf("ncl: list index %d out of range", seg.Index)
			}
			lastEl = items[seg.Index]
			node := lastEl.Node
			if final {
				return &located{block: block, el: lastEl, node: node, parent: block}, nil
			}
			ch := childBlockOf(node)
			if ch == nil {
				return nil, fmt.Errorf("ncl: segment %d is not a block", seg.Index)
			}
			block = ch
			continue
		}
		el := findEntry(block, seg.Key)
		if el == nil {
			if final {
				return &located{block: block, parent: block}, nil
			}
			return nil, fmt.Errorf("ncl: key %q not found", seg.Key)
		}
		lastEl = el
		if final {
			return &located{block: block, el: el, node: el.Node, parent: block}, nil
		}
		ch := childBlockOf(el.Node)
		if ch == nil {
			return nil, fmt.Errorf("ncl: key %q is not a block", seg.Key)
		}
		block = ch
	}
	_ = lastEl
	return &located{block: block, parent: block}, nil
}

func findEntry(b *Block, key string) *Element {
	for i := range b.Elements {
		if e, ok := b.Elements[i].Node.(*Entry); ok && e.Key == key {
			return &b.Elements[i]
		}
	}
	return nil
}

// listItems returns pointers to the block's item elements in order.
func listItems(b *Block) []*Element {
	var out []*Element
	for i := range b.Elements {
		if _, ok := b.Elements[i].Node.(*Item); ok {
			out = append(out, &b.Elements[i])
		}
	}
	return out
}
