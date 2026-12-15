# debugger: step through a mesh in the browser

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/tools/debugger/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

Run a mesh one cycle at a time, stop on breakpoints, and look at the graph, the signals on every
port, component state and the last cycle's activation results in a web UI.

```go
import "github.com/hovsep/fmesh-hub/tools/debugger"

fm, err := fmesh.New("app", fmesh.WithUnlimitedTime()) // see "Time limit" below
// ... add components, put the first signals ...

d, err := debugger.New(fm, debugger.WithBreakpoints(debugger.OnComponent("parser")))
go http.ListenAndServe("localhost:8080", d.Handler())

ri, err := fm.Run(ctx) // pauses before cycle 1; drive it from http://localhost:8080
```

## The UI

![The debugger paused on a breakpoint at "report", showing the nine signals waiting on its input](docs/screenshot.png)

- **Graph**: components in columns by pipe depth, input ports on the left, outputs on the right,
  pipes between them. A port shows how many signals it holds. Blue components hold input signals
  and activate in the next cycle; a green border marks a component that activated in the last
  cycle, red one that failed.
- **Step / Continue / Pause**, and the cycle number and mode in the header.
- **Breakpoints**: click a component name to break when it activates, an input port to break
  when it receives signals; click again, or the entry in the list, to remove it.
- **Details** on hover: description, metadata, state, every signal with payload, type and
  metadata, the last activation result and error.

It is one embedded page with plain JavaScript and no build step. It gets live updates through
server-sent events.

## How it works

The debugger pauses **only between cycles**, in a `BeforeCycle` hook. Nothing else runs then, so
every snapshot is consistent and the UI never races with an activation.

- A **component breakpoint** hits before a cycle in which the component will activate: it holds
  input signals. A **port breakpoint** hits before a cycle in which that input port holds signals.
  So a breakpoint stops *before* the activation, with its inputs visible.
- `Step` runs one cycle. `Continue` runs to the next breakpoint, `Pause` or the end of the run.
  Every `Run` starts paused again.
- Cancelling the run's context while paused ends the run with a `beforeCycle hook failed` error
  wrapping the context's error: `errors.Is(err, context.Canceled)` (or `DeadlineExceeded`)
  holds, fmesh's own stop sentinels do not.
- Between runs, `Continue` makes the next run start running; otherwise it starts paused.
- **Call `New` after installing other plugins.** Cycle hooks run in registration order, and a
  `BeforeCycle` hook registered after the debugger's can change signals after the snapshot.
- A component waiting for more inputs while keeping its inputs activates every cycle, so a
  breakpoint on it hits at every boundary.
- A [`feed`](../../plugins/feed) is attached in `fmesh.New`, before the debugger, so the signals it
  delivers are on their ports in the snapshot of that boundary.

The same controls are methods, for tests and other front-ends: `Step`, `Continue`, `Pause`,
`Break`, `Clear`, `Breakpoints`, `Mode`, `Snapshot`, `WaitPaused`. `Handler` serves the UI and a
small JSON API (`/api/snapshot`, `/api/events`, `/api/step`, `/api/continue`, `/api/pause`,
`/api/breakpoints`).

## Time limit

Time spent paused counts against the mesh's time limit, and fmesh's default is 5 seconds. Build
a mesh you debug with `fmesh.WithUnlimitedTime()` or a long `fmesh.WithTimeLimit`, or the run ends
with a deadline error while you look at it.

## Limits

- No pausing in the middle of a cycle: components of one cycle activate concurrently.
- Read-only: signals and state cannot be edited while paused.
- No stepping backwards; there is no run recorder.
- Payloads and state values are shown with `fmt` (`%v` and `%T`).
- No authentication: serve the handler on localhost. Requests for any host name other than
  `localhost`, `127.0.0.1` or `[::1]` get 403 (DNS rebinding); `WithAllowedHosts` adds names.
  Cross-origin requests that change state are refused.
- `New` must be called before `Run`, and attaches to one mesh.

## Install

```bash
go get github.com/hovsep/fmesh-hub/tools/debugger
```
