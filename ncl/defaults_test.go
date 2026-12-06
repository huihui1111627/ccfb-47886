package ncl

import "testing"

func TestCompareDefaults(t *testing.T) {
	def := `name: "default-canteen"
port: 8080
ratio: 0.5
feature:
  flag: true
  deep: "x"
`
	explicit := `name: "default-canteen"
port: 9090
extra: 1
feature:
  flag: true
`
	docD := mustParse(t, def)
	docE := mustParse(t, explicit)
	rows := CompareDefaults(docE, docD)
	byPath := map[string]ExplicitEntry{}
	for _, r := range rows {
		byPath[r.Path] = r
	}
	cases := map[string]ExplicitStatus{
		"name":         StatusExplicitEqual, // written, semantically equals default
		"port":         StatusExplicit,      // written, differs
		"extra":        StatusExtra,         // unknown to defaults
		"feature.flag": StatusExplicitEqual,
		"feature.deep": StatusDefault, // absent, default applies
	}
	for path, want := range cases {
		got, ok := byPath[path]
		if !ok {
			t.Fatalf("missing comparison row for %q", path)
		}
		if got.Status != want {
			t.Fatalf("%q: got %s want %s", path, got.Status, want)
		}
	}
	// Quote/spelling differences must not affect semantic equality.
	if byPath["name"].Status != StatusExplicitEqual {
		t.Fatalf("explicit-equal detection ignores value semantics")
	}
}

func TestCompareDefaultsNumericNormalization(t *testing.T) {
	def := "port: 8080\n"
	explicit := "port: 8080.0\n" // same number, different spelling
	rows := CompareDefaults(mustParse(t, explicit), mustParse(t, def))
	if rows[0].Status != StatusExplicitEqual {
		t.Fatalf("numeric normalization failed: %s", rows[0].Status)
	}
}
