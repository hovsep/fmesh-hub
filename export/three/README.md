# three

Export an [F-Mesh](https://github.com/hovsep/fmesh) mesh as a walkable 3D scene: one HTML file you
open in a browser and walk through in first person.

- **Static scene:** components are buildings, ports are sockets on their walls (inputs on the west
  wall, outputs on the east), and pipes are glowing cables between sockets.
- **Per-cycle scenes:** one page per cycle. Each building is colored by its activation result.
  Click a building to see its ports, its result and its error.
- The output is deterministic: equal meshes give byte-identical pages.
- The export only reads the mesh. It never changes it.

The page holds the scene and the viewer. It loads [Three.js](https://threejs.org) 0.170.0 from
cdn.jsdelivr.net when it opens, so viewing it needs an internet connection.

`New(opts...)` returns an `Exporter`. It implements this module's
[`export.Exporter`](https://pkg.go.dev/github.com/hovsep/fmesh-hub/export), like every format in this
module. It holds only its options: reuse one value for many meshes.

## Install

```sh
go get github.com/hovsep/fmesh-hub/export/three
```

## Static scene

```go
import "github.com/hovsep/fmesh-hub/export/three"

e := three.New()
// ... build fm: add components and pipes ...

page, err := e.Export(fm)
if err != nil {
    return err
}
if err := os.WriteFile("mesh.html", page, 0o644); err != nil {
    return err
}
```

## Per-cycle scenes

```go
e := three.New()
// ... build and seed fm ...

ri, err := fm.Run(ctx)
if err != nil {
    return err
}
for c := range ri.Cycles.All() {
    page, err := e.ExportCycle(fm, c) // one scene for cycle c
    if err != nil {
        return err
    }
    if err := os.WriteFile(fmt.Sprintf("cycle-%03d.html", c.Number()), page, 0o644); err != nil {
        return err
    }
}
```

To export while the mesh runs, call `ExportCycle` from an `AfterCycle` hook. This also gets every
cycle when `fmesh.WithCyclesHistoryLimit` drops old ones from `ri.Cycles`:

```go
err := fm.SetupHooks(func(h *fmesh.Hooks) {
    h.AfterCycle(func(ctx context.Context, cc *fmesh.CycleContext) error {
        page, err := e.ExportCycle(cc.FMesh, cc.Cycle)
        if err != nil {
            return err
        }
        // ... write or send page ...
        return nil
    })
})
if err != nil {
    return err
}
```

- The title shows the cycle number.
- A component with no activation result in a cycle counts as "no input".
- Default colors: green = OK, grey = no input, red = error, pink = panic, orange = hook failed,
  brown = state store failed, blue / purple = waiting (dropping / keeping inputs).
- Change one color with `WithResultColor`. The others keep their defaults.

## Options

| Option | Effect |
|---|---|
| `WithSpacing(40)` | Distance between the centers of neighboring buildings: `28` by default, at least `16` |
| `WithResultColor(code, color)` | Building color for one activation result code (a CSS color name or `#rrggbb`) |

`New` does not check the spacing. `Export` and `ExportCycle` return an error for one below 16, or
one that is not a finite number.

## View

Open the HTML file in a browser and click **Enter world**.

| Key | Action |
|---|---|
| `W` `A` `S` `D` | Walk |
| Mouse | Look around |
| `Space` | Jump |
| `Shift` | Sprint |
| Click | Inspect the building under the crosshair |
| `Esc` | Release the mouse |
