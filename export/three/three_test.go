package three

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-hub/export"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/cycle"
	"github.com/hovsep/fmesh/port"
	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustNewFMesh(t *testing.T, name string, opts ...fmesh.Option) *fmesh.FMesh {
	t.Helper()
	fm, err := fmesh.New(name, opts...)
	require.NoError(t, err)
	return fm
}

func mustNewComponent(t *testing.T, name string, opts ...component.Option) *component.Component {
	t.Helper()
	c, err := component.New(name, opts...)
	require.NoError(t, err)
	return c
}

// pairMesh builds src -> dst; dst fails when failDst is set.
func pairMesh(t *testing.T, failDst bool) *fmesh.FMesh {
	t.Helper()
	src := mustNewComponent(t, "src",
		component.WithDescription(`says "hi"`),
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("out").PutSignalGroups(this.InputByName("in").Signals())
		}))
	dst := mustNewComponent(t, "dst",
		component.WithInputs("in"),
		component.WithActivationFunc(func(context.Context, *component.Component) error {
			if failDst {
				return errors.New("boom")
			}
			return nil
		}))
	require.NoError(t, src.OutputByName("out").PipeTo(dst.InputByName("in")))

	fm := mustNewFMesh(t, "pair", fmesh.WithErrorHandlingStrategy(fmesh.IgnoreAll))
	require.NoError(t, fm.AddComponents(src, dst))
	require.NoError(t, src.InputByName("in").PutSignals(signal.New(1)))
	return fm
}

// oneMesh builds a mesh with one component and no pipes.
func oneMesh(t *testing.T) *fmesh.FMesh {
	t.Helper()
	fm := mustNewFMesh(t, "one")
	require.NoError(t, fm.AddComponents(mustNewComponent(t, "c",
		component.WithInputs("in"),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }))))
	return fm
}

// runAndExportCycles runs fm and exports every cycle of the run, in order.
func runAndExportCycles(t *testing.T, e *Exporter, fm *fmesh.FMesh) []string {
	t.Helper()
	ri, err := fm.Run(t.Context())
	require.NoError(t, err)
	pages := make([]string, 0, ri.Cycles.Len())
	for c := range ri.Cycles.All() {
		page, err := e.ExportCycle(fm, c)
		require.NoError(t, err)
		pages = append(pages, string(page))
	}
	return pages
}

// sceneOf returns the scene JSON embedded in an exported page.
func sceneOf(t *testing.T, page string) string {
	t.Helper()
	const open = `<script type="application/json" id="scene">`
	_, rest, ok := strings.Cut(page, open)
	require.True(t, ok, "page has no scene")
	data, _, ok := strings.Cut(rest, "</script>")
	require.True(t, ok, "scene is not closed")
	return data
}

const pairScene = `{"name":"pair","spacing":28,"components":[` +
	`{"id":"c1","name":"dst","x":-14,"z":0,"inputs":[{"id":"p1","name":"in"}],"outputs":[]},` +
	`{"id":"c2","name":"src","description":"says \"hi\"","x":14,"z":0,"inputs":[{"id":"p2","name":"in"}],"outputs":[{"id":"p3","name":"out"}]}` +
	`],"pipes":[{"from":"p3","to":"p1"}]}`

