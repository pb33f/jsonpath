package jsonpath

import (
	"strconv"

	"github.com/pb33f/go-yaml"
)

type Evaluator interface {
	Query(current *yaml.Node, root *yaml.Node) []*yaml.Node
}

type index interface {
	setPropertyKey(key *yaml.Node, value *yaml.Node)
	getPropertyKey(key *yaml.Node) *yaml.Node
	setParentNode(child *yaml.Node, parent *yaml.Node)
	getParentNode(child *yaml.Node) *yaml.Node
}

type _index struct {
	propertyKeys map[*yaml.Node]*yaml.Node
	parentNodes  map[*yaml.Node]*yaml.Node
}

func (i *_index) setPropertyKey(key *yaml.Node, value *yaml.Node) {
	if i != nil && i.propertyKeys != nil {
		i.propertyKeys[key] = value
	}
}

func (i *_index) getPropertyKey(key *yaml.Node) *yaml.Node {
	if i != nil {
		return i.propertyKeys[key]
	}
	return nil
}

func (i *_index) setParentNode(child *yaml.Node, parent *yaml.Node) {
	if i != nil && i.parentNodes != nil {
		i.parentNodes[child] = parent
	}
}

func (i *_index) getParentNode(child *yaml.Node) *yaml.Node {
	if i != nil && i.parentNodes != nil {
		return i.parentNodes[child]
	}
	return nil
}

var _ Evaluator = jsonPathAST{}

func (q jsonPathAST) Query(current *yaml.Node, root *yaml.Node) []*yaml.Node {
	return q.evaluate(root, nil)
}

// evaluate runs the query in a context of its own, as part of run if there is one.
func (q jsonPathAST) evaluate(root *yaml.Node, run *evaluation) []*yaml.Node {
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}

	var ctx FilterContext
	if q.lazyContextTracking {
		ctx = newFilterContextLazy(root)
	} else {
		ctx = NewFilterContext(root)
	}

	climbs := q.hasParentReferences()
	if climbs {
		ctx.EnableParentTracking()
	}
	usage := q.contextVarUsage()
	if usage.parent {
		ctx.EnableParentTracking()
	}
	readsPropertyNames := q.hasPropertyNameReferences()
	if fc, ok := ctx.(*filterContext); ok {
		fc.run = run
		fc.reads = usage
		fc.keyed = readsPropertyNames || fc.ParentTrackingEnabled()
		fc.placed = usage.path || usage.parentProperty || readsPropertyNames || climbs
	}
	if q.lazyContextTracking {
		if usage.property || usage.parentProperty || readsPropertyNames {
			enablePropertyTracking(ctx)
		}
		if usage.path || usage.parentProperty {
			enablePathTracking(ctx)
		}
		if usage.index {
			enableIndexTracking(ctx)
		}
	} else {
		enablePropertyTracking(ctx)
		enablePathTracking(ctx)
		enableIndexTracking(ctx)
	}

	return follow(ctx, q.segments, root, root)
}

func (q jsonPathAST) isSingular() bool {
	for _, seg := range q.segments {
		if !seg.IsSingular() {
			return false
		}
	}
	return true
}

func (q jsonPathAST) getSegmentInfo() ([]SegmentInfo, error) {
	result := make([]SegmentInfo, 0, len(q.segments))
	for _, seg := range q.segments {
		info, err := seg.getSegmentInfo()
		if err != nil {
			return nil, err
		}
		result = append(result, info...)
	}
	return result, nil
}

// hasParentReferences reports whether the query goes up with ^.
func (q jsonPathAST) hasParentReferences() bool {
	for _, seg := range q.segments {
		if seg.hasParentReferences() {
			return true
		}
	}
	return false
}

func (s *segment) hasParentReferences() bool {
	if s.kind == segmentKindParent {
		return true
	}
	if s.child != nil && s.child.hasParentReferences() {
		return true
	}
	if s.descendant != nil && s.descendant.hasParentReferences() {
		return true
	}
	return false
}

