package expr2mesh

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/expr-lang/expr"
	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// ErrMissingInput is returned by Eval when env lacks a variable the
// expression uses.
var ErrMissingInput = errors.New("missing input")

// Port and component names used in the generated mesh.
const (
	InputPort      = "in"     // input of a variable component
	TriggerPort    = "go"     // input of a const component
	OutputPort     = "out"    // output of every component but the result
	ResultName     = "result" // the component holding the value of the root
	argPortPrefix  = "arg"
	stateResultKey = "value"
)

// Option configures Build.
type Option func(*config)

type config struct {
	funcs    map[string]any
	meshName string
	meshOpts []fmesh.Option
}

// WithFuncs makes Go functions callable from the expression by name. A call of
// one becomes its own component. Calls in the same cycle run concurrently, so
// a function must be safe for concurrent use.
func WithFuncs(funcs map[string]any) Option {
	return func(c *config) { maps.Copy(c.funcs, funcs) }
}

// WithMeshName sets the name of the generated mesh (default "expr").
func WithMeshName(name string) Option {
	return func(c *config) { c.meshName = name }
}

// WithMeshOptions passes options to fmesh.New, for example plugins, limits or
// a logger.
func WithMeshOptions(opts ...fmesh.Option) Option {
	return func(c *config) { c.meshOpts = append(c.meshOpts, opts...) }
}

// Expr is an expression built into a mesh. It is not safe for concurrent use:
// Eval runs the one mesh it holds.
type Expr struct {
	source string
	mesh   *fmesh.FMesh
	nodes  []*node
	root   int
	result *component.Component
	vars   map[string]*component.Component
	consts []*component.Component
	last   *fmesh.RuntimeInfo
}

// failure is an error traveling through the mesh as a value, so the side of
// a branch that is not taken can drop it.
type failure struct{ err error }

// Build parses src and builds its mesh.
func Build(src string, opts ...Option) (*Expr, error) {
	cfg := &config{funcs: map[string]any{}, meshName: "expr"}
	for _, opt := range opts {
		opt(cfg)
	}
	nodes, root, err := parse(src, cfg.funcs)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}

	e := &Expr{source: src, nodes: nodes, root: root, vars: map[string]*component.Component{}}
	// The run needs Depth cycles to the root, one for the result and one idle
	// cycle to stop, and ends when ctx says so, not after fmesh's default 5s.
	// Options from WithMeshOptions come later and win.
	defaults := []fmesh.Option{
		fmesh.WithDescription(src),
		fmesh.WithCyclesLimit(e.Depth() + 2),
		fmesh.WithUnlimitedTime(),
	}
	fm, err := fmesh.New(cfg.meshName, append(defaults, cfg.meshOpts...)...)
	if err != nil {
		return nil, err
	}
	e.mesh = fm

	built := make([]*component.Component, len(nodes), len(nodes)+1)
	for _, n := range nodes {
		c, buildErr := e.component(n, cfg.funcs)
		if buildErr != nil {
			return nil, buildErr
		}
		built[n.id] = c
	}
	result, err := component.New(ResultName,
		component.WithDescription("value of "+src),
		component.WithInputs(InputPort),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Set(stateResultKey, this.InputByName(InputPort).Signals().FirstPayloadOrNil())
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}
	e.result = result

	for _, n := range nodes {
		for i, a := range n.args {
			if err := built[a].OutputByName(OutputPort).PipeTo(built[n.id].InputByName(argPort(i))); err != nil {
				return nil, err
			}
		}
	}
	if err := built[root].OutputByName(OutputPort).PipeTo(result.InputByName(InputPort)); err != nil {
		return nil, err
	}
	built = append(built, result)
	if err := fm.AddComponents(built...); err != nil {
		return nil, err
	}
	return e, nil
}

func argPort(i int) string { return fmt.Sprintf("%s%d", argPortPrefix, i) }

func componentName(n *node) string {
	if n.kind == kindVar {
		return "var_" + n.name
	}
	return fmt.Sprintf("%s_%d", n.kind, n.id)
}

func (e *Expr) component(n *node, funcs map[string]any) (*component.Component, error) {
	opts := []component.Option{
		component.WithDescription(n.label),
		component.WithMeta("kind", n.kind.String()),
		component.WithMeta("depth", n.depth),
		component.WithOutputs(OutputPort),
	}
	switch n.kind {
	case kindVar:
		opts = append(opts, component.WithInputs(InputPort), component.WithActivationFunc(forward(InputPort)))
	case kindConst:
		value := n.value
		opts = append(opts, component.WithInputs(TriggerPort), component.WithActivationFunc(
			func(_ context.Context, this *component.Component) error {
				return this.OutputByName(OutputPort).PutSignals(signal.New(value))
			}))
	default:
		eval := evaluator(n, funcs)
		if len(n.args) == 0 {
			// No inputs, e.g. [1, 2] or now(): fed a trigger like a const.
			opts = append(opts, component.WithInputs(TriggerPort),
				component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
					return this.OutputByName(OutputPort).PutSignals(signal.New(eval(nil)))
				}))
			break
		}
		opts = append(opts,
			component.WithIndexedInputs(argPortPrefix, 0, len(n.args)-1),
			component.WithActivationFunc(whenAllArgs(len(n.args), eval)),
		)
	}
	c, err := component.New(componentName(n), opts...)
	if err != nil {
		return nil, err
	}
	switch {
	case n.kind == kindVar:
		e.vars[n.name] = c
	case c.InputByName(TriggerPort) != nil:
		e.consts = append(e.consts, c)
	}
	return c, nil
}

