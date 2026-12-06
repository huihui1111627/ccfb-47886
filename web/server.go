// Package web serves the single-page NCL workbench and its JSON API.
package web

import (
	"encoding/json"
	"fmt"
	"net/http"

	"canteen/ncl"
)

// Server holds no mutable state; every request is an independent transformation.
type Server struct {
	mux *http.ServeMux
}

// NewServer wires routes. staticFS is the embedded frontend directory.
func NewServer(staticFS http.FileSystem) *Server {
	s := &Server{mux: http.NewServeMux()}
	s.mux.Handle("/", http.FileServer(staticFS))
	s.mux.HandleFunc("/api/parse", handleParse)
	s.mux.HandleFunc("/api/diff", handleDiff)
	s.mux.HandleFunc("/api/apply", handleApply)
	s.mux.HandleFunc("/api/defaults", handleDefaults)
	s.mux.HandleFunc("/api/patch", handlePatch)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

type parseRequest struct {
	Source string `json:"source"`
}

type nodeJSON struct {
	Path     string     `json:"path"`
	Key      string     `json:"key,omitempty"`
	Kind     string     `json:"kind"` // scalar | map | list
	Value    any        `json:"value,omitempty"`
	Comment  string     `json:"comment,omitempty"`
	Leading  []string   `json:"leading_comments,omitempty"`
	Children []nodeJSON `json:"children,omitempty"`
	Line     int        `json:"line"`
}

func handleParse(w http.ResponseWriter, r *http.Request) {
	var req parseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	doc, err := ncl.Parse(req.Source)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	// Round-trip proof: re-render and confirm byte identity.
	rendered := ncl.Render(doc)
	writeJSON(w, http.StatusOK, map[string]any{
		"rendered":       rendered,
		"byte_identical": rendered == req.Source,
		"model":          valueToJSON(ncl.ExtractModel(doc), ""),
	})
}

func valueToJSON(v *ncl.Value, path string) nodeJSON {
	n := nodeJSON{Path: path, Line: 0}
	switch v.Kind {
	case ncl.KindScalar:
		n.Kind = "scalar"
		n.Value = v.Scalar
	case ncl.KindMap:
		n.Kind = "map"
		for k, child := range v.Map {
			n.Children = append(n.Children, valueToJSON(child, joinDotted(path, k)))
		}
	case ncl.KindList:
		n.Kind = "list"
		for i, child := range v.List {
			n.Children = append(n.Children, valueToJSON(child, fmt.Sprintf("%s[%d]", path, i)))
		}
	}
	return n
}

func joinDotted(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

// Edit is one requested modification.
type Edit struct {
	Op     string `json:"op"` // set | delete | list-insert | list-remove
	Path   string `json:"path"`
	Value  any    `json:"value,omitempty"`
	Index  int    `json:"index,omitempty"`
	Policy string `json:"policy,omitempty"` // keep-leading (default) | take-leading
	Quote  string `json:"quote,omitempty"`
}

type applyRequest struct {
	Source string `json:"source"`
	Edits  []Edit `json:"edits"`
}

func policyOf(s string) ncl.Options {
	if s == "take-leading" {
		return ncl.Options{Policy: ncl.TakeLeadingComments}
	}
	return ncl.Options{}
}

func quoteOf(s string) ncl.StringQuote {
	switch s {
	case "single":
		return ncl.QuoteSingle
	case "triple-double":
		return ncl.QuoteTripleDouble
	case "triple-single":
		return ncl.QuoteTripleSingle
	}
	return ncl.QuoteAuto
}

func handleApply(w http.ResponseWriter, r *http.Request) {
	var req applyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	src := req.Source
	for _, ed := range req.Edits {
		opts := policyOf(ed.Policy)
		opts.Quote = quoteOf(ed.Quote)
		var err error
		switch ed.Op {
		case "set":
			src, err = ncl.SetText(src, ed.Path, ed.Value, opts)
		case "delete":
			src, err = ncl.DeleteText(src, ed.Path, opts)
		case "list-insert":
			src, err = ncl.ListInsertText(src, ed.Path, ed.Index, ed.Value, opts)
		case "list-remove":
			src, err = ncl.ListRemoveText(src, ed.Path, ed.Index, opts)
		default:
			writeErr(w, http.StatusBadRequest, fmt.Errorf("unknown op %q", ed.Op))
			return
		}
		if err != nil {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("edit %q %s: %w", ed.Op, ed.Path, err))
			return
		}
	}
	// Reparse to prove structural validity, then diff against the source.
	if _, err := ncl.Parse(src); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("result failed reparse: %w", err))
		return
	}
	ops := ncl.LineDiff(req.Source, src)
	stats := ncl.Stats(ops)
	writeJSON(w, http.StatusOK, map[string]any{
		"result": src,
		"diff":   diffToJSON(ops),
		"stats": map[string]int{
			"added":     stats.Added,
			"removed":   stats.Removed,
			"changed":   stats.Changed,
			"context":   stats.Context,
			"old_total": stats.OldTotal,
			"new_total": stats.NewTotal,
		},
		"theoretical_min": theoreticalMin(req.Edits),
	})
}

