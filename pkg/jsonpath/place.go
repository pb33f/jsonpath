package jsonpath

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/pb33f/go-yaml"
)

// place is where a selected node is in the document: under which name or index,
// in which other place. The root is nil. Going by the node alone would not do,
// because a resolved reference puts one node in several places.
type place struct {
	in    *place
	node  *yaml.Node // what is there
	name  *yaml.Node // the key of a member, nil for an element
	index int        // of an element
	key   bool       // the name itself was selected, by ~

	// An element that was asked for by its number, which names the parent of what
	// is inside it only in the Spectral dialect.
	numbered bool
}

// property is what @parentProperty says inside of this place.
func (p *place) property() string {
	for p != nil && p.numbered {
		p = p.in
	}
	switch {
	case p == nil:
		return ""
	case p.isElement():
		return strconv.Itoa(p.index)
	default:
		return p.name.Value
	}
}

// isElement tells an element of a sequence from a member of a mapping.
func (p *place) isElement() bool {
	return p != nil && p.name == nil
}

// path is the normalized path to the place.
func (p *place) path() string {
	var segments []string
	for ; p != nil; p = p.in {
		segments = append(segments, p.segment())
	}
	slices.Reverse(segments)
	return "$" + strings.Join(segments, "")
}

func (p *place) segment() string {
	if p.isElement() {
		return normalizeIndexSegment(p.index)
	}
	return normalizePathSegment(p.name.Value)
}

// parent is the place that ^ goes to.
func (p *place) parent() *place {
	if p == nil {
		return nil
	}
	return p.in
}

// propertyName is the place that ~ goes to: from a member to its name, and from the
// name to what it is a name in. Nothing else has a name.
func (p *place) propertyName() (*place, bool) {
	if p == nil || p.isElement() {
		return nil, false
	}
	if p.key {
		return p.in, true
	}
	name := *p
	name.node, name.key = p.name, true
	return &name, true
}

// inside is the place of the i-th node that a container at p holds.
func (p *place) inside(container *yaml.Node, i int) *place {
	at := &place{in: p, node: container.Content[i]}
	switch {
	case container.Kind != yaml.MappingNode:
		at.index = i
	case i%2 == 0:
		at.name, at.key = at.node, true
	default:
		at.name = container.Content[i-1]
	}
	return at
}

// placing returns the context when the path needs to know where nodes are, and nil
// when there is no need to keep track of it. Its methods do nothing on nil.
func placing(idx index) *filterContext {
	if fc, ok := idx.(*filterContext); ok && fc.placed {
		return fc
	}
	return nil
}

// member and element record the place of a node selected from the one here. There
// is one record for every node that a segment returns, in the same order.
func (fc *filterContext) member(key, value *yaml.Node) {
	if fc != nil {
		fc.found = append(fc.found, &place{in: fc.here, node: value, name: key})
	}
}

func (fc *filterContext) element(index int, value *yaml.Node) {
	if fc != nil {
		fc.found = append(fc.found, &place{in: fc.here, node: value, index: index})
	}
}

// numbered marks the last record, unless the selector is of the Spectral dialect.
func (fc *filterContext) numbered(spectral bool) {
	if fc != nil {
		fc.found[len(fc.found)-1].numbered = !spectral
	}
}

// at records a place that is known already, and returns the node there.
func (fc *filterContext) at(p *place) *yaml.Node {
	fc.found = append(fc.found, p)
	if p == nil {
		return fc.root
	}
	return p.node
}

// follow applies segments one after the other, each to all that the one before it
// selected, starting with node.
func follow(idx index, segments []*segment, node, root *yaml.Node) []*yaml.Node {
	result := []*yaml.Node{node}
	places := placing(idx)
	if places == nil {
		for _, segment := range segments {
			next := []*yaml.Node{}
			for _, value := range result {
				next = append(next, segment.Query(idx, value, root)...)
			}
			result = next
		}
		return result
	}

	at := []*place{places.here}
	for _, segment := range segments {
		next := []*yaml.Node{}
		places.found = nil
		for i, value := range result {
			places.here = at[i]
			next = append(next, segment.Query(idx, value, root)...)
		}
		result, at = next, places.found
	}
	return result
}