func (s *innerSegment) hasParentReferences() bool {
	for _, sel := range s.selectors {
		if sel.hasParentReferences() {
			return true
		}
	}
	return false
}

func (s *selector) hasParentReferences() bool {
	if s.filter.present() && s.filter.hasParentReferences() {
		return true
	}
	return false
}

func (f *filterSelector) hasParentReferences() bool {
	if f.spectralExpression != nil {
		return f.spectralExpression.usesParentSelector
	}
	if f.expression != nil {
		return f.expression.hasParentReferences()
	}
	return false
}

func (e *logicalOrExpr) hasParentReferences() bool {
	for _, expr := range e.expressions {
		if expr.hasParentReferences() {
			return true
		}
	}
	return false
}

func (e *logicalAndExpr) hasParentReferences() bool {
	for _, expr := range e.expressions {
		if expr.hasParentReferences() {
			return true
		}
	}
	return false
}

func (e *basicExpr) hasParentReferences() bool {
	if e.parenExpr != nil && e.parenExpr.expr != nil {
		return e.parenExpr.expr.hasParentReferences()
	}
	if e.comparisonExpr != nil {
		return e.comparisonExpr.hasParentReferences()
	}
	if e.testExpr != nil {
		return e.testExpr.hasParentReferences()
	}
	return false
}

func (e *comparisonExpr) hasParentReferences() bool {
	if e.left != nil && e.left.hasParentReferences() {
		return true
	}
	if e.right != nil && e.right.hasParentReferences() {
		return true
	}
	return false
}

func (c *comparable) hasParentReferences() bool {
	if c.singularQuery != nil && c.singularQuery.relQuery.hasParentReferences() {
		return true
	}
	return c.functionExpr.hasParentReferences()
}

func (e *testExpr) hasParentReferences() bool {
	return e.filterQuery.hasParentReferences() || e.functionExpr.hasParentReferences()
}

func (e *functionExpr) hasParentReferences() bool {
	if e == nil {
		return false
	}
	for _, arg := range e.args {
		if arg.filterQuery.hasParentReferences() || arg.functionExpr.hasParentReferences() {
			return true
		}
		if arg.logicalExpr != nil && arg.logicalExpr.hasParentReferences() {
			return true
		}
	}
	return false
}

// hasParentReferences leaves out absolute queries, which have a context of their own.
func (q *filterQuery) hasParentReferences() bool {
	return q != nil && q.relQuery.hasParentReferences()
}

func (q *relQuery) hasParentReferences() bool {
	if q == nil {
		return false
	}
	for _, seg := range q.segments {
		if seg.hasParentReferences() {
			return true
		}
	}
	return false
}

func parentTrackingEnabled(idx index) bool {
	if fc, ok := idx.(FilterContext); ok {
		return fc.ParentTrackingEnabled()
	}
	return false
}

func enablePropertyTracking(ctx FilterContext) {
	if enabler, ok := ctx.(interface{ EnablePropertyTracking() }); ok {
		enabler.EnablePropertyTracking()
	}
}

func enablePathTracking(ctx FilterContext) {
	if enabler, ok := ctx.(interface{ EnablePathTracking() }); ok {
		enabler.EnablePathTracking()
	}
}

func enableIndexTracking(ctx FilterContext) {
	if enabler, ok := ctx.(interface{ EnableIndexTracking() }); ok {
		enabler.EnableIndexTracking()
	}
}

