package jsonpath

import (
	"strings"
	"testing"
)

func TestNegationAppliesToTheNextTermAlone(t *testing.T) {
	document := parseDocument(t, `
- {id: 1, n: '1', a: x}
- {id: 2, n: '2', b: x}
- {id: 3, n: '3', c: x}
- {id: 4, n: '4', a: x, b: x}
- {id: 5, n: '5', a: x, c: x}
- {id: 6, n: '6', a: x, b: x, c: x}
- {id: 7, n: '7'}
`)
	for filter, want := range map[string]string{
		"!@.a":                               "2 3 7",
		"!@.a && @.b":                        "2",
		"!@.a || @.b":                        "2 3 4 6 7",
		"@.b && !@.a":                        "2",
		"@.b || !@.a && @.c":                 "2 3 4 6",
		"!@.a && !@.b":                       "3 7",
		"!@.a && !@.b && !@.c":               "7",
		"!@.a || !@.b || !@.c":               "1 2 3 4 5 7",
		"!@.a && @.b || @.c":                 "2 3 5 6",
		"!@.a || @.b && @.c":                 "2 3 6 7",
		"!(@.a) && @.b":                      "2",
		"!(@.a && @.b)":                      "1 2 3 5 7",
		"!(@.a && @.b) && @.c":               "3 5",
		"!(@.a || @.b) || @.c":               "3 5 6 7",
		"!!@.a && @.b":                       "4 6",
		"!!(@.a) && !@.b":                    "1 5",
		"!!!@.a && @.b":                      "2",
		"(!@.a && @.b) || @.c":               "2 3 5 6",
		"(!@.a) && @.b":                      "2",
		"!@['a'] && @.b":                     "2",
		"!$[0].a || @.b":                     "2 4 6",
		"!@[?@ == 'x'] || @.b":               "2 4 6 7",
		"!match(@.n, '[12]') && @.b":         "4 6",
		"!search(@.n, '[12]') || @.b":        "2 3 4 5 6 7",
		"!(@.a == 'x') && @.b == 'x'":        "2",
		"@.b == 'x' && !(@.a == 'x')":        "2",
		"!(length(@.a) == 1) && @.c":         "3",
		"count(@.*) > 2 && !@.a && @.b":      "2",
		"value(@.a) == 'x' && !@.b || !@.id": "1 5",
	} {
		// The Spectral dialect has its own reading of filters, and no nested ones.
		for _, dialect := range dialects {
			if dialect.spectral && strings.ContainsAny(filter, "?") {
				continue
			}
			path, err := NewPath("$[?"+filter+"].id", dialect.options...)
			if err != nil {
				t.Errorf("%s: %s: %v", dialect.name, filter, err)
				continue
			}
			var got []string
			for _, node := range path.Query(document) {
				got = append(got, node.Value)
			}
			if strings.Join(got, " ") != want {
				t.Errorf("%s: %s, read as %s, selected %s, want %s", dialect.name, filter, path, strings.Join(got, " "), want)
			}
			again, err := NewPath(path.String(), dialect.options...)
			if err != nil || again.String() != path.String() {
				t.Errorf("%s: %s was written out as %s, which does not read the same", dialect.name, filter, path)
			}
		}
	}
}

func TestNegationInFunctionArguments(t *testing.T) {
	document := parseDocument(t, "[{id: 1, a: x}, {id: 2, b: x}, {id: 3, a: x, b: x}]")
	// The argument is always a boolean here, so isBoolean says nothing about it:
	// value() hands it on to be compared.
	path, err := NewPath("$[?value(!@.a && @.b) == true].id")
	if err != nil {
		t.Fatal(err)
	}
	if got := path.Query(document); len(got) != 1 || got[0].Value != "2" {
		t.Fatalf("%s selected %d nodes, want the second item alone", path, len(got))
	}
}

// These used to compile with everything before the inner call left out, as
// isNull(length(@.a)) for the first.
func TestFunctionArgumentsAreNotCutShort(t *testing.T) {
	for _, dialect := range dialects {
		for _, expression := range []string{
			"$[?isNull(!length(@.a))]",
			"$[?isNull(!!length(@.a))]",
			"$[?length(!count(@.a)) == 1]",
			"$[?isNull(match(@.a, 'x') && length(@.b))]",
			"$[?isNull(match(@.a, 'x') || !value(@.b))]",
			"$[?match('x', !value(@.a))]",
		} {
			if path, err := NewPath(expression, dialect.options...); err == nil {
				t.Errorf("%s: %s compiled to %s, want an error", dialect.name, expression, path)
			}
		}
	}
	for _, expression := range []string{
		"$[?length(@root.a == 1 && length(@.b)) == 1]",
		"$[?isNull(@root.a == 1 || count(@.b))]",
	} {
		if path, err := NewPath(expression); err == nil {
			t.Errorf("%s compiled to %s, want an error", expression, path)
		}
	}
}
