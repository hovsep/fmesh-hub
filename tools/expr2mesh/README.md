# expr2mesh: an expression as a mesh

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/tools/expr2mesh/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

`expr2mesh` turns an expression string into an F-Mesh mesh. Every node of the syntax tree becomes
a component, every parent/child edge a pipe, and the root's value is the result:

```go
import "github.com/hovsep/fmesh-hub/tools/expr2mesh"

e, err := expr2mesh.Build(`(a + b) * max(a, c) > 10 ? "high" : "low"`)
v, err := e.Eval(ctx, map[string]any{"a": 1, "b": 2, "c": 9}) // "high"

e.Inputs() // [a b c]
e.Depth()  // 5: cycles until the root has its value
e.Mesh()   // the *fmesh.FMesh, to export, profile or step through
```

Expressions use the [expr](https://github.com/expr-lang/expr) language: arithmetic, comparison,
logic, ternary, `??`, `let`, builtins, member access, closures (`filter(xs, .n > 1)`).

What it is for: seeing a formula as a graph (export it with the hub's `export` module), watching
every intermediate value as a signal on a port, a non-trivial random mesh for tests and
benchmarks, and a front door to F-Mesh for people who think in formulas.

## What the mesh looks like

The expression above, exported with the hub's [`export`](../../export) module
(`dot.New().Export(e.Mesh())`, the same for `mermaid`). Variables fan out from the top, each
operator is one component, and the value flows down to `result`, one level per cycle:

![The mesh built from (a + b) * max(a, c) > 10 ? "high" : "low"](docs/example.svg)

<details>
<summary>The same mesh as Mermaid</summary>

```mermaid
---
title: "expr"
---
flowchart LR
  %% (a + b) * max(a, c) > 10 ? "high" : "low"
  subgraph s1["cond_10"]
    c2["(a + b) * max(a, c) #gt; 10 ? #quot;high#quot; : #quot;low#quot;"]
    p3(("arg0"))
    p3 --> c2
    p4(("arg1"))
    p4 --> c2
    p5(("arg2"))
    p5 --> c2
    p6(("out"))
    c2 --> p6
  end
  subgraph s7["const_6"]
    c8["10"]
    p9(("go"))
    p9 --> c8
    p10(("out"))
    c8 --> p10
  end
  subgraph s11["const_8"]
    c12["#quot;high#quot;"]
    p13(("go"))
    p13 --> c12
    p14(("out"))
    c12 --> p14
  end
  subgraph s15["const_9"]
    c16["#quot;low#quot;"]
    p17(("go"))
    p17 --> c16
    p18(("out"))
    c16 --> p18
  end
  subgraph s19["op_2"]
    c20["a + b"]
    p21(("arg0"))
    p21 --> c20
    p22(("arg1"))
    p22 --> c20
    p23(("out"))
    c20 --> p23
  end
  subgraph s24["op_4"]
    c25["max(a, c)"]
    p26(("arg0"))
    p26 --> c25
    p27(("arg1"))
    p27 --> c25
    p28(("out"))
    c25 --> p28
  end
  subgraph s29["op_5"]
    c30["(a + b) * max(a, c)"]
    p31(("arg0"))
    p31 --> c30
    p32(("arg1"))
    p32 --> c30
    p33(("out"))
    c30 --> p33
  end
  subgraph s34["op_7"]
    c35["(a + b) * max(a, c) #gt; 10"]
    p36(("arg0"))
    p36 --> c35
    p37(("arg1"))
    p37 --> c35
    p38(("out"))
    c35 --> p38
  end
  subgraph s39["result"]
    c40["value of (a + b) * max(a, c) #gt; 10 ? #quot;high#quot; : #quot;low#quot;"]
    p41(("in"))
    p41 --> c40
  end
  subgraph s42["var_a"]
    c43["a"]
    p44(("in"))
    p44 --> c43
    p45(("out"))
    c43 --> p45
  end
  subgraph s46["var_b"]
    c47["b"]
    p48(("in"))
    p48 --> c47
    p49(("out"))
    c47 --> p49
  end
  subgraph s50["var_c"]
    c51["c"]
    p52(("in"))
    p52 --> c51
    p53(("out"))
    c51 --> p53
  end
  p6 ==> p41
  p10 ==> p37
  p14 ==> p4
  p18 ==> p5
  p23 ==> p31
  p28 ==> p32
  p33 ==> p36
  p38 ==> p3
  p45 ==> p21
  p45 ==> p26
  p49 ==> p22
  p53 ==> p27
```

</details>

Sources: [docs/example.dot](docs/example.dot), [docs/example.mmd](docs/example.mmd).

## Mapping

| Expression | Mesh |
|---|---|
| variable `a` | one component `var_a` per name, fanned out to every use |
| literal `10`, `"x"` | a `const_N` component; `Eval` feeds it a trigger |
| operator, builtin, field `u.Name` | an `op_N` component with inputs `arg0..argN` |
| call of a function from `WithFuncs` | an `op_N` component; the function is not an input |
| `c ? x : y` | a `cond_N` component |
| `&&`, `\|\|`, `??` | `and_N`, `or_N`, `coalesce_N` |
| `let x = v; e` | `v` is built once and fanned out to every use of `x`: a DAG, not a tree |
| anything else: closures, arrays, maps, slices, `?.`, `;` | one `opaque_N` component that evaluates the whole subtree with expr, fed the variables it uses |
| the root | piped to the `result` component |

Every component carries its subexpression as its description, and `kind` and `depth` in its
metadata. A component activates whenever a signal arrives and waits, keeping its inputs, until
every input holds one; then it emits its value. The root has its value after `Depth()` cycles.
`Build` sets the cycle limit to `Depth()+2` and lifts fmesh's 5s time limit, so `Eval` ends when
its `ctx` says; `WithMeshOptions` overrides both. The value of an unused `let` is not built.

## Evaluation rules

- **Branches are eager.** Both sides of a ternary, `&&`, `||` and `??` are computed. That keeps
  every component a plain "all inputs in, one value out" step.
- **Errors are values.** A failure inside a component (`a % 0`, a field of `nil`) does not fail
  the activation. It travels on as a value, and `Eval` returns it with the subexpression that
  failed (`a % b: runtime error: integer divide by zero`). The ternary, `&&` and `||` drop the
  failure of the side they do not take, so `b != 0 && a % b > 1` and `x != nil && x.y > 0` give
  `false` instead of an error, as in expr.
- `??` takes the right side when the left is `nil`. A failure on the left stays a failure, as in
  expr.
- `$env` is the whole environment passed to `Eval`, as in expr, also inside predicates and
  other subtrees that run as one component.
- A function with side effects runs even on a branch that is not taken, and functions called in
  the same cycle run concurrently: a function from `WithFuncs` must be safe for concurrent use.
- `Eval` clears every port first, so a failed run does not leak into the next one. It needs every
  variable from `Inputs()` in `env` (`ErrMissingInput` otherwise).
- An `Expr` holds one mesh: one `Eval` at a time.

## Options

| Option | |
|---|---|
| `WithFuncs(map[string]any{"double": double})` | Go functions callable by name |
| `WithMeshName("pricing")` | name of the generated mesh (default `expr`) |
| `WithMeshOptions(fmesh.WithCyclesLimit(50), ...)` | passed to `fmesh.New`: plugins, limits, logger |

`LastRun()` returns the last run's `*fmesh.RuntimeInfo`: cycles and activation results.

## Not yet

From the design in [fmesh-hub#3](https://github.com/hovsep/fmesh-hub/issues/3), these are left
for later and fit on top of the same graph: constant folding, common-subexpression dedup, lazy
branches (gates instead of eager evaluation), typed ports from expr's checker, a `go/parser`
front-end, and mesh → expression.

## Install

```bash
go get github.com/hovsep/fmesh-hub/tools/expr2mesh
```
