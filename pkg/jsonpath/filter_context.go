package jsonpath

import (
	"strconv"
	"strings"

	"github.com/pb33f/go-yaml"
)

// FilterContext provides rich context during filter evaluation for JSONPath Plus extensions.
type FilterContext interface {
	index

	PropertyName() string
	SetPropertyName(name string)

	Parent() *yaml.Node
	SetParent(parent *yaml.Node)

	ParentPropertyName() string
	SetParentPropertyName(name string)

	// Path returns the path to the current node. Queries keep track of it by
	// themselves. The segments pushed here only count in a context of your own.
	Path() string
	PushPathSegment(segment string)
	PopPathSegment()

	// SetPendingPathSegment stores a path segment for a node (used by wildcards/slices)
	SetPendingPathSegment(node *yaml.Node, segment string)
	// GetAndClearPendingPathSegment retrieves and removes a pending path segment for a node
	GetAndClearPendingPathSegment(node *yaml.Node) string

	// SetPendingPropertyName stores a property name for a node (used by wildcards for @parentProperty)
	SetPendingPropertyName(node *yaml.Node, name string)
	// GetAndClearPendingPropertyName retrieves and removes a pending property name for a node
	GetAndClearPendingPropertyName(node *yaml.Node) string

	Root() *yaml.Node
	SetRoot(root *yaml.Node)

	Index() int
	SetIndex(idx int)

	// EnableParentTracking enables parent node tracking (for ^ and @parent)
	EnableParentTracking()
	// ParentTrackingEnabled returns true if parent tracking is active
	ParentTrackingEnabled() bool

	Clone() FilterContext
}

// filterContext is the concrete implementation of FilterContext
type filterContext struct {
	_index
	position

	pathSegments         []string
	pendingPathSegments  map[*yaml.Node]string // tracks path segments for nodes from wildcards/slices
	pendingPropertyNames map[*yaml.Node]string // tracks property names for nodes from wildcards (for @parentProperty)

	// The path to what the current node is in, which its neighbors are in too.
	around     *place
	aroundPath string

	root                   *yaml.Node
	parentTrackingActive   bool
	propertyTrackingActive bool
	pathTrackingActive     bool
	indexTrackingActive    bool

	run   *evaluation     // nil until there is something to share or to stop
	reads contextVarUsage // what the path reads from the position
	keyed bool            // what a filter says also depends on names or parents

	// The path goes to names or parents, or says where a node is, so its places are
	// kept, and the names and parents by node are not.
	placed bool
}

// position is where in the document an evaluation is, and what the context
// variables are taken from.
type position struct {
	propertyName       string
	parent             *yaml.Node
	parentPropertyName string
	arrayIndex         int

	// Kept only for a path that needs them: see place.go.
	here  *place
	found []*place
}

// NewFilterContext creates a new FilterContext with the given root node
func NewFilterContext(root *yaml.Node) FilterContext {
	return &filterContext{
		_index: _index{
			propertyKeys: make(map[*yaml.Node]*yaml.Node),
			parentNodes:  make(map[*yaml.Node]*yaml.Node),
		},
		position:             position{arrayIndex: -1},
		pathSegments:         make([]string, 0),
		pendingPathSegments:  make(map[*yaml.Node]string),
		pendingPropertyNames: make(map[*yaml.Node]string),
		root:                 root,
	}
}

// newFilterContextLazy creates a new FilterContext with lazy allocations
func newFilterContextLazy(root *yaml.Node) FilterContext {
	return &filterContext{
		position:     position{arrayIndex: -1},
		pathSegments: make([]string, 0),
		root:         root,
	}
}

// PropertyName returns the current property name or array index as string
func (fc *filterContext) PropertyName() string {
	return fc.propertyName
}

// SetPropertyName sets the current property name
func (fc *filterContext) SetPropertyName(name string) {
	if !fc.propertyTrackingActive {
		return
	}
	fc.propertyName = name
}

// Parent returns the parent node
func (fc *filterContext) Parent() *yaml.Node {
	return fc.parent
}

// SetParent sets the parent node
func (fc *filterContext) SetParent(parent *yaml.Node) {
	if !fc.parentTrackingActive {
		return
	}
	fc.parent = parent
}

// ParentPropertyName returns the parent's property name
func (fc *filterContext) ParentPropertyName() string {
	return fc.parentPropertyName
}

// SetParentPropertyName sets the parent's property name
func (fc *filterContext) SetParentPropertyName(name string) {
	if !fc.pathTrackingActive {
		return
	}
	fc.parentPropertyName = name
}

// Path returns the normalized JSONPath to the current node
func (fc *filterContext) Path() string {
	if fc.reads.path {
		if fc.here == nil {
			return "$"
		}
		if fc.around != fc.here.in || fc.aroundPath == "" {
			fc.around, fc.aroundPath = fc.here.in, fc.here.in.path()
		}
		path := fc.aroundPath + fc.here.segment()
		charge(fc, len(path))
		return path
	}
	if !fc.pathTrackingActive {
		return "$"
	}
	if len(fc.pathSegments) == 0 {
		return "$"
	}
	return "$" + strings.Join(fc.pathSegments, "")
}

// PushPathSegment adds a path segment (should be in normalized form like "['key']" or "[0]")
func (fc *filterContext) PushPathSegment(segment string) {
	if !fc.pathTrackingActive {
		return
	}
	fc.pathSegments = append(fc.pathSegments, segment)
}

// PopPathSegment removes the last path segment
func (fc *filterContext) PopPathSegment() {
	if !fc.pathTrackingActive {
		return
	}
	if len(fc.pathSegments) > 0 {
		fc.pathSegments = fc.pathSegments[:len(fc.pathSegments)-1]
	}
}

