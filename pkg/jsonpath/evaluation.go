package jsonpath

import (
	"context"
	"regexp"
	"strings"

	"github.com/pb33f/go-yaml"
)

// evaluation is what one call to Query shares between the path and the absolute
// queries inside its filters, each of which has a context of its own.
type evaluation struct {
	stop context.Context // nil when nothing can stop it
	work int             // since stop was last looked at

	// What was already found out about the document. An absolute query selects the
	// same nodes whichever node the filter around it is looking at, and a filter
	// always says the same about the same node in the same position.
	nodes     map[*jsonPathAST][]*yaml.Node
	arguments map[*jsonPathAST]resolvedArgument
	values    map[*absQuery]literal
	matches   map[filterMatch]bool
}

type filterMatch struct {
	filter filterSelector
	node   *yaml.Node

	// The position, as far as the path reads it.
	propertyName       string
	parentPropertyName string
	arrayIndex         int

	// Whether those two names are the numbers of elements, which the Spectral
	// dialect tells apart from members with a number for a name.
	numbered, parentNumbered bool
}

// workBetweenChecks is roughly how many nodes, or bytes of a string, are looked
// at before asking whether to stop. It takes well under a millisecond.
const workBetweenChecks = 4096

// stopped unwinds an evaluation that cannot go on, most often because its context
// is done.
type stopped struct {
	err error
}

func (s stopped) Error() string {
	return "jsonpath: " + s.err.Error()
}

// charge counts work, and stops the evaluation when it has been told to.
func charge(idx index, work int) {
	if fc, ok := idx.(*filterContext); ok && fc.run != nil && fc.run.stop != nil {
		fc.run.charge(work)
	}
}

func (e *evaluation) charge(work int) {
	if e.work += work; e.work < workBetweenChecks {
		return
	}
	e.work = 0
	if err := e.stop.Err(); err != nil {
		panic(stopped{err})
	}
}

// matchAtOnce bounds the text that a pattern is matched against without a pause,
// as the length of the one times the length of the other.
const matchAtOnce = 1 << 16

// matchText is pattern.MatchString, except that it can be stopped part way when
// the text is long.
func matchText(idx index, pattern *regexp.Regexp, text string) bool {
	charge(idx, len(text))
	fc, ok := idx.(*filterContext)
	cost := 1 + len(pattern.String())
	if !ok || fc.run == nil || fc.run.stop == nil || len(text) <= matchAtOnce/cost {
		return pattern.MatchString(text)
	}
	if prefix, _ := pattern.LiteralPrefix(); !strings.Contains(text, prefix) {
		return false
	}
	return pattern.MatchReader(&chargedText{text: strings.NewReader(text), run: fc.run, cost: cost})
}

// chargedText counts the characters that a pattern has come to.
type chargedText struct {
	text *strings.Reader
	run  *evaluation
	cost int
}

func (t *chargedText) ReadRune() (rune, int, error) {
	t.run.charge(t.cost)
	return t.text.ReadRune()
}

// evaluationOf returns the evaluation that idx is part of.
func evaluationOf(idx index) *evaluation {
	fc, ok := idx.(*filterContext)
	if !ok {
		return &evaluation{}
	}
	if fc.run == nil {
		fc.run = &evaluation{}
	}
	return fc.run
}

// remember returns what find found the first time it was asked about key.
func remember[K interface {
	*jsonPathAST | *absQuery | filterMatch
}, V any](known *map[K]V, key K, find func() V) V {
	if value, ok := (*known)[key]; ok {
		return value
	}
	value := find()
	if *known == nil {
		*known = make(map[K]V)
	}
	(*known)[key] = value
	return value
}

// absoluteNodes runs an absolute query, once in an evaluation. The nodes are
// shared, and not to be modified.
func absoluteNodes(idx index, query *jsonPathAST, root *yaml.Node) []*yaml.Node {
	run := evaluationOf(idx)
	return remember(&run.nodes, query, func() []*yaml.Node { return query.evaluate(root, run) })
}

// absoluteArgument is absoluteNodes for the argument of a function.
func absoluteArgument(idx index, query *jsonPathAST, root *yaml.Node) resolvedArgument {
	run := evaluationOf(idx)
	return remember(&run.arguments, query, func() resolvedArgument { return nodesArgument(query.evaluate(root, run)) })
}

// absoluteValue is absoluteNodes for one side of a comparison.
func absoluteValue(idx index, query *absQuery, node, root *yaml.Node) literal {
	return remember(&evaluationOf(idx).values, query, func() literal { return query.Evaluate(idx, node, root) })
}

// matches reports whether the filter selects node. The filters around a deep one
// can bring it back to the same nodes many times over, so what it said is kept.
func (s selector) matches(idx index, node, root *yaml.Node) bool {
	charge(idx, 1)
	fc, ok := idx.(*filterContext)
	if !ok || !s.deep || fc.reads.path || fc.reads.parent || fc.keyed {
		return s.filter.Matches(idx, node, root)
	}
	key := filterMatch{filter: s.filter, node: node}
	if fc.reads.property || fc.reads.parentProperty {
		key.propertyName = fc.propertyName // the @parentProperty of the filters inside this one
	}
	if fc.reads.parentProperty {
		key.parentPropertyName = fc.parentPropertyName
		key.numbered, key.parentNumbered = fc.here.isElement(), fc.here.parent().isElement()
	}
	if fc.reads.index {
		key.arrayIndex = fc.arrayIndex
	}
	return remember(&evaluationOf(fc).matches, key, func() bool { return s.filter.Matches(idx, node, root) })
}