// maxDepth is how deep a descent goes. Nothing real comes near, so a document that
// does has been put together with a node inside of itself.
const maxDepth = 1_000_000

// descent is the way down to where a walk through a document is. The walk does not
// recurse: descents nest as deep as filters do, each of them can go to the bottom
// of the document, and a goroutine that runs out of stack ends the process.
type descent []level

type level struct {
	node *yaml.Node
	at   *place
	next int // number of the node in it that is next in line
}

// into goes one level further down.
func (d *descent) into(node *yaml.Node, at *place) {
	if len(*d) == maxDepth {
		panic(stopped{fmt.Errorf("the document is more than %d levels deep: a node in it contains itself", maxDepth)})
	}
	*d = append(*d, level{node: node, at: at})
}

// step returns the next node in line as the one it is in and its number there, and
// false when there are no more.
func (d *descent) step() (in level, i int, ok bool) {
	for len(*d) > 0 {
		last := &(*d)[len(*d)-1]
		if i = last.next; i < len(last.node.Content) {
			last.next++
			return *last, i, true
		}
		*d = (*d)[:len(*d)-1]
	}
	return level{}, 0, false
}

// descend applies the segment to value and to everything inside it.
func (s segment) descend(idx index, value, root *yaml.Node) []*yaml.Node {
	if value == nil {
		return []*yaml.Node{}
	}
	places := placing(idx)
	var here *place
	var from int
	if places != nil {
		here, from = places.here, len(places.found)
	}
	// What a selector returns can be the content of a node, so it is copied.
	result := append([]*yaml.Node{}, s.descendant.Query(idx, value, root)...)
	way := descent{{node: value, at: here}}
	for {
		in, i, ok := way.step()
		if !ok {
			break
		}
		child := in.node.Content[i]
		if child == nil || len(child.Content) == 0 {
			continue // there is nothing to select in it
		}
		var at *place
		if places != nil {
			at = in.at.inside(in.node, i)
			places.here = at
		}
		result = append(result, s.descendant.Query(idx, child, root)...)
		way.into(child, at)
	}

	// Selectors can overlap. Each node is returned once.
	seen := make(map[*yaml.Node]bool, len(result))
	nodes := result[:0]
	for i, node := range result {
		if seen[node] {
			continue
		}
		seen[node] = true
		if places != nil {
			places.found[from+len(nodes)] = places.found[from+i]
		}
		nodes = append(nodes, node)
	}
	if places != nil {
		places.here, places.found = here, places.found[:from+len(nodes)]
	}
	return nodes
}

// recursivePropertyNames returns the name of value and all the names inside it.
func recursivePropertyNames(idx index, value *yaml.Node) []*yaml.Node {
	var result []*yaml.Node
	places := placing(idx)
	var here *place
	if places != nil {
		here = places.here
		if name, ok := here.propertyName(); ok {
			result = append(result, places.at(name))
		}
	} else if name := idx.getPropertyKey(value); name != nil {
		result = append(result, name)
	}
	if value == nil {
		return result
	}
	charge(idx, 1+len(value.Content))
	way := descent{{node: value, at: here}}
	for {
		in, i, ok := way.step()
		if !ok {
			return result
		}
		if in.node.Kind == yaml.MappingNode && i%2 == 0 {
			if i+1 == len(in.node.Content) {
				continue // a name of nothing
			}
			key := in.node.Content[i]
			if places != nil {
				places.at(in.at.inside(in.node, i))
			} else {
				idx.setPropertyKey(key, in.node)
				idx.setPropertyKey(in.node.Content[i+1], key)
			}
			result = append(result, key)
			continue
		}
		child := in.node.Content[i]
		if child == nil {
			continue
		}
		charge(idx, 1+len(child.Content))
		if len(child.Content) == 0 {
			continue
		}
		var at *place
		if places != nil {
			at = in.at.inside(in.node, i)
		}
		way.into(child, at)
	}
}