func TestExporter_Export(t *testing.T) {
	t.Run("scene of the structure", func(t *testing.T) {
		got, err := New().Export(pairMesh(t, false))
		require.NoError(t, err)
		assert.JSONEq(t, pairScene, sceneOf(t, string(got)))
		assert.Contains(t, string(got), "<title>pair</title>")
	})

	t.Run("page loads a pinned Three.js through an import map", func(t *testing.T) {
		got, err := New().Export(pairMesh(t, false))
		require.NoError(t, err)
		page := string(got)
		assert.True(t, strings.HasPrefix(page, "<!doctype html>"))
		assert.Contains(t, page, `"three": "https://cdn.jsdelivr.net/npm/three@0.170.0/build/three.module.js"`)
		assert.Contains(t, page, `"three/addons/": "https://cdn.jsdelivr.net/npm/three@0.170.0/examples/jsm/"`)
		assert.Contains(t, page, `import * as THREE from 'three';`)
		assert.NotContains(t, page, "__FMESH_", "every placeholder is filled")
	})

	t.Run("deterministic", func(t *testing.T) {
		first, err := New().Export(pairMesh(t, false))
		require.NoError(t, err)
		for range 10 {
			again, err := New().Export(pairMesh(t, false))
			require.NoError(t, err)
			assert.Equal(t, string(first), string(again))
		}
	})

	t.Run("escapes awkward names", func(t *testing.T) {
		name := "a.b: \"c\" </script><b>x</b> & ${y}\nz"
		c := mustNewComponent(t, name,
			component.WithDescription("line\\one\n  two"),
			component.WithInputs(`in: 1.2`),
			component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }))
		fm := mustNewFMesh(t, `mesh </title><script>alert(1)</script>`)
		require.NoError(t, fm.AddComponents(c))

		got, err := New().Export(fm)
		require.NoError(t, err)
		page := string(got)
		assert.Contains(t, page, "<title>mesh &lt;/title&gt;&lt;script&gt;alert(1)&lt;/script&gt;</title>")
		assert.NotContains(t, page, "<b>x</b>")

		var s scene
		require.NoError(t, json.Unmarshal([]byte(sceneOf(t, page)), &s))
		require.Len(t, s.Components, 1)
		assert.Equal(t, name, s.Components[0].Name, "names reach the page unchanged")
		assert.Equal(t, "line\\one\n  two", s.Components[0].Description)
		assert.Equal(t, "in: 1.2", s.Components[0].Inputs[0].Name)
	})

	t.Run("lays buildings out on a centered grid", func(t *testing.T) {
		fm := mustNewFMesh(t, "grid")
		for _, name := range []string{"a", "b", "c", "d", "e"} {
			require.NoError(t, fm.AddComponents(mustNewComponent(t, name,
				component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }))))
		}
		got, err := New().Export(fm)
		require.NoError(t, err)
		var s scene
		require.NoError(t, json.Unmarshal([]byte(sceneOf(t, string(got))), &s))
		positions := make([][2]float64, 0, len(s.Components))
		for _, b := range s.Components {
			positions = append(positions, [2]float64{b.X, b.Z})
		}
		assert.Equal(t, [][2]float64{{-28, -14}, {0, -14}, {28, -14}, {-28, 14}, {0, 14}}, positions)
	})

	t.Run("empty mesh", func(t *testing.T) {
		got, err := New().Export(mustNewFMesh(t, "empty"))
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"empty","spacing":28,"components":[],"pipes":[]}`, sceneOf(t, string(got)))
	})
}

func TestExporter_ExportCycle(t *testing.T) {
	t.Run("colors buildings by result", func(t *testing.T) {
		pages := runAndExportCycles(t, New(), pairMesh(t, true))
		require.GreaterOrEqual(t, len(pages), 2)

		assert.JSONEq(t, `{"name":"pair","cycle":2,"spacing":28,"components":[`+
			`{"id":"c1","name":"dst","x":-14,"z":0,"inputs":[{"id":"p1","name":"in"}],"outputs":[],`+
			`"status":"Failed","color":"#ff5d68","error":"component returned an error: boom"},`+
			`{"id":"c2","name":"src","description":"says \"hi\"","x":14,"z":0,"inputs":[{"id":"p2","name":"in"}],"outputs":[{"id":"p3","name":"out"}],`+
			`"status":"No input","color":"#8795a8"}`+
			`],"pipes":[{"from":"p3","to":"p1"}]}`, sceneOf(t, pages[1]))
		assert.Contains(t, pages[1], "<title>pair — cycle 2</title>")

		first := sceneOf(t, pages[0])
		assert.Contains(t, first, `"name":"dst","x":-14,"z":0,"inputs":[{"id":"p1","name":"in"}],"outputs":[],"status":"No input"`,
			"no result means no input")
		assert.Contains(t, first, `"status":"Success","color":"#38d996"`)
	})

	t.Run("WithResultColor changes one code and keeps the rest", func(t *testing.T) {
		pages := runAndExportCycles(t, New(WithResultColor(component.ActivationCodeOK, "teal")), pairMesh(t, true))
		first := sceneOf(t, pages[0])
		assert.Contains(t, first, `"color":"teal"`)
		assert.Contains(t, first, `"color":"#8795a8"`, "codes the option does not name keep their defaults")
		assert.NotContains(t, first, `"#38d996"`)
	})
}

func TestExporter_Options(t *testing.T) {
	t.Run("WithSpacing", func(t *testing.T) {
		got, err := New(WithSpacing(40)).Export(pairMesh(t, false))
		require.NoError(t, err)
		scene := sceneOf(t, string(got))
		assert.Contains(t, scene, `"spacing":40`)
		assert.Contains(t, scene, `"x":-20`)
	})

	for _, spacing := range []float64{15.9, 0, -30, math.NaN(), math.Inf(1)} {
		t.Run(fmt.Sprintf("rejects spacing %v", spacing), func(t *testing.T) {
			e := New(WithSpacing(spacing))
			fm := pairMesh(t, false)
			_, err := e.Export(fm)
			require.ErrorContains(t, err, "spacing must be a finite number of at least 16")
			_, err = e.ExportCycle(fm, cycle.New())
			require.ErrorContains(t, err, "spacing must be a finite number of at least 16")
		})
	}
}

func TestExporter_Reuse(t *testing.T) {
	// An exporter keeps no state between calls, so one value serves many meshes.
	e := New(WithSpacing(20))
	pair, other := pairMesh(t, false), oneMesh(t)

	first, err := e.Export(pair)
	require.NoError(t, err)
	fromOther, err := e.Export(other)
	require.NoError(t, err)
	again, err := e.Export(pair)
	require.NoError(t, err)
	fresh, err := New(WithSpacing(20)).Export(other)
	require.NoError(t, err)

	assert.Equal(t, string(first), string(again))
	assert.Equal(t, string(fresh), string(fromOther))
	assert.Contains(t, sceneOf(t, string(first)), `"spacing":20`, "options apply to every export")
}

func TestExporter_ExportCycleFromHook(t *testing.T) {
	// Streaming: one page per cycle while the mesh runs, equal to exporting
	// the recorded cycles afterwards.
	e := New()
	fm := pairMesh(t, true)
	var frames []string
	require.NoError(t, fm.SetupHooks(func(h *fmesh.Hooks) {
		h.AfterCycle(func(_ context.Context, cc *fmesh.CycleContext) error {
			page, err := e.ExportCycle(cc.FMesh, cc.Cycle)
			frames = append(frames, string(page))
			return err
		})
	}))

	ri, err := fm.Run(t.Context())
	require.NoError(t, err)
	require.Len(t, frames, ri.Cycles.Len())
	for i, c := range slices.Collect(ri.Cycles.All()) {
		want, err := e.ExportCycle(fm, c)
		require.NoError(t, err)
		assert.Equal(t, string(want), frames[i], "cycle %d", c.Number())
	}
}

func TestExporter_ExportCycleRejectsNilCycle(t *testing.T) {
	_, err := New().ExportCycle(oneMesh(t), nil)
	require.ErrorIs(t, err, export.ErrNilCycle)
}

func TestExporter_RejectsNilMesh(t *testing.T) {
	_, err := New().Export(nil)
	require.ErrorIs(t, err, export.ErrNilMesh)
	_, err = New().ExportCycle(nil, cycle.New())
	require.ErrorIs(t, err, export.ErrNilMesh)
}

// Every code a component can end a cycle with has a color.
func TestDefaultColors_EveryCode(t *testing.T) {
	colors := defaultColors()
	for code := component.ActivationCodeOK; code <= component.ActivationCodeWaitingForInputsKeep; code++ { // WaitingForInputsKeep is the last code: move the bound when fmesh adds one
		assert.NotEmpty(t, colors[code], code.String())
	}
}

// A pipe to a port of a component that is not in the mesh has nothing to point
// at, so the export fails instead of drawing half a pipe.
func TestExporter_RejectsPipeOutOfMesh(t *testing.T) {
	fm := mustNewFMesh(t, "fm")
	c := mustNewComponent(t, "c", component.WithOutputs("out"),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }))
	require.NoError(t, fm.AddComponents(c))
	stray, err := port.NewInput("stray")
	require.NoError(t, err)
	require.NoError(t, c.OutputByName("out").PipeTo(stray))

	_, err = New().Export(fm)
	require.ErrorContains(t, err, `pipe destination port "stray" is not in the mesh`)
}
