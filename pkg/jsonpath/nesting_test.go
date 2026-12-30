package jsonpath

import (
	"fmt"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/pb33f/go-yaml"
	"github.com/pb33f/jsonpath/pkg/jsonpath/config"
)

type dialect struct {
	name     string
	options  []config.Option
	spectral bool
}

var dialects = []dialect{
	{name: "default"},
	{name: "strict", options: []config.Option{config.WithStrictRFC9535()}},
	{name: "lazy", options: []config.Option{config.WithLazyContextTracking()}},
	{name: "spectral", options: []config.Option{config.WithSpectralCompatibility()}, spectral: true},
	{name: "spectral lazy", options: []config.Option{config.WithSpectralCompatibility(), config.WithLazyContextTracking()}, spectral: true},
}

func nested(open, core, end string, depth int) string {
	return strings.Repeat(open, depth) + core + strings.Repeat(end, depth)
}

// compileWithin fails the test when compiling takes longer than ten seconds, and
// does not wait for the end of it: work that multiplies with every level would
// not finish at all.
func compileWithin(t *testing.T, expression string, options ...config.Option) (*JSONPath, error) {
	t.Helper()
	type compiled struct {
		path *JSONPath
		err  error
	}
	done := make(chan compiled, 1)
	go func() {
		path, err := NewPath(expression, options...)
		done <- compiled{path, err}
	}()
	select {
	case result := <-done:
		return result.path, result.err
	case <-time.After(10 * time.Second):
		t.Fatalf("still compiling %.60s... after ten seconds", expression)
		return nil, nil
	}
}

func parseDocument(t testing.TB, source string) *yaml.Node {
	t.Helper()
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(source), &document); err != nil {
		t.Fatal(err)
	}
	return &document
}

func TestNestedFunctionsCompileInLinearTime(t *testing.T) {
	const depth = 200
	calls := map[string]string{
		"length": "$[?" + nested("length(", "@.a", ")", depth) + " == 1]",
		"count":  "$[?" + nested("count(", "@.a", ")", depth) + " == 1]",
		"value":  "$[?" + nested("value(", "@.a", ")", depth) + " == 1]",
		"match":  "$[?" + nested("match(", "@.a", ", 'x')", depth) + "]",
		"search": "$[?" + nested("search(", "@.a", ", 'x')", depth) + "]",
		"second": "$[?" + nested("match('x', ", "@.a", ")", depth) + "]",
	}
	for name := range typeSelectorFunctionMap {
		calls[name] = "$[?" + nested(name+"(", "@.a", ")", depth) + "]"
	}
	for _, dialect := range dialects {
		for name, expression := range calls {
			t.Run(dialect.name+"/"+name, func(t *testing.T) {
				path, err := compileWithin(t, expression, dialect.options...)
				if err != nil {
					t.Fatal(err)
				}
				if path.String() != expression {
					t.Fatalf("compiled to %s", path.String())
				}
				path.Query(parseDocument(t, "[{a: x}, {a: 1}, {b: 1}]"))
			})
		}
	}
}

func TestNestedFunctionsStillEvaluate(t *testing.T) {
	document := parseDocument(t, "[{a: 1}, {a: 2}, {b: 1}]")
	path, err := compileWithin(t, "$[?"+nested("value(", "@.a", ")", 200)+" == 2]")
	if err != nil {
		t.Fatal(err)
	}
	result := path.Query(document)
	if len(result) != 1 || result[0] != document.Content[0].Content[1] {
		t.Fatalf("selected %d nodes, want the second item alone", len(result))
	}
}

