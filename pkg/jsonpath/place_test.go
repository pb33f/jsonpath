package jsonpath

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"github.com/pb33f/go-yaml"
)

// The path in front of a filter can reach a node in any way. @path and
// @parentProperty say where it is all the same.
func TestPlacesAfterAnyPath(t *testing.T) {
	for _, dialect := range dialects {
		if dialect.name == "strict" {
			continue
		}
		for _, test := range []struct{ path, want string }{
			// after descendants
			{`$..l[?(@path == "$['x']['l'][0]")].id`, "7"},
			{`$..[?(@path == "$['x']['l'][0]")].id`, "7"},
			{`$..[?(@path == "$['z'][1]")].id`, "4"},
			{`$..*[?(@path == "$['z'][0]['a']['b']")]`, "1"},
			{`$..a[?(@path == "$['z'][0]['a']['b']")]`, "1"},
			{`$..[?(@parentProperty == 'l')].id`, "7 8"},
			{`$..l..[?(@path == "$['x']['l'][1]['id']")]`, "8"},
			{`$..['l','z'][?(@path == "$['z'][0]")].id`, "3"},

			// after several selectors
			{`$['x','y'][?(@path == "$['y']['id']")]`, "2"},
			{`$['x','y'][?(@parentProperty == 'x')]`, "1 2 "},
			{`$['x','y','x'][?(@path == "$['x']['id']")]`, "1 1"},
			{`$.z[1,0][?(@path == "$['z'][0]['id']")]`, "3"},
			{`$.z[::-1][?(@path == "$['z'][1]['id']")]`, "4"},
			{`$[*,*].l[?(@path == "$['x']['l'][1]")].id`, "8 8"},
			{`$['x'].l[0,-1][?(@path == "$['x']['l'][1]['id']")]`, "8"},

			// after another filter
			{`$[?(@property == 'x')][?(@path == "$['x']['id']")]`, "1"},
			{`$[?(@property == 'x')].l[?(@path == "$['x']['l'][0]")].id`, "7"},
			{`$[?(@.id)][?(@parentProperty == 'y')]`, "2 2"},
			{`$[?(@path == "$['z']")][?(@path == "$['z'][1]")].id`, "4"},
			{`$.z[?(@.a)][?(@path == "$['z'][0]['a']")][?(@path == "$['z'][0]['a']['b']")]`, "1"},

			// in the same brackets, which the Spectral dialect does not have
			{`$.*[?(@property == 'q'), ?(@path == "$['y']['b']")]`, "2"},
			{`$.*[?(@path == "$['y']['b']"), ?(@path == "$['y']['id']")]`, "2 2"},
			{`$.*[?(@parentProperty == 'y'), 'id']`, "1 2 2 2"},
			{`$.*['id', ?(@parentProperty == 'y')]`, "1 2 2 2"},

			// after going back up
			{`$.x.l^[?(@path == "$['x']['id']")]`, "1"},
			{`$..a^[?(@path == "$['z'][0]['id']")]`, "3"},
			{`$.x.l[0]^[?(@path == "$['x']['l'][1]")].id`, "8"},
		} {
			if dialect.spectral && strings.Contains(test.path, "), ") {
				continue
			}
			if got := ids(t, test.path, dialect.options...); got != test.want {
				t.Errorf("%s: %s selected %q, want %q", dialect.name, test.path, got, test.want)
			}
		}
	}
}

// An element that is asked for by its number names the parent only in the Spectral
// dialect, where it is a number.
func TestParentPropertyOfElements(t *testing.T) {
	for _, test := range []struct{ path, standard, spectral string }{
		{`$.z[0][?(@parentProperty == '0')].b`, "", "1"},
		{`$.z[0][?(@parentProperty === 0)].b`, "", "1"},
		{`$.z[0][?(@parentProperty === '0')].b`, "", ""},
		{`$.z[0][?(@parentProperty == 'z')].b`, "1", ""},
		{`$.x.l[-1:][?(@parentProperty === 1)]`, "", "8"},
		{`$.x.l[-1:][?(@parentProperty === '1')]`, "8", ""},
		{`$..[?(@parentProperty === 1)]`, "", "8 4"},
		{`$..[?(@parentProperty === '1')]`, "8 4", ""},
	} {
		for _, dialect := range dialects {
			if dialect.name == "strict" {
				continue
			}
			want := test.standard
			if dialect.spectral {
				want = test.spectral
			}
			if got := ids(t, test.path, dialect.options...); got != want {
				t.Errorf("%s: %s selected %q, want %q", dialect.name, test.path, got, want)
			}
		}
	}
}