// theoreticalMin estimates the smallest possible changed-line count: one
// removed + one added per scalar set, plus structural change per list/delete.
func theoreticalMin(edits []Edit) int {
	total := 0
	for _, ed := range edits {
		switch ed.Op {
		case "set":
			total += 2 // one old line out, one new line in
		case "delete", "list-remove":
			total += 1
		case "list-insert":
			total += 1
		}
	}
	return total
}

type diffLineJSON struct {
	Op    string `json:"op"`
	OldNo int    `json:"old_no"`
	NewNo int    `json:"new_no"`
	Text  string `json:"text"`
}

func diffToJSON(ops []ncl.DiffOp) []diffLineJSON {
	out := make([]diffLineJSON, len(ops))
	for i, op := range ops {
		out[i] = diffLineJSON{
			Op: string(op.Op), OldNo: op.OldNo, NewNo: op.NewNo, Text: op.Text,
		}
	}
	return out
}

type diffRequest struct {
	Old string `json:"old"`
	New string `json:"new"`
}

func handleDiff(w http.ResponseWriter, r *http.Request) {
	var req diffRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ops := ncl.LineDiff(req.Old, req.New)
	stats := ncl.Stats(ops)
	writeJSON(w, http.StatusOK, map[string]any{
		"diff":  diffToJSON(ops),
		"stats": stats,
	})
}

type defaultsRequest struct {
	Explicit string `json:"explicit"`
	Default  string `json:"default"`
}

func handleDefaults(w http.ResponseWriter, r *http.Request) {
	var req defaultsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	expDoc, err := ncl.Parse(req.Explicit)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("explicit: %w", err))
		return
	}
	defDoc, err := ncl.Parse(req.Default)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("default: %w", err))
		return
	}
	rows := ncl.CompareDefaults(expDoc, defDoc)
	type rowJSON struct {
		Path          string `json:"path"`
		Status        string `json:"status"`
		ExplicitValue any    `json:"explicit_value,omitempty"`
		DefaultValue  any    `json:"default_value,omitempty"`
	}
	out := make([]rowJSON, 0, len(rows))
	for _, x := range rows {
		out = append(out, rowJSON{
			Path: x.Path, Status: string(x.Status),
			ExplicitValue: x.ExplicitValue, DefaultValue: x.DefaultValue,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": out})
}

type patchRequest struct {
	Old string `json:"old"`
	New string `json:"new"`
}

func handlePatch(w http.ResponseWriter, r *http.Request) {
	var req patchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p, err := ncl.MakePatch(req.Old, req.New)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	// Prove both directions round-trip byte-for-byte before returning.
	applied, err := ncl.ApplyPatch(req.Old, p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("apply: %w", err))
		return
	}
	reverted, err := ncl.RevertPatch(applied, p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("revert: %w", err))
		return
	}
	data, err := ncl.MarshalPatch(p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"patch":          json.RawMessage(data),
		"apply_matches":  applied == req.New,
		"revert_matches": reverted == req.Old,
		"op_count":       len(p.Ops),
	})
}