func (s segment) Query(idx index, value *yaml.Node, root *yaml.Node) []*yaml.Node {
	charge(idx, 1)
	switch s.kind {
	case segmentKindChild:
		return s.child.Query(idx, value, root)
	case segmentKindDescendant:
		return s.descend(idx, value, root)
	case segmentKindProperyName:
		if places := placing(idx); places != nil {
			if name, ok := places.here.propertyName(); ok {
				return []*yaml.Node{places.at(name)}
			}
			return []*yaml.Node{}
		}
		if found := idx.getPropertyKey(value); found != nil {
			return []*yaml.Node{found}
		}
		return []*yaml.Node{}
	case segmentKindRecursivePropertyName:
		return recursivePropertyNames(idx, value)
	case segmentKindParent:
		if places := placing(idx); places != nil {
			if here := places.here; here != nil && !here.key {
				return []*yaml.Node{places.at(here.in)}
			}
			return []*yaml.Node{}
		}
		if parent := idx.getParentNode(value); parent != nil {
			return []*yaml.Node{parent}
		}
		return []*yaml.Node{}
	}
	panic("no segment type")
}

func (s innerSegment) Query(idx index, value *yaml.Node, root *yaml.Node) []*yaml.Node {
	result := []*yaml.Node{}
	trackParents := parentTrackingEnabled(idx)
	places := placing(idx)
	charge(idx, 1+len(value.Content))

	switch s.kind {
	case segmentDotWildcard:
		switch value.Kind {
		case yaml.MappingNode:
			for i, child := range value.Content {
				if i%2 == 1 {
					keyNode := value.Content[i-1]
					idx.setPropertyKey(keyNode, value)
					idx.setPropertyKey(child, keyNode)
					if trackParents {
						idx.setParentNode(child, value)
					}
					places.member(keyNode, child)
					result = append(result, child)
				}
			}
		case yaml.SequenceNode:
			for i, child := range value.Content {
				if trackParents {
					idx.setParentNode(child, value)
				}
				places.element(i, child)
				result = append(result, child)
			}
		}
		return result
	case segmentDotMemberName:
		if value.Kind == yaml.MappingNode {
			for i := 0; i < len(value.Content); i += 2 {
				key := value.Content[i]
				val := value.Content[i+1]

				if key.Value == s.dotName {
					idx.setPropertyKey(key, value)
					idx.setPropertyKey(val, key)
					if trackParents {
						idx.setParentNode(val, value)
					}
					places.member(key, val)
					result = append(result, val)
					break
				}
			}
		}

	case segmentLongHand:
		for _, selector := range s.selectors {
			result = append(result, selector.Query(idx, value, root)...)
		}
	default:
		panic("unknown child segment kind")
	}

	return result
}