func TestNestedFiltersCompileInLinearTime(t *testing.T) {
	const depth = 200
	for _, dialect := range dialects {
		for name, expression := range map[string]string{
			"relative":              "$" + nested("[?@", ".a", "]", depth),
			"absolute":              "$" + nested("[?$", ".a", "]", depth),
			"compared":              "$[?" + nested("@[?", "@.a", "] == 1", depth) + "]",
			"function and filter":   "$" + nested("[?isNull(@", ".a", ")]", depth),
			"function, parentheses": "$[?" + nested("isNull((", "@.a", "))", depth) + "]",
		} {
			t.Run(dialect.name+"/"+name, func(t *testing.T) {
				path, err := compileWithin(t, expression, dialect.options...)
				if dialect.spectral && !strings.HasPrefix(name, "function") {
					// The Spectral dialect has no filters inside a query, but
					// has to say so without delay.
					if err == nil {
						t.Fatal("expected an error")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if path.functions != nil || path.filters != nil {
					t.Fatal("a compiled path should not hold on to what the parser remembered")
				}
			})
		}
	}
}

func TestBrokenNestedPathsFailInLinearTime(t *testing.T) {
	const depth = 200
	for _, dialect := range dialects {
		for _, expression := range []string{
			"$[?" + nested("length(", "", ")", depth) + " == 1]",
			"$[?" + nested("length(", "@.a, 1", ")", depth) + " == 1]",
			"$[?" + nested("length(", "@.a", ")", depth) + " == ]",
			"$[?" + nested("match(", "@.a", ")", depth) + "]",
			"$[?" + nested("isNull(", "1 @"+strings.Repeat(".a", 20000), ")", depth) + "]",
			"$" + nested("[?@", ".", "]", depth),
		} {
			if _, err := compileWithin(t, expression, dialect.options...); err == nil {
				t.Errorf("%s: expected an error for %.60s", dialect.name, expression)
			}
		}
	}
}

func TestNestingLimit(t *testing.T) {
	// As deep as the paths, so that nested filters are evaluated all the way in.
	document := parseDocument(t, nested("[", "1", "]", maxNesting+10))
	for name, build := range map[string]func(depth int) string{
		"parentheses": func(depth int) string { return "$[?" + nested("(", "@.a == 1", ")", depth-1) + "]" },
		"negations":   func(depth int) string { return "$[?" + strings.Repeat("!", depth-1) + "@.a]" },
		"functions":   func(depth int) string { return "$[?" + nested("isNull(", "@.a", ")", depth-1) + "]" },
		"filters":     func(depth int) string { return "$" + nested("[?@", "", "]", depth) },
		"mixed":       func(depth int) string { return "$" + nested("[?!isNull((@", ".a", "))]", (depth+3)/4) },
	} {
		for _, dialect := range dialects {
			if dialect.spectral && name == "filters" {
				continue
			}
			t.Run(dialect.name+"/"+name, func(t *testing.T) {
				path, err := compileWithin(t, build(maxNesting), dialect.options...)
				if err != nil {
					t.Fatalf("%d levels should compile: %.120s", maxNesting, err)
				}
				path.Query(document)
				if path.String() == "" {
					t.Fatal("expected the path to be written out")
				}
				_, err = compileWithin(t, build(maxNesting+1), dialect.options...)
				want := fmt.Sprintf("nested more than %d levels deep", maxNesting)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("%d levels: got %.120v, want %q", maxNesting+1, err, want)
				}
			})
		}
	}
}

func TestVeryDeepPathsAreRefused(t *testing.T) {
	// Three million parentheses used to end the process: running out of stack
	// cannot be recovered from.
	const deepest = 3_000_000
	const deep = 300_000
	for name, expression := range map[string]string{
		"parentheses":        "$[?" + nested("(", "@.a==1", ")", deepest) + "]",
		"negations":          "$[?" + strings.Repeat("!", deepest) + "@.a]",
		"negated groups":     "$[?" + nested("!(", "@.a==1", ")", deep) + "]",
		"filters":            "$" + nested("[?@", ".a", "]", deep),
		"absolute filters":   "$" + nested("[?$", ".a", "]", deep),
		"filters in groups":  "$" + nested("[?(@", ".a", ")]", deep),
		"arrays":             "$" + nested("[", "0", "]", deep),
		"arrays in a filter": "$[?@" + nested("[", "0", "]", deep) + "]",
		"open brackets":      "$" + strings.Repeat("[", deep),
		"open parentheses":   "$[?" + strings.Repeat("(", deep),
		"length":             "$[?" + nested("length(", "@.a", ")", deep) + "==1]",
		"match":              "$[?" + nested("match(", "@.a", ",'x')", deep) + "]",
		"isNull":             "$[?" + nested("isNull(", "@.a", ")", deep) + "]",
	} {
		for _, dialect := range []dialect{dialects[0], dialects[4]} {
			t.Run(dialect.name+"/"+name, func(t *testing.T) {
				if _, err := NewPath(expression, dialect.options...); err == nil {
					t.Fatal("expected an error")
				}
			})
		}
	}
}

// A chain of && or || is not nesting, and has no limit, so neither evaluating it
// nor writing it out may use stack for every operand.
func TestLongChainsDoNotRecurse(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	const operands = 300_000
	document := parseDocument(t, "[{a: 1}, {b: 1}]")
	for _, dialect := range []dialect{dialects[0], dialects[4]} {
		for _, expression := range []string{
			"$[?" + strings.Repeat("@.c || ", operands) + "@.a]",
			"$[?" + strings.Repeat("@.a && ", operands) + "@.a]",
			"$[?" + strings.Repeat("!(@.c) && ", operands) + "@.a]",
		} {
			path, err := NewPath(expression, dialect.options...)
			if err != nil {
				t.Fatalf("%s: %.120s", dialect.name, err)
			}
			if got := len(path.Query(document)); got != 1 {
				t.Errorf("%s: %.20s selected %d nodes, want 1", dialect.name, expression, got)
			}
			if path.String() != expression {
				t.Errorf("%s: %.20s was not written out as it was read", dialect.name, expression)
			}
		}
	}
}

// Failing to read a literal or a function used to quote the whole path each time.
func TestLongFiltersCompileInLinearTime(t *testing.T) {
	for _, dialect := range dialects {
		expression := "$[?" + strings.Repeat("length(@.b) == 1 || ", 10_000) + "@.a]"
		if _, err := compileWithin(t, expression, dialect.options...); err != nil {
			t.Fatalf("%s: %.120s", dialect.name, err)
		}
	}
}

func TestSpectralChainOrder(t *testing.T) {
	// @.n.match(...) is invalid for a number, which ends a chain with no match
	// unless an earlier operand has already decided it.
	document := parseDocument(t, "[{n: 1, yes: true, no: false}]")
	for filter, want := range map[string]int{
		`@.yes || @.n.match(/x/) || @.yes`:           1,
		`@.no || @.n.match(/x/) || @.yes`:            0,
		`@.no || @.no || @.yes`:                      1,
		`@.yes && @.yes && @.no`:                     0,
		`@.no && @.n.match(/x/) || @.yes`:            1,
		`@.yes && @.n.match(/x/) || @.yes`:           0,
		`@.no || @.yes && @.yes && !@.no`:            1,
		`!(@.no || @.no || @.yes) || !(@.no && @.n)`: 1,
	} {
		path, err := NewPath("$[?("+filter+")]", config.WithSpectralCompatibility())
		if err != nil {
			t.Fatal(err)
		}
		if got := len(path.Query(document)); got != want {
			t.Errorf("%s selected %d, want %d", filter, got, want)
		}
		if path.String() != "$[?("+filter+")]" {
			t.Errorf("%s was written out as %s", filter, path.String())
		}
	}
}

// These paths depend on the order in which the parser tries the alternatives, and
// on each failed attempt leaving nothing behind.
func TestAlternativeReadings(t *testing.T) {
	for expression, want := range map[string]string{
		"$[?!(@.a == 1)]":                "$[?!(@.a == 1)]",
		"$[?!!(@.a == 1)]":               "$[?(@.a == 1)]",
		"$[?@[?!(@.a == 1)]]":            "$[?@[?!(@.a == 1)]]",
		"$[?@[?!!(@.a == 1)] == 1]":      "$[?@[?(@.a == 1)] == 1]",
		"$[?isNull(!(@.a == 1))]":        "$[?isNull(!(@.a == 1))]",
		"$[?isNull(match(@.a, 'x'))]":    "$[?isNull(match(@.a, 'x'))]",
		"$[?length((length(@.a))) == 1]": "",
		"$[?(length(1 @.a == 1))]":       "",
		"$[?length(@.a)]":                "",
		"$[?match(@.a, 'x') == true]":    "",
	} {
		path, err := NewPath(expression)
		if want == "" {
			if err == nil {
				t.Errorf("%s compiled to %s, want an error", expression, path)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", expression, err)
		} else if path.String() != want {
			t.Errorf("%s compiled to %s, want %s", expression, path, want)
		}
	}
}

func TestParseErrorText(t *testing.T) {
	_, err := NewPath("$[?length(@.a)]")
	want := `Error at line 1, column 3: could not parse query: expected either testExpr [err: Error at line 1, column 14: length function must be compared
$[?length(@.a)]
              ^
] or comparisonExpr: [err: Error at line 1, column 14: expected comparison operator
$[?length(@.a)]
              ^
]
$[?length(@.a)]
   ^.....
`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
}

func BenchmarkNestedCompilation(b *testing.B) {
	for _, depth := range []int{1, 5, 10, 200} {
		for name, expression := range map[string]string{
			"length": "$[?" + nested("length(", "@.a", ")", depth) + "==1]",
			"match":  "$[?" + nested("match(", "@.a", ",'x')", depth) + "]",
			"filter": "$" + nested("[?@", ".a", "]", depth),
		} {
			b.Run(fmt.Sprintf("%s/%d", name, depth), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if _, err := NewPath(expression); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
