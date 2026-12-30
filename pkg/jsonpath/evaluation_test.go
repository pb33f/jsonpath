package jsonpath

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pb33f/go-yaml"
	"github.com/pb33f/jsonpath/pkg/jsonpath/config"
)

func compile(t testing.TB, expression string, options ...config.Option) *JSONPath {
	t.Helper()
	path, err := NewPath(expression, options...)
	if err != nil {
		t.Fatalf("%.120s", err)
	}
	return path
}

// queryWithin fails the test when a query takes longer than five seconds, and
// stops it.
func queryWithin(t *testing.T, path *JSONPath, document *yaml.Node) []*yaml.Node {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	nodes, err := path.QueryContext(ctx, document)
	if err != nil {
		t.Fatalf("%.60s...: %v", path, err)
	}
	return nodes
}

func TestNestedQueriesAreEvaluatedOnce(t *testing.T) {
	const depth = 200
	arrays := nested("[", "1", "]", 40)
	for name, test := range map[string]struct {
		expression string
		document   string
		want       int
		rfc        bool // the Spectral dialect has no filters inside a query
	}{
		"absolute":       {"$" + nested("[?$", "", "]", depth), "[1, 2, 3]", 3, true},
		"absolute, none": {"$" + nested("[?$", ".a", "]", depth), "[1, 2, 3]", 0, true},
		// Every level selects the 2 alone, as long as the level inside it does.
		"absolute, compared": {"$[?" + nested("@ == 2 && $[?", "@ == 2", "] == 2", depth) + "]", "[1, 2, 3]", 1, true},
		"root, compared":     {"$[?" + nested("@ == 2 && @root[?", "@ == 2", "] == 2", depth) + "]", "[1, 2, 3]", 1, true},
		"absolute, argument": {"$" + nested("[?count($", "[*]", ") == 3]", depth), "[1, 2, 3]", 3, false},
		"descendants":        {"$.." + nested("[?@..", "[?@.a]", "]", 12), arrays, 0, true},
		// One level selects the 39 arrays that are inside another and have the 1
		// somewhere in them. Each further level needs one more array inside.
		"descendants, found":    {"$.." + nested("[?@..", "[?@ == 1]", "]", 12), arrays, 39 - 11, true},
		"absolute, property":    {"$[?" + nested("@ == 2 && $[?", "@property == '1'", "] == 2", depth) + "]", "[1, 2, 3]", 1, true},
		"absolute, path":        {"$[?" + nested("@ == 2 && $[?", "@path == '$[1]'", "] == 2", depth) + "]", "[1, 2, 3]", 1, true},
		"descendants, property": {"$.." + nested("[?@..", "[?@property == 'a']", "]", 12), arrays, 0, true},
		"descendants, index":    {"$.." + nested("[?@..", "[?@index == 0]", "]", 12), arrays, 39 - 11, true},
		"descendants, parent":   {"$.." + nested("[?@..", "[?@parentProperty == 'a']", "]", 12), arrays, 0, true},
		"whole document":        {"$[?count($..*) == 30000]", "[" + strings.Repeat("1,", 29_999) + "1]", 30_000, false},
		"whole document, any":   {"$[?$[?@ == 2]]", "[" + strings.Repeat("1,", 30_000) + "2]", 30_001, true},
	} {
		for _, dialect := range dialects {
			plus := strings.Contains(test.expression, "@root") || strings.Contains(test.expression, "@p") || strings.Contains(test.expression, "@i")
			if dialect.spectral && test.rfc || dialect.name == "strict" && plus {
				continue
			}
			t.Run(dialect.name+"/"+name, func(t *testing.T) {
				path := compile(t, test.expression, dialect.options...)
				if got := len(queryWithin(t, path, parseDocument(t, test.document))); got != test.want {
					t.Fatalf("selected %d nodes, want %d", got, test.want)
				}
			})
		}
	}
}