func forward(port string) component.ActivationFunc {
	return func(_ context.Context, this *component.Component) error {
		return this.OutputByName(OutputPort).PutSignalGroups(this.InputByName(port).Signals())
	}
}

// whenAllArgs waits, keeping its inputs, until every argument port holds a
// signal, then emits eval(args).
func whenAllArgs(n int, eval func(args []any) any) component.ActivationFunc {
	return func(_ context.Context, this *component.Component) error {
		args := make([]any, n)
		for i := range n {
			p := this.InputByName(argPort(i))
			if !p.HasSignals() {
				return component.ErrWaitKeepingInputs
			}
			args[i] = p.Signals().FirstPayloadOrNil()
		}
		return this.OutputByName(OutputPort).PutSignals(signal.New(eval(args)))
	}
}

func evaluator(n *node, funcs map[string]any) func(args []any) any {
	switch n.kind {
	case kindCond:
		return func(args []any) any { return evalCond(n, args) }
	case kindAnd, kindOr:
		return func(args []any) any { return evalLogic(n, args) }
	case kindNilOr:
		return evalNilOr
	default:
		return func(args []any) any { return evalProgram(n, funcs, args) }
	}
}

func evalCond(n *node, args []any) any {
	cond, failed := asBool(n, args[0])
	if failed != nil {
		return failed
	}
	if cond {
		return args[1]
	}
	return args[2]
}

// evalLogic is && and ||: the right side, failure included, counts only when
// the left side does not decide.
func evalLogic(n *node, args []any) any {
	short := n.kind == kindOr // || stops at true, && at false
	left, failed := asBool(n, args[0])
	if failed != nil {
		return failed
	}
	if left == short {
		return left
	}
	right, failed := asBool(n, args[1])
	if failed != nil {
		return failed
	}
	return right
}

// evalNilOr is ??: the right side when the left is nil. A failed left side
// stays a failure, as in expr.
func evalNilOr(args []any) any {
	if args[0] == nil {
		return args[1]
	}
	return args[0]
}

func evalProgram(n *node, funcs map[string]any, args []any) any {
	env := make(map[string]any, len(args)+len(funcs)+1)
	if n.kind == kindOpaque {
		maps.Copy(env, funcs) // a template names its own arguments only
	}
	if n.name != "" {
		env["fn"] = n.value
	}
	for i, a := range args {
		if f, ok := a.(failure); ok {
			return f
		}
		env[n.argNames[i]] = a
	}
	v, err := expr.Run(n.program, env)
	if err != nil {
		return failure{fmt.Errorf("%s: %w", n.label, err)}
	}
	return v
}

func asBool(n *node, v any) (value bool, failed any) {
	if f, ok := v.(failure); ok {
		return false, f
	}
	b, ok := v.(bool)
	if !ok {
		return false, failure{fmt.Errorf("%s: want bool, got %T", n.label, v)}
	}
	return b, nil
}

// Eval puts env on the variable components, runs the mesh and returns the
// value of the expression. Every variable the expression uses must be in env;
// extra keys are ignored.
func (e *Expr) Eval(ctx context.Context, env map[string]any) (any, error) {
	for _, name := range e.Inputs() {
		if _, ok := env[name]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrMissingInput, name)
		}
	}
	if _, ok := e.vars[envName]; ok {
		whole := maps.Clone(env)
		env = maps.Clone(env)
		env[envName] = whole // $env is the whole environment
	}
	// A failed run can leave signals behind; every run starts clean.
	for c := range e.mesh.Components().All() {
		if err := errors.Join(c.ClearInputs(ctx), c.ClearOutputs(ctx)); err != nil {
			return nil, err
		}
	}
	e.result.State().Delete(stateResultKey)

	for name, c := range e.vars {
		if err := c.InputByName(InputPort).PutSignals(signal.New(env[name])); err != nil {
			return nil, err
		}
	}
	for _, c := range e.consts {
		if err := c.InputByName(TriggerPort).PutSignals(signal.New(true)); err != nil {
			return nil, err
		}
	}
	ri, err := e.mesh.Run(ctx)
	e.last = ri
	if err != nil {
		return nil, err
	}

	state := e.result.State()
	if !state.Has(stateResultKey) {
		return nil, fmt.Errorf("expression %q produced no result", e.source)
	}
	v := state.Get(stateResultKey)
	if f, isFailure := v.(failure); isFailure {
		return nil, f.err
	}
	return v, nil
}

// LastRun returns the runtime info of the last Eval that reached Run (its
// cycles and activation results), or nil before the first.
func (e *Expr) LastRun() *fmesh.RuntimeInfo { return e.last }

// Mesh returns the generated mesh, for export, plugins or hooks. Eval feeds and
// runs it; changing its structure breaks Eval.
func (e *Expr) Mesh() *fmesh.FMesh { return e.mesh }

// Inputs returns the variables the expression uses, sorted. $env, the whole
// environment, is not listed.
func (e *Expr) Inputs() []string {
	names := make([]string, 0, len(e.vars))
	for name := range e.vars {
		if name != envName {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Depth returns the length of the longest path from an entry component to the
// root, which is the number of cycles until the root emits its value.
func (e *Expr) Depth() int { return e.nodes[e.root].depth }

// Source returns the expression the mesh was built from.
func (e *Expr) Source() string { return e.source }