func (s selector) Query(idx index, value *yaml.Node, root *yaml.Node) []*yaml.Node {
	charge(idx, 1+len(value.Content))
	trackParents := parentTrackingEnabled(idx)
	places := placing(idx)

	switch s.kind {
	case selectorSubKindName:
		if value.Kind != yaml.MappingNode {
			return nil
		}
		var key string
		for i, child := range value.Content {
			if i%2 == 0 {
				key = child.Value
				continue
			}
			if key == s.name && i%2 == 1 {
				idx.setPropertyKey(value.Content[i], value.Content[i-1])
				idx.setPropertyKey(value.Content[i-1], value)
				if trackParents {
					idx.setParentNode(child, value)
				}
				places.member(value.Content[i-1], child)
				return []*yaml.Node{child}
			}
		}
	case selectorSubKindArrayIndex:
		if s.jsonPathPlus && value.Kind == yaml.MappingNode && s.index >= 0 {
			keyStr := strconv.FormatInt(s.index, 10)
			for i := 0; i < len(value.Content); i += 2 {
				if value.Content[i].Value == keyStr {
					child := value.Content[i+1]
					idx.setPropertyKey(value.Content[i], value)
					idx.setPropertyKey(child, value.Content[i])
					if trackParents {
						idx.setParentNode(child, value)
					}
					places.member(value.Content[i], child)
					places.numbered(s.spectral)
					return []*yaml.Node{child}
				}
			}
			return nil
		}
		if value.Kind != yaml.SequenceNode {
			return nil
		}
		if s.index >= int64(len(value.Content)) || s.index < -int64(len(value.Content)) {
			return nil
		}
		var child *yaml.Node
		var actualIndex int
		if s.index < 0 {
			actualIndex = int(int64(len(value.Content)) + s.index)
			child = value.Content[actualIndex]
		} else {
			actualIndex = int(s.index)
			child = value.Content[s.index]
		}
		if trackParents {
			idx.setParentNode(child, value)
		}
		places.element(actualIndex, child)
		places.numbered(s.spectral)
		return []*yaml.Node{child}
	case selectorSubKindWildcard:
		if value.Kind == yaml.SequenceNode {
			for i, child := range value.Content {
				if trackParents {
					idx.setParentNode(child, value)
				}
				places.element(i, child)
			}
			return value.Content
		} else if value.Kind == yaml.MappingNode {
			var result []*yaml.Node
			for i, child := range value.Content {
				if i%2 == 1 {
					keyNode := value.Content[i-1]
					idx.setPropertyKey(keyNode, value)
					idx.setPropertyKey(child, keyNode)
					if trackParents {
						idx.setParentNode(child, value)
					}
					places.member(keyNode, child)
					result = append(result, child)
				}
			}
			return result
		}
		return nil
	case selectorSubKindArraySlice:
		if value.Kind != yaml.SequenceNode {
			return nil
		}
		if len(value.Content) == 0 {
			return nil
		}
		step := int64(1)
		if s.slice.step != nil {
			step = *s.slice.step
		}
		if step == 0 {
			return nil
		}

		start, end := s.slice.start, s.slice.end
		lower, upper := bounds(start, end, step, int64(len(value.Content)))

		var result []*yaml.Node
		if step > 0 {
			for i := lower; i < upper; i += step {
				child := value.Content[i]
				if trackParents {
					idx.setParentNode(child, value)
				}
				places.element(int(i), child)
				result = append(result, child)
			}
		} else {
			for i := upper; i > lower; i += step {
				child := value.Content[i]
				if trackParents {
					idx.setParentNode(child, value)
				}
				places.element(int(i), child)
				result = append(result, child)
			}
		}

		return result
	case selectorSubKindFilter:
		var result []*yaml.Node
		fc, _ := idx.(*filterContext)
		var here *place
		if places != nil {
			here = places.here
			if places.reads.parentProperty {
				places.SetParentPropertyName(here.property())
			}
		}
		switch value.Kind {
		case yaml.MappingNode:
			for i := 1; i < len(value.Content); i += 2 {
				keyNode := value.Content[i-1]
				valueNode := value.Content[i]
				idx.setPropertyKey(keyNode, value)
				idx.setPropertyKey(valueNode, keyNode)
				if trackParents {
					idx.setParentNode(valueNode, value)
				}

				if fc != nil {
					fc.SetPropertyName(keyNode.Value)
					fc.SetParent(value)
					fc.SetIndex(-1)
				}
				if places != nil {
					places.here = &place{in: here, node: valueNode, name: keyNode}
				}

				if s.matches(idx, valueNode, root) {
					result = append(result, valueNode)
					if places != nil {
						places.at(places.here)
					}
				}
			}
		case yaml.SequenceNode:
			for i, child := range value.Content {
				if trackParents {
					idx.setParentNode(child, value)
				}

				if fc != nil {
					fc.SetPropertyName(strconv.Itoa(i))
					fc.SetParent(value)
					fc.SetIndex(i)
				}
				if places != nil {
					places.here = &place{in: here, node: child, index: i}
				}

				if s.matches(idx, child, root) {
					result = append(result, child)
					if places != nil {
						places.at(places.here)
					}
				}
			}
		}
		if places != nil {
			places.here = here
		}
		return result
	}
	return nil
}

func normalize(i, length int64) int64 {
	if i >= 0 {
		return i
	}
	return length + i
}