func TestQueriesAreNotRememberedBetweenEvaluations(t *testing.T) {
	path := compile(t, "$.items[?$.limit < @.price || count($.items[*]) == 1 || $.all].price")
	document := parseDocument(t, "{limit: 5, items: [{price: 4}, {price: 6}]}")
	if got := path.Query(document); len(got) != 1 || got[0].Value != "6" {
		t.Fatalf("selected %d nodes, want the second price", len(got))
	}
	document.Content[0].Content[1].Value = "3"
	if got := len(path.Query(document)); got != 2 {
		t.Fatalf("selected %d nodes after lowering the limit, want 2", got)
	}
	if got := len(path.Query(parseDocument(t, "{limit: 9, items: [{price: 4}, {price: 6}]}"))); got != 0 {
		t.Fatalf("selected %d nodes in another document, want 0", got)
	}
}

func TestPathsAreSafeForConcurrentQueries(t *testing.T) {
	path := compile(t, "$[?$[?@ == 2] && $[1] == 2 && count($[*]) == 3 && @[?@[?@[?@.a]]] || @ == 2]")
	document := parseDocument(t, "[1, 2, 3]")
	var wait sync.WaitGroup
	for i := 0; i < 8; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for j := 0; j < 100; j++ {
				if nodes, err := path.QueryContext(context.Background(), document); err != nil || len(nodes) != 1 {
					t.Errorf("selected %d nodes, error %v", len(nodes), err)
					return
				}
			}
		}()
	}
	wait.Wait()
}

func TestQueryContextStops(t *testing.T) {
	arrays := nested("[", "1", "]", 60)
	spectral := []config.Option{config.WithSpectralCompatibility()}
	numbers := "l: [" + strings.Repeat("1,", 20_000) + "1]"
	members := &strings.Builder{}
	for i := range 20_000 {
		fmt.Fprintf(members, "k%d: 1, ", i)
	}
	text := "[{a: '" + strings.Repeat("y", 1<<18) + "'}]"
	for name, test := range map[string]struct {
		expression string
		document   string
		options    []config.Option
	}{
		"descendants":           {"$" + strings.Repeat("..*", 20), arrays, nil},
		"up and down":           {"$" + strings.Repeat("[*,*]^", 30), "[1, 2]", nil},
		"property names":        {"$" + strings.Repeat("[*,*]^", 20) + ".~", "{a: {b: 1}}", []config.Option{config.WithSpectralCompatibility()}},
		"paths":                 {"$.." + nested("[?@..", "[?@path == 'a']", "]", 12), arrays, nil},
		"comparing documents":   {"$..[?" + strings.Repeat("$ != $ || ", 2000) + "@.a]", "[" + strings.Repeat("[1, 2, 3],", 5000) + "1]", nil},
		"compiling patterns":    {"$[?match(@, '((x|y){0,30}z){0,30}')]", "[" + strings.Repeat("a,", 20_000) + "a]", nil},
		"matching text":         {"$[?" + strings.Repeat("search(@.a, '(x|y)+z') || ", 3000) + "@.b]", text, nil},
		"matching once":         {"$[?search(@.a, '((x|y){0,30}z){30}q')]", "[{a: '" + strings.Repeat("yz", 1<<21) + "'}]", nil},
		"matching once, method": {"$[?(@.a.match(/((x|y){0,30}z){30}q/))]", "[{a: '" + strings.Repeat("yz", 1<<21) + "'}]", spectral},
		"matching text, method": {"$[?(" + strings.Repeat("@.a.match(/(x|y)+z/) || ", 3000) + "@.b)]", text, spectral},
		"looking up names":      {"$.l[?(" + strings.Repeat("$.m.nope || ", 40) + "false)]", "{" + numbers + ", m: {" + members.String() + "z: 1}}", spectral},
		"looking in an array":   {"$.l[?(" + strings.Repeat("$.l.includes('x') || ", 40) + "false)]", "{" + numbers + "}", spectral},
		"literals":              {"$[?" + strings.Repeat("1 == 2 || ", 50_000) + "@.b]", "[" + strings.Repeat("1,", 1000) + "1]", nil},
		"length of text":        {"$[?" + strings.Repeat("length(@.a) == 1 || ", 5000) + "@.b]", text, nil},
	} {
		t.Run(name, func(t *testing.T) {
			path := compile(t, test.expression, test.options...)
			document := parseDocument(t, test.document)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()

			start := time.Now()
			nodes, err := path.QueryContext(ctx, document)
			if !errors.Is(err, context.DeadlineExceeded) || nodes != nil {
				t.Fatalf("got %d nodes and error %v after %v, want the deadline to be exceeded", len(nodes), err, time.Since(start))
			}
			if late := time.Since(start); late > 2*time.Second {
				t.Fatalf("stopped after %v", late)
			}
		})
	}
}

