// Package expr2mesh turns an expression string into an F-Mesh mesh: every node
// of the expression's syntax tree becomes a component, every parent/child edge
// a pipe, and the root's value is the result.
//
//	e, err := expr2mesh.Build(`(a + b) * max(a, c) > 10 ? "high" : "low"`)
//	v, err := e.Eval(ctx, map[string]any{"a": 1, "b": 2, "c": 9}) // "high"
//
// Expressions use the expr language (github.com/expr-lang/expr): arithmetic,
// comparison, logic, ternary, ??, let, builtins, member access, closures.
//
// The mesh is a regular *fmesh.FMesh, so it can be exported (dot, mermaid, d2),
// profiled and stepped through cycle by cycle: every intermediate value is a
// signal on a port.
//
// # Mapping
//
//   - a variable is one entry component per name, fanned out to every use;
//   - a literal is a const component, fed a trigger by Eval;
//   - an operator, a call of a function given with [WithFuncs], a builtin, a
//     field access and a ternary are one component each, with inputs arg0..argN;
//   - let x = v; e computes v once and fans it out to every use of x, so the
//     graph is a DAG, not a tree;
//   - anything else (closures such as filter(xs, .n > 1), arrays, maps, slices,
//     optional chaining, sequences) is one opaque component that evaluates its
//     whole subtree with expr, fed the variables it uses.
//
// A component activates whenever a signal arrives and waits, keeping its
// inputs, until every input holds one; then it emits its value. The root has
// its value after Depth cycles. Build sets the mesh's cycle limit to fit
// (Depth+2) and lifts fmesh's 5s time limit, so Eval ends when ctx says;
// WithMeshOptions overrides both.
//
// # Evaluation
//
// Branches are evaluated eagerly: both sides of a ternary, &&, || and ?? are
// computed. An error inside a component (a division by zero, a field of nil) is
// not an activation error; it travels on as a value. The ternary, && and ||
// discard the error of the side they do not take, so `x != nil && x.y > 0`
// gives false instead of an error, as in expr; ?? drops the right side's
// error when the left is not nil, and keeps a left-side error, as expr does.
// A function with side effects runs even on a branch that is not taken.
package expr2mesh
