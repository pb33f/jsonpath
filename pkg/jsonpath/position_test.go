package jsonpath

import (
	"strings"
	"testing"

	"github.com/pb33f/go-yaml"
	"github.com/pb33f/jsonpath/pkg/jsonpath/config"
)

const positions = `
x: {id: 1, b: 2, l: [{id: 7, b: 1}, {id: 8}]}
y: {id: 2, b: 2}
z: [{id: 3, a: {b: 1}}, {id: 4}]
`

func ids(t *testing.T, expression string, options ...config.Option) string {
	t.Helper()
	var got []string
	for _, node := range compile(t, expression, options...).Query(parseDocument(t, positions)) {
		got = append(got, node.Value)
	}
	return strings.Join(got, " ")
}

// A query inside a filter looks elsewhere in the document. The context variables
// after it are still about the node that the filter is on.
func TestQueriesInFiltersKeepThePosition(t *testing.T) {
	variables := []struct{ path, variable, want string }{
		{"$[?%].id", "@property == 'x'", "1"},
		{"$[?%].id", "@path == \"$['y']\"", "2"},
		{"$.*[?%].id", "@path == \"$['z'][1]\"", "4"},
		{"$.z[?%].id", "@index == 1", "4"},
		{"$.*[?%].id", "@parentProperty == 'z'", "3 4"},
		{"$.*.l[?%].id", "@path == \"$['x']['l'][0]\"", "7"},
		{"$.*.l[?%].id", "@parentProperty == 'l'", "7 8"},
		{"$.z[?%].id", "isArray(@parent)", "3 4"},
	}
	// None of these says no about a node with an id.
	queries := []string{
		"@.id", "@.id > 0", "count(@.*) > 0", "count(@..*) > 0", "count(@.id) == 1", "@[?@ == @]", "@..[?@ == @]", "!@.q", "!@.q.q", "length(@) > 0",
		"$.x.b == 2", "$.z[1].id == 4", "@root.x.l[0].b == 1", "$.*[?@.id]", "count($..[?@index == 0]) > 0", "$.x.l[0]^[1].id == 8",
	}
	for _, dialect := range dialects {
		if dialect.name == "strict" { // it has no context variables
			continue
		}
		for _, test := range variables {
			for _, query := range queries {
				if dialect.spectral && !strings.HasPrefix(query, "count(@") {
					continue
				}
				for _, filter := range []string{
					query + " && " + test.variable,
					test.variable + " && " + query,
					query + " && " + test.variable + " && " + query,
					"(" + query + ") && " + query + " && " + test.variable,
				} {
					expression := strings.Replace(test.path, "%", "("+filter+")", 1)
					if got := ids(t, expression, dialect.options...); got != test.want {
						t.Errorf("%s: %s selected %q, want %q", dialect.name, expression, got, test.want)
					}
				}
			}
		}
	}
}

func TestPositionInsideQueriesInFilters(t *testing.T) {
	for expression, want := range map[string]string{
		// from the node that the filter is on
		"$[?@.l[?@.b == 1 && @property == '0']].id":                       "1",
		"$[?@.l[?@.b == 1 && @path == \"$['x']['l'][0]\"]].id":            "1",
		"$[?@.l[?@.b == 1 && @parentProperty == 'l']].id":                 "1",
		"$.*[?@[?@.b && @path == \"$['z'][0]['a']\"]].id":                 "3",
		"$.*[?@.*[?@path == \"$['z'][0]['a']['b']\"]].id":                 "3",
		"$.*[?@.a.b == 1 && @[?@path == \"$['z'][0]['a']\"]].id":          "3",
		"$.z[?@[?@parentProperty == '0' && @property == 'a']].id":         "3",
		"$.z[?@[?@index == -1] && @index == 1].id":                        "4",
		"$[?@.l[?@.id == 8 && count(@.*) == 1 && @property == '1']].id":   "1",
		"$.x.l[?@.b == 1 && @parentProperty == 'l' && @property == 0].id": "",
		// up, and down again to a node that the filter comes to later
		"$.*[?count(@^^.z[?@.id]) == 2 && @path == \"$['z'][1]\"].id": "4",
		"$.*[?count(@^^.z[?@.id]) == 2 && @parentProperty == 'z'].id": "3 4",
		// from the root, whatever filter the query is in
		"$[?$.z[?@path == \"$['z'][1]\"]].id":                                      "1 2",
		"$[?count($.z[?@.id && @path == \"$['z'][1]\"]) == 1].id":                  "1 2",
		"$[?count($[?@parentProperty == '']) == 3].id":                             "1 2",
		"$.*[?count($.*[?@.id && @parentProperty == 'z']) == 2 && @index == 0].id": "3",
	} {
		for _, dialect := range dialects {
			if dialect.spectral || dialect.name == "strict" {
				continue
			}
			if got := ids(t, expression, dialect.options...); got != want {
				t.Errorf("%s: %s selected %q, want %q", dialect.name, expression, got, want)
			}
		}
	}
}