func bounds(start, end *int64, step, length int64) (int64, int64) {
	var nStart, nEnd int64
	if start != nil {
		nStart = normalize(*start, length)
	} else if step > 0 {
		nStart = 0
	} else {
		nStart = length - 1
	}
	if end != nil {
		nEnd = normalize(*end, length)
	} else if step > 0 {
		nEnd = length
	} else {
		nEnd = -1
	}

	var lower, upper int64
	if step >= 0 {
		lower = max(min(nStart, length), 0)
		upper = min(max(nEnd, 0), length)
	} else {
		upper = min(max(nStart, -1), length-1)
		lower = min(max(nEnd, -1), length-1)
	}

	return lower, upper
}

func (s filterSelector) Matches(idx index, node *yaml.Node, root *yaml.Node) bool {
	if s.spectralExpression != nil {
		return s.spectralExpression.Matches(idx, node, root)
	}
	return s.expression.Matches(idx, node, root)
}

func (e logicalOrExpr) Matches(idx index, node *yaml.Node, root *yaml.Node) bool {
	for _, expr := range e.expressions {
		charge(idx, 1+len(expr.expressions))
		if expr.Matches(idx, node, root) {
			return true
		}
	}
	return false
}

func (e logicalAndExpr) Matches(idx index, node *yaml.Node, root *yaml.Node) bool {
	for _, expr := range e.expressions {
		if !expr.Matches(idx, node, root) {
			return false
		}
	}
	return true
}

func (e basicExpr) Matches(idx index, node *yaml.Node, root *yaml.Node) bool {
	if e.parenExpr != nil {
		result := e.parenExpr.expr.Matches(idx, node, root)
		if e.parenExpr.not {
			return !result
		}
		return result
	} else if e.comparisonExpr != nil {
		return e.comparisonExpr.Matches(idx, node, root)
	} else if e.testExpr != nil {
		return e.testExpr.Matches(idx, node, root)
	}
	return false
}

func (e comparisonExpr) Matches(idx index, node *yaml.Node, root *yaml.Node) bool {
	leftValue := e.left.Evaluate(idx, node, root)
	rightValue := e.right.Evaluate(idx, node, root)
	if leftValue.node != nil && rightValue.node != nil {
		charge(idx, workBetweenChecks) // comparing them may go through all of the document
	}

	switch e.op {
	case equalTo:
		return leftValue.Equals(rightValue)
	case notEqualTo:
		return !leftValue.Equals(rightValue)
	case lessThan:
		return leftValue.LessThan(rightValue)
	case lessThanEqualTo:
		return leftValue.LessThanOrEqual(rightValue)
	case greaterThan:
		return rightValue.LessThan(leftValue)
	case greaterThanEqualTo:
		return rightValue.LessThanOrEqual(leftValue)
	default:
		return false
	}
}

func (e testExpr) Matches(idx index, node *yaml.Node, root *yaml.Node) bool {
	var result bool
	if e.filterQuery != nil {
		result = len(e.filterQuery.Query(idx, node, root)) > 0
	} else if e.functionExpr != nil {
		funcResult := e.functionExpr.Evaluate(idx, node, root)
		// match() and search() of anything but two strings say nothing, which is
		// not a match.
		result = funcResult.bool != nil && *funcResult.bool
	}
	if e.not {
		return !result
	}
	return result
}

func (q filterQuery) Query(idx index, node *yaml.Node, root *yaml.Node) []*yaml.Node {
	if q.relQuery != nil {
		return q.relQuery.Query(idx, node, root)
	}
	if q.jsonPathQuery != nil {
		return absoluteNodes(idx, q.jsonPathQuery, root)
	}
	return nil
}

func (q relQuery) Query(idx index, node *yaml.Node, root *yaml.Node) []*yaml.Node {
	fc, ok := idx.(*filterContext)
	if !ok {
		return follow(idx, q.segments, node, root)
	}
	// What the query finds is not where the filter around it is.
	from := fc.position
	result := follow(idx, q.segments, node, root)
	fc.position = from
	return result
}
