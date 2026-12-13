package expr2mesh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/expr-lang/expr"
	"github.com/hovsep/fmesh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type user struct {
	Name string
	Age  int
}

func TestEvalMatchesExpr(t *testing.T) {
	env := map[string]any{
		"a": 1, "b": 2, "c": 9, "x": 2.5, "s": "Hello",
		"xs":    []int{1, 2, 3, 4},
		"u":     user{Name: "ann", Age: 30},
		"m":     map[string]any{"k": 7},
		"nilv":  nil,
		"flag":  true,
		"items": []user{{Name: "a", Age: 10}, {Name: "b", Age: 40}},
		"env_":  100, // the name $env is renamed to inside opaque nodes
	}
	tests := []string{
		`a + b * c`,
		`(a + b) * max(a, c) > 10 ? "high" : "low"`,
		`-a + x`,
		`!flag || a > b`,
		`not flag and a < b`,
		`s + " world"`,
		`len(s) + len(xs)`,
		`u.Name + ":" + string(u.Age)`,
		`m.k * 2`,
		`m["k"] + a`,
		`xs[1:3]`,
		`filter(items, .Age > a * 20)`,
		`map(xs, # * b)`,
		`[a, b, c]`,
		`{"sum": a + b}`,
		`let y = a + b; y * y + y`,
		`let y = a; let z = y + b; z * c`,
		`nilv ?? "fallback"`,
		`a ?? 5`,
		`nilv != nil && nilv.Name == "x"`,
		`nilv == nil || nilv.Name == "x"`,
		`a in xs`,
		`s startsWith "He"`,
		`2 ** 3`,
		`1 + 2`,
		`[1, 2]`,
		`abs(-c) % 4`,
		`u?.Name`,
		`a > 0 ? (b > 5 ? "big" : "small") : "neg"`,
		`$env.a + $env["b"]`,
		`$env["a"] * 2`,
		`$env?.a ?? 0`,
		`$env?.missing ?? "none"`,
		`filter(xs, # > $env.b)`,
		`map(xs, # + $env["a"])`,
		`$env.u.Name`,
		`map(xs, # + $env["a"] + env_)`,
		`[a, let a = 1; a]`,
		`let x = a; 1`,
		`let p0 = b; p0 * a`,
		`a not in xs`,
		`1..3`,
		`xs | filter(# > b) | len()`,
	}
	for _, src := range tests {
		t.Run(src, func(t *testing.T) {
			want, err := expr.Eval(src, env)
			require.NoError(t, err, "reference evaluation")

			e, err := Build(src)
			require.NoError(t, err)
			got, err := e.Eval(context.Background(), env)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestFuncs(t *testing.T) {
	var calls atomic.Int32
	double := func(n int) int { calls.Add(1); return n * 2 }
	e, err := Build(`double(a) + double(b)`, WithFuncs(map[string]any{"double": double}))
	require.NoError(t, err)

	got, err := e.Eval(context.Background(), map[string]any{"a": 1, "b": 2})
	require.NoError(t, err)
	assert.Equal(t, 6, got)
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, []string{"a", "b"}, e.Inputs(), "functions are not inputs")
	assert.NotNil(t, e.Mesh().ComponentByName("op_1"), "a call is its own component")
}

func TestNilOrKeepsLeftFailure(t *testing.T) {
	bad := func(int) (int, error) { return 0, errors.New("boom") }
	e, err := Build(`bad(a) ?? 1`, WithFuncs(map[string]any{"bad": bad}))
	require.NoError(t, err)
	_, err = e.Eval(context.Background(), map[string]any{"a": 1})
	require.ErrorContains(t, err, "boom")
}

func TestUnusedLetIsNotBuilt(t *testing.T) {
	e, err := Build(`let x = a + a + a; 1`)
	require.NoError(t, err)
	assert.Empty(t, e.Inputs())
	assert.Equal(t, 1, e.Depth())
	assert.Equal(t, 2, e.Mesh().Components().Len(), "the const and the result")
}

func TestDeepExpressionFitsCycleLimit(t *testing.T) {
	src := "a" + strings.Repeat(" + 1", 1100)
	e, err := Build(src)
	require.NoError(t, err)
	got, err := e.Eval(context.Background(), map[string]any{"a": 0})
	require.NoError(t, err)
	assert.Equal(t, 1100, got, "past fmesh's default limit of 1000 cycles")
}

func TestFuncInsideOpaque(t *testing.T) {
	inc := func(n int) int { return n + 1 }
	e, err := Build(`map(xs, inc(#))`, WithFuncs(map[string]any{"inc": inc}))
	require.NoError(t, err)
	got, err := e.Eval(context.Background(), map[string]any{"xs": []int{1, 2}})
	require.NoError(t, err)
	assert.Equal(t, []any{2, 3}, got)
	assert.Equal(t, []string{"xs"}, e.Inputs())
}

func TestGraphShape(t *testing.T) {
	e, err := Build(`(a + b) * a`)
	require.NoError(t, err)

	assert.Equal(t, []string{"a", "b"}, e.Inputs())
	assert.Equal(t, 3, e.Depth(), "var -> + -> *")
	// var_a, var_b, +, *, result: a is one component fanned out twice.
	assert.Equal(t, 5, e.Mesh().Components().Len())
	a := e.Mesh().ComponentByName("var_a")
	require.NotNil(t, a)
	assert.Equal(t, 2, a.OutputByName(OutputPort).Pipes().Len())

	plus := e.Mesh().ComponentByName("op_2")
	require.NotNil(t, plus)
	assert.Equal(t, "a + b", plus.Description())
}

func TestLetIsComputedOnce(t *testing.T) {
	var calls atomic.Int32
	slow := func(n int) int { calls.Add(1); return n }
	e, err := Build(`let v = slow(a); v + v * v`, WithFuncs(map[string]any{"slow": slow}))
	require.NoError(t, err)
	got, err := e.Eval(context.Background(), map[string]any{"a": 3})
	require.NoError(t, err)
	assert.Equal(t, 12, got)
	assert.Equal(t, int32(1), calls.Load())
}

func TestRunsTakeDepthCycles(t *testing.T) {
	e, err := Build(`((a + 1) * 2 - 3) / 4`)
	require.NoError(t, err)
	assert.Equal(t, 5, e.Depth())

	_, err = e.Eval(context.Background(), map[string]any{"a": 1})
	require.NoError(t, err)
	// Depth cycles to the root, one for the result component, one idle cycle.
	assert.Equal(t, e.Depth()+2, e.LastRun().Cycles.Len())
}

func TestErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("parse", func(t *testing.T) {
		_, err := Build(`a +`)
		require.ErrorContains(t, err, "parse")
	})
	t.Run("missing input", func(t *testing.T) {
		e, err := Build(`a + b`)
		require.NoError(t, err)
		_, err = e.Eval(ctx, map[string]any{"a": 1})
		require.ErrorIs(t, err, ErrMissingInput)
	})
	t.Run("runtime error names the subexpression", func(t *testing.T) {
		e, err := Build(`1 + a % b`)
		require.NoError(t, err)
		_, err = e.Eval(ctx, map[string]any{"a": 1, "b": 0})
		require.ErrorContains(t, err, "a % b")
	})
	t.Run("function error", func(t *testing.T) {
		boom := func() (int, error) { return 0, errors.New("boom") }
		e, err := Build(`boom() + 1`, WithFuncs(map[string]any{"boom": boom}))
		require.NoError(t, err)
		_, err = e.Eval(ctx, nil)
		require.ErrorContains(t, err, "boom")
	})
	t.Run("non-bool condition", func(t *testing.T) {
		e, err := Build(`a ? 1 : 2`)
		require.NoError(t, err)
		_, err = e.Eval(ctx, map[string]any{"a": 3})
		require.ErrorContains(t, err, "want bool, got int")
	})
}

// The error of the branch that is not taken is dropped.
func TestUntakenBranchErrorsAreDropped(t *testing.T) {
	ctx := context.Background()
	for _, src := range []string{
		`b == 0 ? 0 : a % b`,
		`b != 0 && a % b > 1`,
		`b == 0 || a % b > 1`,
	} {
		t.Run(src, func(t *testing.T) {
			e, err := Build(src)
			require.NoError(t, err)
			_, err = e.Eval(ctx, map[string]any{"a": 1, "b": 0})
			require.NoError(t, err)
		})
	}
}

func TestReuse(t *testing.T) {
	e, err := Build(`a * b`)
	require.NoError(t, err)
	for i := range 5 {
		got, evalErr := e.Eval(context.Background(), map[string]any{"a": i, "b": 10})
		require.NoError(t, evalErr)
		assert.Equal(t, i*10, got)
	}

	// A failed run does not poison the next one.
	_, err = e.Eval(context.Background(), map[string]any{"a": "x", "b": 10})
	require.Error(t, err)
	got, err := e.Eval(context.Background(), map[string]any{"a": 2, "b": 3})
	require.NoError(t, err)
	assert.Equal(t, 6, got)
}

func TestMeshOptions(t *testing.T) {
	e, err := Build(`a + 1`, WithMeshName("calc"), WithMeshOptions(fmesh.WithCyclesLimit(2)))
	require.NoError(t, err)
	assert.Equal(t, "calc", e.Mesh().Name())
	assert.Equal(t, `a + 1`, e.Source())
	_, err = e.Eval(context.Background(), map[string]any{"a": 1})
	require.ErrorIs(t, err, fmesh.ErrReachedMaxAllowedCycles)
}

func TestNamesAreUnique(t *testing.T) {
	e, err := Build(`a + a + a + 1 + 1`)
	require.NoError(t, err)
	seen := map[string]bool{}
	for c := range e.Mesh().Components().All() {
		assert.False(t, seen[c.Name()], c.Name())
		seen[c.Name()] = true
		assert.False(t, strings.ContainsAny(c.Name(), " ."), c.Name())
	}
}

func ExampleBuild() {
	e, err := Build(`(a + b) * max(a, c) > 10 ? "high" : "low"`)
	if err != nil {
		fmt.Println(err)
		return
	}
	v, err := e.Eval(context.Background(), map[string]any{"a": 1, "b": 2, "c": 9})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(v, e.Inputs(), "depth", e.Depth())
	// Output:
	// high [a b c] depth 5
}