// A resolved reference puts one node in several places.
func TestPositionOfANodeInSeveralPlaces(t *testing.T) {
	document := parseDocument(t, "{m: {id: 1, k: {p: {}}}, n: {id: 2, k: {q: {}}}, o: {id: 3, k: {p: 1}}}")
	at := func(node *yaml.Node, key string) *yaml.Node {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				return node.Content[i+1]
			}
		}
		t.Fatalf("no %s", key)
		return nil
	}
	root := document.Content[0]
	*at(at(root, "n"), "k") = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "q"}, at(at(at(root, "m"), "k"), "p"),
	}}
	for expression, want := range map[string]string{
		"$[?@[?@[?@property == 'p']]].id":              "1 3",
		"$[?@[?@[?@property == 'q']]].id":              "2",
		"$[?@[?@[?@path == \"$['n']['k']['q']\"]]].id": "2",
		"$[?@[?@[?@parentProperty == 'k']]].id":        "1 2 3",
	} {
		for _, dialect := range dialects {
			if dialect.spectral || dialect.name == "strict" {
				continue
			}
			var got []string
			for _, node := range compile(t, expression, dialect.options...).Query(document) {
				got = append(got, node.Value)
			}
			if strings.Join(got, " ") != want {
				t.Errorf("%s: %s selected %q, want %q", dialect.name, expression, strings.Join(got, " "), want)
			}
		}
	}
}

func TestParentsAndPropertyNamesInFilters(t *testing.T) {
	for expression, want := range map[string]string{
		"$.x.l[?@^[1].id == 8].id":              "7 8",
		"$.x.l[?count(@^.*) == 2].id":           "7 8",
		"$.z[?isArray(@^)].id":                  "3 4",
		"$.z[?isBoolean(isArray(@^) && @^)].id": "3 4",
		"$[?$.x.b^.id == 1].id":                 "1 2",
		"$[?$.x.b^.id == @.id].id":              "1",
		"$[?count($.x.b^) == 1].id":             "1 2",
		"$[?@.b && $.z[0].a.b == 1]~":           "x y",
		"$[?@.b^~ == 'x'].id":                   "1",
		"$[?$.x.l~ == 'l'].id":                  "1 2",
		"$[?@.id && @~ == 'x' && @.b].id":       "1",
	} {
		for name, options := range map[string][]config.Option{
			"default": {config.WithPropertyNameExtension()},
			"lazy":    {config.WithPropertyNameExtension(), config.WithLazyContextTracking()},
		} {
			if got := ids(t, expression, options...); got != want {
				t.Errorf("%s: %s selected %q, want %q", name, expression, got, want)
			}
		}
	}
}

// Going up more than once from what .. selected comes to nodes that no selector has selected.
func TestParentsOfWhatDescentWentThrough(t *testing.T) {
	const document = "{id: 0, p: {id: 1, q: {id: 2, r: [{id: 3, b: 1}, {id: 4, s: {id: 5, b: 1}}]}}}"
	for expression, want := range map[string]string{
		"$..b^.id":                       "3 5",
		"$..b^^.id":                      "4", // and the sequence, which has no id
		"$..b^^^.id":                     "2",
		"$..b^^^^.id":                    "1 2",
		"$..b^^^^^.id":                   "0 1",
		"$..s.b^^^^.id":                  "2",
		"$..b^^~":                        "r", // element 4 has no name
		"$..b^~":                         "s",
		"$..b^^^~":                       "q r",
		"$..[?(@.b)]^^.id":               "2",
		"$.p..b^^^^^.id":                 "0 1",
		"$..b^^[?(@.id == 3)].id":        "3",
		"$..id[?(@.b)]^^":                "",
		"$..[?(@.b && @^^^.id == 1)].id": "3",
		"$..[?(count(@..b^^) == 1)].id":  "3 4 5",
		"$..b^^[?(@path == \"$['p']['q']['r'][0]\")].id": "3",
	} {
		for name, options := range map[string][]config.Option{
			"default": {config.WithPropertyNameExtension()},
			"lazy":    {config.WithPropertyNameExtension(), config.WithLazyContextTracking()},

			"spectral":      {config.WithSpectralCompatibility()},
			"spectral lazy": {config.WithSpectralCompatibility(), config.WithLazyContextTracking()},
		} {
			if strings.HasPrefix(name, "spectral") && strings.Contains(expression, "@^") {
				continue // a filter in the Spectral dialect cannot start by going up
			}
			var got []string
			for _, node := range compile(t, expression, options...).Query(parseDocument(t, document)) {
				got = append(got, node.Value)
			}
			if strings.Join(got, " ") != want {
				t.Errorf("%s: %s selected %q, want %q", name, expression, strings.Join(got, " "), want)
			}
		}
	}
}