// SetPendingPathSegment stores a path segment for a node (used by wildcards/slices)
func (fc *filterContext) SetPendingPathSegment(node *yaml.Node, segment string) {
	if !fc.pathTrackingActive {
		return
	}
	// Lazily allocate when path tracking is enabled
	if fc.pendingPathSegments == nil {
		fc.pendingPathSegments = make(map[*yaml.Node]string)
	}
	fc.pendingPathSegments[node] = segment
}

// GetAndClearPendingPathSegment retrieves and removes a pending path segment for a node
func (fc *filterContext) GetAndClearPendingPathSegment(node *yaml.Node) string {
	if !fc.pathTrackingActive {
		return ""
	}
	if fc.pendingPathSegments == nil {
		return ""
	}
	segment, ok := fc.pendingPathSegments[node]
	if ok {
		delete(fc.pendingPathSegments, node)
		return segment
	}
	return ""
}

// SetPendingPropertyName stores a property name for a node (used by wildcards for @parentProperty)
func (fc *filterContext) SetPendingPropertyName(node *yaml.Node, name string) {
	if !fc.pathTrackingActive {
		return
	}
	// Lazily allocate when path tracking is enabled
	if fc.pendingPropertyNames == nil {
		fc.pendingPropertyNames = make(map[*yaml.Node]string)
	}
	fc.pendingPropertyNames[node] = name
}

// GetAndClearPendingPropertyName retrieves and removes a pending property name for a node
func (fc *filterContext) GetAndClearPendingPropertyName(node *yaml.Node) string {
	if !fc.pathTrackingActive {
		return ""
	}
	if fc.pendingPropertyNames == nil {
		return ""
	}
	name, ok := fc.pendingPropertyNames[node]
	if ok {
		delete(fc.pendingPropertyNames, node)
		return name
	}
	return ""
}

// Root returns the root node for @root access
func (fc *filterContext) Root() *yaml.Node {
	return fc.root
}

// SetRoot sets the root node
func (fc *filterContext) SetRoot(root *yaml.Node) {
	fc.root = root
}

// Index returns the current array index (-1 if not in array context)
func (fc *filterContext) Index() int {
	return fc.arrayIndex
}

// SetIndex sets the current array index
func (fc *filterContext) SetIndex(idx int) {
	if !fc.indexTrackingActive {
		return
	}
	fc.arrayIndex = idx
}

// EnableParentTracking enables parent node tracking for ^ and @parent
func (fc *filterContext) EnableParentTracking() {
	fc.parentTrackingActive = true
}

// ParentTrackingEnabled returns true if parent tracking is active
func (fc *filterContext) ParentTrackingEnabled() bool {
	return fc.parentTrackingActive
}

// EnablePropertyTracking enables property name tracking for @property and '~' selectors
func (fc *filterContext) EnablePropertyTracking() {
	fc.propertyTrackingActive = true
}

// PropertyTrackingEnabled returns true if property tracking is active
func (fc *filterContext) PropertyTrackingEnabled() bool {
	return fc.propertyTrackingActive
}

// EnablePathTracking enables path and parent-property tracking for @path and @parentProperty
func (fc *filterContext) EnablePathTracking() {
	fc.pathTrackingActive = true
}

// PathTrackingEnabled returns true if path tracking is active
func (fc *filterContext) PathTrackingEnabled() bool {
	return fc.pathTrackingActive
}

// EnableIndexTracking enables array index tracking for @index
func (fc *filterContext) EnableIndexTracking() {
	fc.indexTrackingActive = true
}

// IndexTrackingEnabled returns true if index tracking is active
func (fc *filterContext) IndexTrackingEnabled() bool {
	return fc.indexTrackingActive
}

func (fc *filterContext) setPropertyKey(key *yaml.Node, value *yaml.Node) {
	if !fc.propertyTrackingActive || fc.placed {
		return
	}
	if fc.propertyKeys == nil {
		fc.propertyKeys = make(map[*yaml.Node]*yaml.Node)
	}
	fc.propertyKeys[key] = value
}

func (fc *filterContext) getPropertyKey(key *yaml.Node) *yaml.Node {
	if !fc.propertyTrackingActive || fc.propertyKeys == nil {
		return nil
	}
	return fc.propertyKeys[key]
}

func (fc *filterContext) setParentNode(child *yaml.Node, parent *yaml.Node) {
	if !fc.parentTrackingActive || fc.placed {
		return
	}
	if fc.parentNodes == nil {
		fc.parentNodes = make(map[*yaml.Node]*yaml.Node)
	}
	fc.parentNodes[child] = parent
}

func (fc *filterContext) getParentNode(child *yaml.Node) *yaml.Node {
	if !fc.parentTrackingActive || fc.parentNodes == nil {
		return nil
	}
	return fc.parentNodes[child]
}

// Clone creates a shallow copy of the context for nested evaluation
func (fc *filterContext) Clone() FilterContext {
	// Share the pending maps - they're cleared on use anyway
	clone := *fc
	clone.pathSegments = append(make([]string, 0, len(fc.pathSegments)), fc.pathSegments...)
	return &clone
}

// Helper function to create a normalized path segment for a property name
func normalizePathSegment(name string) string {
	return "['" + escapePathSegment(name) + "']"
}

// Helper function to create a normalized path segment for an array index
func normalizeIndexSegment(idx int) string {
	return "[" + strconv.Itoa(idx) + "]"
}

// escapePathSegment escapes special characters in path segment names
func escapePathSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\'':
			b.WriteString("\\'")
		case '\\':
			b.WriteString("\\\\")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
