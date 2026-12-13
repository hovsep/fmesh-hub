package expr2mesh

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

type kind int

const (
	kindVar kind = iota
	kindConst
	kindOp     // program over its arguments
	kindCond   // cond ? exp1 : exp2
	kindAnd    // left && right
	kindOr     // left || right
	kindNilOr  // left ?? right
	kindOpaque // whole subtree evaluated by expr
)

func (k kind) String() string {
	return [...]string{"var", "const", "op", "cond", "and", "or", "coalesce", "opaque"}[k]
}

// node is one vertex of the graph between the parser and the mesh builder.
type node struct {
	id       int
	kind     kind
	label    string // the subexpression, as expr prints it
	name     string // variable name, for kindVar
	value    any    // literal value, for kindConst
	args     []int  // ids of the argument nodes, in port order
	argNames []string
	program  *vm.Program
	depth    int // cycles from an entry component to this node's output
}

type builder struct {
	funcs map[string]any
	nodes []*node
	vars  map[string]int
}

func (b *builder) add(n *node) int {
	n.id = len(b.nodes)
	n.depth = 1
	for _, a := range n.args {
		n.depth = max(n.depth, b.nodes[a].depth+1)
	}
	b.nodes = append(b.nodes, n)
	return n.id
}

func (b *builder) variable(name string) int {
	if id, ok := b.vars[name]; ok {
		return id
	}
	id := b.add(&node{kind: kindVar, name: name, label: name})
	b.vars[name] = id
	return id
}

// envName is expr's name for the whole environment.
const envName = "$env"

// resolve maps an identifier to a let binding, a function or a variable.
// $env is a variable too; Eval feeds it the whole env.
func (b *builder) resolve(name string, scope map[string]int) int {
	if id, ok := scope[name]; ok {
		return id
	}
	if fn, ok := b.funcs[name]; ok {
		return b.add(&node{kind: kindConst, value: fn, label: name})
	}
	return b.variable(name)
}

// op adds a node whose value is template run over its arguments, which the
// template names p0, p1, ...
func (b *builder) op(label, template string, scope map[string]int, children ...ast.Node) (int, error) {
	args := make([]int, 0, len(children))
	names := make([]string, 0, len(children))
	for i, c := range children {
		id, err := b.visit(c, scope)
		if err != nil {
			return 0, err
		}
		args = append(args, id)
		names = append(names, fmt.Sprintf("p%d", i))
	}
	program, err := b.compile(template)
	if err != nil {
		return 0, fmt.Errorf("compile %q: %w", label, err)
	}
	return b.add(&node{kind: kindOp, label: label, args: args, argNames: names, program: program}), nil
}

func (b *builder) compile(src string) (*vm.Program, error) {
	return expr.Compile(src)
}

func (b *builder) binary(n *ast.BinaryNode, scope map[string]int) (int, error) {
	switch n.Operator {
	case "&&", "and":
		return b.logic(kindAnd, n, scope)
	case "||", "or":
		return b.logic(kindOr, n, scope)
	case "??":
		return b.logic(kindNilOr, n, scope)
	}
	return b.op(n.String(), "p0 "+n.Operator+" p1", scope, n.Left, n.Right)
}

func (b *builder) logic(k kind, n *ast.BinaryNode, scope map[string]int) (int, error) {
	return b.children(&node{kind: k, label: n.String()}, scope, n.Left, n.Right)
}

func (b *builder) children(n *node, scope map[string]int, children ...ast.Node) (int, error) {
	for _, c := range children {
		id, err := b.visit(c, scope)
		if err != nil {
			return 0, err
		}
		n.args = append(n.args, id)
	}
	return b.add(n), nil
}

// literal returns the value of a literal node.
func literal(n ast.Node) (any, bool) {
	switch n := n.(type) {
	case *ast.IntegerNode:
		return n.Value, true
	case *ast.FloatNode:
		return n.Value, true
	case *ast.BoolNode:
		return n.Value, true
	case *ast.StringNode:
		return n.Value, true
	case *ast.NilNode:
		return nil, true
	}
	return nil, false
}