// A resolved reference puts one node in several places.
func TestPlacesOfSharedNodes(t *testing.T) {
	shared := func(t *testing.T) *yaml.Node {
		document := parseDocument(t, "t: {q: {l: [{id: 5}]}, r: {l: {'0': {}}}, s: {l: [{}]}}\n")
		places := document.Content[0].Content[1].Content
		node := places[1].Content[1].Content[0]
		places[3].Content[1].Content[1] = node
		places[5].Content[1].Content[0] = node
		return document
	}
	for _, dialect := range dialects {
		if dialect.name == "strict" {
			continue
		}
		tests := map[string]int{
			`$.t.*.l.*[?(@path == "$['t']['q']['l'][0]['id']")]`:                    1,
			`$.t.*.l.*[?(@path == "$['t']['r']['l']['0']['id']")]`:                  1,
			`$.t['s','q'].l[*][?(@path == "$['t']['s']['l'][0]['id']")]`:            1,
			`$.t.*.l.*[?(@path != "$['t']['r']['l']['0']['id']")]`:                  2,
			`$.t.*.l[?(@path == "$['t']['s']['l'][0]")][?(@parentProperty != 'l')]`: 1,
		}
		if dialect.spectral {
			// What a filter said about the node as an element is not what it says
			// about the node as a member with a number for a name.
			tests[`$[?(count(@[?(count(@.l[?(count(@[?(@parentProperty === 0)]) > 0)]) > 0)]) == 2)]`] = 1
			tests[`$[?(count(@[?(count(@.l[?(count(@[?(@parentProperty === '0')]) > 0)]) > 0)]) == 1)]`] = 1
			tests[`$[?(count(@[?(count(@.l.*[?(@parentProperty === 0)]) > 0)]) == 2)]`] = 1
			tests[`$[?(count(@[?(count(@.l.*[?(@parentProperty === '0')]) > 0)]) == 1)]`] = 1
		}
		for expression, want := range tests {
			if got := len(compile(t, expression, dialect.options...).Query(shared(t))); got != want {
				t.Errorf("%s: %s selected %d nodes, want %d", dialect.name, expression, got, want)
			}
		}
	}
}

// TestPlacesOfRandomPaths compares a filter on @path or @parentProperty with
// picking the same nodes from everything that is there to filter.
func TestPlacesOfRandomPaths(t *testing.T) {
	type spot struct {
		path, parent string
		element      bool // the parent is one
	}
	random := rand.New(rand.NewSource(1))
	steps := []string{
		".a", ".b", "['a','b']", "['0']", ".*", "[*]", "[*,*]", "[0:2]", "[::-1]", "..a", "..*", "..[*]", "..['a','b']", "^",
		"[?(@.a)]", "[?(@.a), ?(@.b)]", "[?(@property != 'b')]", "[?(@path != \"$['a']\")]", "[?(@path != \"$['b'][0]\"), 'a']",
		"[?(@parentProperty != 'a')]", "[?(count(@.*) > 0)]", "[?(count(@[?(@parentProperty == 'a')]) > 0)]", "..[?(@path != \"$['a']['a']\")]",
	}
	numbered := []string{"[0]", "[1]", "[-1]", "[0,1]", "[1,'a']", "..[0]", "..[1,0]"}

	document := parseDocument(t, "a: {a: {a: 1, b: [1, {a: 2}]}, b: [{a: {b: 3}}, [4, {b: 5}]], '0': {a: 6}}\n"+
		"b: [{a: 7, b: {a: 8}}, {a: [9, 10]}, 11]\n'0': {'0': {a: 12}, \"it's\": {b: 13}}\n")
	spots := map[*yaml.Node]spot{}
	var nodes []*yaml.Node
	var walk func(node *yaml.Node, path, name string, element bool)
	walk = func(node *yaml.Node, path, name string, element bool) {
		for i, child := range node.Content {
			at, step := path+"["+strconv.Itoa(i)+"]", strconv.Itoa(i)
			if node.Kind == yaml.MappingNode {
				if i%2 == 0 {
					continue
				}
				step = node.Content[i-1].Value
				at = path + "['" + strings.ReplaceAll(step, "'", `\'`) + "']"
			}
			spots[child] = spot{at, name, element}
			nodes = append(nodes, child)
			walk(child, at, step, node.Kind == yaml.SequenceNode)
		}
	}
	walk(document.Content[0], "$", "", false)

	selecting := 0
	for i := 0; i < 20000; i++ {
		dialect := dialects[random.Intn(len(dialects))]
		if dialect.name == "strict" {
			continue
		}
		byParent := i%2 == 0
		allowed := steps
		if dialect.spectral || !byParent {
			allowed = append(allowed[:len(allowed):len(allowed)], numbered...)
		}
		path := "$"
		for n := 1 + random.Intn(4); n > 0; n-- {
			path += allowed[random.Intn(len(allowed))]
		}
		all, err := NewPath(path+"[*]", dialect.options...)
		if err != nil {
			continue // not in this dialect
		}
		from := all.Query(document)
		target := spots[nodes[random.Intn(len(nodes))]]
		if len(from) > 0 {
			target = spots[from[random.Intn(len(from))]]
		}

		filter := `@path == "` + strings.ReplaceAll(target.path, `\`, `\\`) + `"`
		same := func(at spot) bool { return at.path == target.path }
		if byParent {
			if target.parent == "" || strings.Contains(target.parent, "'") {
				continue
			}
			filter = "@parentProperty === '" + target.parent + "'"
			if dialect.spectral && target.element {
				filter = "@parentProperty === " + target.parent
			}
			same = func(at spot) bool {
				return at.parent == target.parent && (!dialect.spectral || at.element == target.element)
			}
		}
		var want []*yaml.Node
		for _, node := range from {
			if same(spots[node]) {
				want = append(want, node)
			}
		}
		if len(want) > 0 {
			selecting++
		}
		expression := path + "[?(" + filter + ")]"
		got := compile(t, expression, dialect.options...).Query(document)
		equal := len(got) == len(want)
		for j := 0; equal && j < len(got); j++ {
			equal = got[j] == want[j]
		}
		if !equal {
			t.Errorf("%s: %s selected %d nodes, want %d", dialect.name, expression, len(got), len(want))
		}
	}
	if selecting < 1000 {
		t.Errorf("only %d paths selected something", selecting)
	}
}