// Long text is matched another way, so that matching it can be stopped.
func TestMatchingLongText(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	run := &evaluation{stop: context.Background()}
	patterns := []string{
		"abc", "^abc", "abc$", "^(abc)$", "^(.*)$", "(?s)^(.*)$", "(?i)ABC", "a.c", `\bb+\b`, `\Bb\B`, "^$", "", "x*", "é+", `[^a-zé \n]`,
		`(?m)^b`, "(a|ab)(c|bcd)", "c{3}", `\x{FFFD}`, `\z`, "(?m)c$", "zebra", "a(zebra)?b",
	}
	for range 100 {
		text := &strings.Builder{}
		for range 1 + random.IntN(12) {
			text.WriteString([]string{"a", "b", "c", "abc", " ", "\n", "é", "\xff", "zebra", "z"}[random.IntN(10)])
		}
		for _, pattern := range patterns {
			compiled := regexp.MustCompile(pattern)
			reader := &chargedText{text: strings.NewReader(text.String()), run: run, cost: 1}
			if got, want := compiled.MatchReader(reader), compiled.MatchString(text.String()); got != want {
				t.Fatalf("%q in %q: got %v, want %v", pattern, text, got, want)
			}
			long := text.String() + strings.Repeat("-", matchAtOnce)
			if got, want := matchText(&filterContext{run: run}, compiled, long), compiled.MatchString(long); got != want {
				t.Fatalf("%q in %q and more: got %v, want %v", pattern, text, got, want)
			}
		}
	}
}

// Every query in a filter goes down to the bottom of the document while the ones
// around it are still on their way.
func TestDescentsInDeepDocumentsFitTheStack(t *testing.T) {
	// A gigabyte of stack is what ends the process. With less there is less to do.
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	document := parseDocument(t, nested("[", "{a: [1]}", "]", 3000))
	for name, test := range map[string]struct {
		expression string
		options    []config.Option
	}{
		"names":    {"$" + nested("..[?@property == 'a' && $", "", "]", 300), nil},
		"paths":    {"$" + nested("..[?@property == 'a' && $", "..[?@path == 'x']", "]", 300), nil},
		"parents":  {"$" + nested("..[?@property == 'a' && $", "..a^^", "]", 300), nil},
		"spectral": {"$" + nested("..[?(@property == 'a' && count($", "..[?(@path == 'x')]", ") > 0)]", 300), []config.Option{config.WithSpectralCompatibility()}},
	} {
		t.Run(name, func(t *testing.T) {
			path := compile(t, test.expression, test.options...)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if _, err := path.QueryContext(ctx, document); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDocumentThatContainsItself(t *testing.T) {
	document := parseDocument(t, "{a: {b: 1}}")
	a := document.Content[0].Content[1]
	a.Content[1] = a
	for _, expression := range []string{"$..b", "$..b^", "$..[?@.c]"} {
		nodes, err := compile(t, expression).QueryContext(context.Background(), document)
		if err == nil || !strings.Contains(err.Error(), "contains itself") || nodes != nil {
			t.Errorf("%s: got %d nodes and error %v", expression, len(nodes), err)
		}
	}
}

func TestQueryContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	path := compile(t, "$[*]")
	document := parseDocument(t, "[1, 2]")
	if nodes, err := path.QueryContext(ctx, document); err != nil || len(nodes) != 2 {
		t.Fatalf("got %d nodes and error %v, want 2 nodes", len(nodes), err)
	}
	cancel()
	if nodes, err := path.QueryContext(ctx, document); !errors.Is(err, context.Canceled) || nodes != nil {
		t.Fatalf("got %d nodes and error %v, want it cancelled", len(nodes), err)
	}
}

func BenchmarkNestedAbsoluteQueries(b *testing.B) {
	document := parseDocument(b, "[1, 2]")
	path := compile(b, "$"+nested("[?$", "", "]", 14))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		path.Query(document)
	}
}