func (b *builder) visit(n ast.Node, scope map[string]int) (int, error) {
	if id, ok := n.(*ast.IdentifierNode); ok {
		return b.resolve(id.Value, scope), nil
	}
	if v, ok := literal(n); ok {
		return b.add(&node{kind: kindConst, value: v, label: n.String()}), nil
	}
	switch n := n.(type) {
	case *ast.UnaryNode:
		return b.op(n.String(), unaryTemplate(n.Operator), scope, n.Node)
	case *ast.BinaryNode:
		return b.binary(n, scope)
	case *ast.ConditionalNode:
		return b.children(&node{kind: kindCond, label: n.String()}, scope, n.Cond, n.Exp1, n.Exp2)
	case *ast.MemberNode:
		if field, ok := plainField(n); ok {
			return b.op(n.String(), "p0."+field, scope, n.Node)
		}
	case *ast.CallNode:
		if name, fn, ok := b.userFunc(n, scope); ok {
			return b.call(n, name, fn, scope)
		}
	case *ast.BuiltinNode:
		if !slices.ContainsFunc(n.Arguments, hasPredicate) {
			return b.op(n.String(), n.Name+"("+placeholders(len(n.Arguments))+")", scope, n.Arguments...)
		}
	case *ast.VariableDeclaratorNode:
		value, err := b.visit(n.Value, scope)
		if err != nil {
			return 0, err
		}
		inner := maps.Clone(scope)
		inner[n.Name] = value
		return b.visit(n.Expr, inner)
	}
	return b.opaque(n, scope)
}

func unaryTemplate(op string) string {
	if op == "not" {
		return "not p0"
	}
	return op + "p0"
}

// plainField returns the field name of a non-optional field access like a.b.
func plainField(n *ast.MemberNode) (string, bool) {
	prop, ok := n.Property.(*ast.StringNode)
	if !ok || n.Optional || n.Method || !isIdent(prop.Value) {
		return "", false
	}
	return prop.Value, true
}

// userFunc reports whether n calls a function given with WithFuncs that no let
// shadows.
func (b *builder) userFunc(n *ast.CallNode, scope map[string]int) (name string, fn any, ok bool) {
	callee, isIdent := n.Callee.(*ast.IdentifierNode)
	if !isIdent {
		return "", nil, false
	}
	if _, shadowed := scope[callee.Value]; shadowed {
		return "", nil, false
	}
	fn, ok = b.funcs[callee.Value]
	return callee.Value, fn, ok
}

// call maps a call of a user function to a component; the function itself
// travels in the program's environment, not as an input.
func (b *builder) call(n *ast.CallNode, name string, fn any, scope map[string]int) (int, error) {
	id, err := b.op(n.String(), "fn("+placeholders(len(n.Arguments))+")", scope, n.Arguments...)
	if err != nil {
		return 0, err
	}
	b.nodes[id].value = fn
	b.nodes[id].name = name
	return id, nil
}

// opaque evaluates the whole subtree with expr. Its inputs are the free
// identifiers of the subtree: let bindings and variables from outside it.
//
// Inside the compiled program $env would be the node's own environment, not
// the expression's, so a subtree that uses $env is compiled with it renamed
// to an ordinary identifier, which gets the whole environment as argument.
func (b *builder) opaque(n ast.Node, scope map[string]int) (int, error) {
	label := n.String()
	free := freeIdentifiers(n)
	src, envAlias := label, ""
	if slices.Contains(free, envName) {
		var err error
		if src, envAlias, err = renameEnv(label, free); err != nil {
			return 0, fmt.Errorf("compile %q: %w", label, err)
		}
	}
	program, err := b.compile(src)
	if err != nil {
		return 0, fmt.Errorf("compile %q: %w", label, err)
	}
	out := &node{kind: kindOpaque, label: label, program: program}
	for _, name := range free {
		if _, isFunc := b.funcs[name]; isFunc {
			if _, shadowed := scope[name]; !shadowed {
				continue // passed in the environment
			}
		}
		argName := name
		if name == envName {
			argName = envAlias
		}
		out.args = append(out.args, b.resolve(name, scope))
		out.argNames = append(out.argNames, argName)
	}
	return b.add(out), nil
}

// renameEnv rewrites every $env in src to an identifier that is not among
// the subtree's free identifiers, and returns the new source and that name.
func renameEnv(src string, free []string) (renamed, alias string, err error) {
	alias = "env_"
	for slices.Contains(free, alias) {
		alias += "_"
	}
	tree, err := parser.Parse(src)
	if err != nil {
		return "", "", err
	}
	ast.Walk(&tree.Node, envRenamer(alias))
	return tree.Node.String(), alias, nil
}

