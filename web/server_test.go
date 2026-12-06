package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	return NewServer(StaticFS())
}

func postJSON(t *testing.T, h http.Handler, path string, body any) (int, map[string]any) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("bad JSON %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

func TestServeIndex(t *testing.T) {
	h := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("index status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "NCL") {
		t.Fatal("index page missing title")
	}
}

func TestAPIApplyPreservesCommentAndTightDiff(t *testing.T) {
	h := newTestServer(t)
	src := "a: 1 # keep\nb: 2\n"
	code, out := postJSON(t, h, "/api/apply", map[string]any{
		"source": src,
		"edits":  []map[string]any{{"op": "set", "path": "a", "value": 9}},
	})
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, out["error"])
	}
	if !strings.Contains(out["result"].(string), "a: 9 # keep") {
		t.Fatalf("comment not preserved: %v", out["result"])
	}
	stats := out["stats"].(map[string]any)
	if stats["changed"].(float64) != 2 {
		t.Fatalf("changed lines = %v, want 2", stats["changed"])
	}
	if out["theoretical_min"].(float64) != 2 {
		t.Fatalf("theoretical min wrong: %v", out["theoretical_min"])
	}
}

func TestAPIPatchRoundTrip(t *testing.T) {
	h := newTestServer(t)
	code, out := postJSON(t, h, "/api/patch", map[string]any{
		"old": "a: 1\nb: 2\n", "new": "a: 9\nb: 2\n",
	})
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, out["error"])
	}
	if out["apply_matches"] != true || out["revert_matches"] != true {
		t.Fatalf("patch round-trip flags: %v", out)
	}
}

func TestAPIDefaultsClassification(t *testing.T) {
	h := newTestServer(t)
	code, out := postJSON(t, h, "/api/defaults", map[string]any{
		"explicit": "a: 1\nb: 2\n", "default": "a: 1\nc: 3\n",
	})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	rows := out["rows"].([]any)
	status := map[string]string{}
	for _, r := range rows {
		row := r.(map[string]any)
		status[row["path"].(string)] = row["status"].(string)
	}
	want := map[string]string{
		"a": "explicit-equal", "b": "extra", "c": "default",
	}
	for k, v := range want {
		if status[k] != v {
			t.Fatalf("%s: got %s want %s", k, status[k], v)
		}
	}
}

func TestAPIRejectsBadConfig(t *testing.T) {
	h := newTestServer(t)
	code, out := postJSON(t, h, "/api/parse", map[string]any{"source": "no separator here"})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("want 422, got %d", code)
	}
	if _, ok := out["error"]; !ok {
		t.Fatal("expected error message")
	}
}