// A resolved reference puts one node in several places. ^ and ~ go by the place, so
// they do not take the parent or the name of another one.
func TestParentsAndNamesOfANodeInSeveralPlaces(t *testing.T) {
	document := parseDocument(t, "{m: {id: 1, k: {a: {b: 1}}}, n: {id: 2, k: 0, l: 0}, o: [{id: 3, k: 0}]}")
	root := document.Content[0].Content
	shared := root[1].Content[3]
	root[3].Content[3], root[3].Content[5], root[5].Content[0].Content[3] = shared, shared, shared

	for expression, want := range map[string]string{
		"$.*.k^.id":                            "1 2",
		"$.*[*]~":                              "id k id k l",
		"$.*.k~":                               "k k",
		"$.n[*]~":                              "id k l",
		"$.*.k.a.b^^^.id":                      "1 2",
		"$.*.k^~":                              "m n",
		"$.o[*].k^.id":                         "3",
		"$.o[*].k^^[*].id":                     "3",
		"$.*.*.a^~":                            "k k l",
		"$.*.k^[?(@path == \"$['m']['id']\")]": "1",
		"$.*.k^[?(@path == \"$['n']['id']\")]": "2",
		"$.*[?(@.a && @^.id == 1)]~":           "k",
		"$.*[?(@.a && @^.id == 2)]~":           "k l",
		"$..k^.id":                             "1", // .. selects a node once
	} {
		for name, options := range map[string][]config.Option{
			"default": {config.WithPropertyNameExtension()},
			"lazy":    {config.WithPropertyNameExtension(), config.WithLazyContextTracking()},
		} {
			var got []string
			for _, node := range compile(t, expression, options...).Query(document) {
				got = append(got, node.Value)
			}
			if strings.Join(got, " ") != want {
				t.Errorf("%s: %s selected %q, want %q", name, expression, strings.Join(got, " "), want)
			}
		}
	}
}

func TestParentsInFunctionsInTheSpectralDialect(t *testing.T) {
	for expression, want := range map[string]string{
		"$.x.l[?(count(@^.*) == 2)].id":            "7 8",
		"$.x.l[?(count(@^^.*) == 3)].id":           "7 8",
		"$.x.l[?(count(@^.*) == 3)].id":            "",
		"$.x.l[?(@.b && count(@^.*) == 2)].id":     "7",
		"$.x.l[?(count(@^.*) == 2 && @parent)].id": "7 8",
	} {
		if got := ids(t, expression, config.WithSpectralCompatibility()); got != want {
			t.Errorf("%s selected %q, want %q", expression, got, want)
		}
	}
}

func TestMatchingAMissingMember(t *testing.T) {
	document := parseDocument(t, "[{id: 1, a: x}, {id: 2, a: y}, {id: 3, a: 1}, {id: 4, a: [x]}, {id: 5}]")
	for filter, want := range map[string]string{
		"match(@.a, 'x')":                  "1",
		"search(@.a, 'x')":                 "1",
		"!match(@.a, 'x')":                 "2 3 4 5",
		"!search(@.a, 'x')":                "2 3 4 5",
		"match(@.a, 'x') || match(@.b, 1)": "1",
		"match('x', @.a)":                  "1",
		"match('x', @.b)":                  "",
		"match(@.*, 'x')":                  "", // there are two of them, or it is a number
		"!match(@.*, 'x') && @.a == 'x'":   "1",
	} {
		for _, dialect := range dialects {
			var got []string
			for _, node := range compile(t, "$[?("+filter+")].id", dialect.options...).Query(document) {
				got = append(got, node.Value)
			}
			if strings.Join(got, " ") != want {
				t.Errorf("%s: %s selected %q, want %q", dialect.name, filter, strings.Join(got, " "), want)
			}
		}
	}
}

func TestNumbersThatDoNotFitAreRefused(t *testing.T) {
	for _, filter := range []string{
		"99999999999999999999 @.a == 1", "@.a == 99999999999999999999", "99999999999999999999", "99999999999999999999 == @.a",
		"-99999999999999999999 @.a == 1", "length(99999999999999999999 @.a) == 1", "isNumber(99999999999999999999 @.a)", "count(1e999 @.a) == 1",
	} {
		for _, dialect := range dialects {
			if dialect.spectral {
				continue // its numbers are floating point
			}
			if path, err := NewPath("$[?"+filter+"]", dialect.options...); err == nil {
				t.Errorf("%s: %s was read as %s", dialect.name, filter, path)
			}
		}
	}
}