// envRenamer replaces $env identifiers with another name.
type envRenamer string

func (r envRenamer) Visit(n *ast.Node) { //nolint:gocritic // signature set by ast.Visitor
	if id, ok := (*n).(*ast.IdentifierNode); ok && id.Value == envName {
		ast.Patch(n, &ast.IdentifierNode{Value: string(r)})
	}
}

// freeIdentifiers lists the identifiers n uses that no let inside n binds at
// the point of use, sorted.
func freeIdentifiers(n ast.Node) []string {
	seen := map[string]bool{}
	var walk func(n ast.Node, bound map[string]bool)
	walk = func(n ast.Node, bound map[string]bool) {
		switch n := n.(type) {
		case nil:
		case *ast.IdentifierNode:
			if !bound[n.Value] {
				seen[n.Value] = true
			}
		case *ast.VariableDeclaratorNode:
			walk(n.Value, bound)
			inner := maps.Clone(bound)
			inner[n.Name] = true
			walk(n.Expr, inner)
		default:
			for _, c := range children(n) {
				walk(c, bound)
			}
		}
	}
	walk(n, map[string]bool{})
	return slices.Sorted(maps.Keys(seen))
}

// children returns the direct children of n, in the order ast.Walk visits them.
func children(n ast.Node) []ast.Node {
	switch n := n.(type) {
	case *ast.UnaryNode:
		return []ast.Node{n.Node}
	case *ast.BinaryNode:
		return []ast.Node{n.Left, n.Right}
	case *ast.ChainNode:
		return []ast.Node{n.Node}
	case *ast.MemberNode:
		return []ast.Node{n.Node, n.Property}
	case *ast.SliceNode:
		return []ast.Node{n.Node, n.From, n.To}
	case *ast.CallNode:
		return append([]ast.Node{n.Callee}, n.Arguments...)
	case *ast.BuiltinNode:
		return n.Arguments
	case *ast.PredicateNode:
		return []ast.Node{n.Node}
	case *ast.VariableDeclaratorNode:
		return []ast.Node{n.Value, n.Expr}
	case *ast.SequenceNode:
		return n.Nodes
	case *ast.ConditionalNode:
		return []ast.Node{n.Cond, n.Exp1, n.Exp2}
	case *ast.ArrayNode:
		return n.Nodes
	case *ast.MapNode:
		return n.Pairs
	case *ast.PairNode:
		return []ast.Node{n.Key, n.Value}
	}
	return nil
}

type predicateFinder struct{ found bool }

func (p *predicateFinder) Visit(node *ast.Node) { //nolint:gocritic // signature set by ast.Visitor
	if _, ok := (*node).(*ast.PredicateNode); ok {
		p.found = true
	}
}

func hasPredicate(n ast.Node) bool {
	f := &predicateFinder{}
	ast.Walk(&n, f)
	return f.found
}

func placeholders(n int) string {
	ps := make([]string, n)
	for i := range n {
		ps[i] = fmt.Sprintf("p%d", i)
	}
	return strings.Join(ps, ", ")
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// parse builds the graph of src and returns it with the id of the root.
func parse(src string, funcs map[string]any) ([]*node, int, error) {
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, 0, err
	}
	b := &builder{funcs: funcs, vars: map[string]int{}}
	root, err := b.visit(tree.Node, map[string]int{})
	if err != nil {
		return nil, 0, err
	}
	nodes, root := reachable(b.nodes, root)
	return nodes, root, nil
}

// reachable drops the nodes the root does not depend on, such as the value of
// an unused let, and renumbers the rest in the same order.
func reachable(nodes []*node, root int) (kept []*node, newRoot int) {
	keep := make([]bool, len(nodes))
	var mark func(id int)
	mark = func(id int) {
		if keep[id] {
			return
		}
		keep[id] = true
		for _, a := range nodes[id].args {
			mark(a)
		}
	}
	mark(root)

	newID := make([]int, len(nodes))
	out := make([]*node, 0, len(nodes))
	for _, n := range nodes {
		if !keep[n.id] {
			continue
		}
		newID[n.id] = len(out)
		out = append(out, n)
	}
	for _, n := range out {
		n.id = newID[n.id]
		for i, a := range n.args {
			n.args[i] = newID[a]
		}
	}
	return out, newID[root]
}
