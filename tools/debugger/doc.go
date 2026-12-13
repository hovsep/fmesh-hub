// Package debugger steps an F-Mesh run one cycle at a time, stops on
// breakpoints, and serves a web UI that shows the graph, the signals on every
// port, component state and the last cycle's activation results.
//
//	fm, err := fmesh.New("app", fmesh.WithUnlimitedTime()) // pauses count against the time limit
//	d, err := debugger.New(fm)                 // installs the hooks, starts paused
//	go http.ListenAndServe("localhost:8080", d.Handler())
//	ri, err := fm.Run(ctx)                    // blocks while paused
//
// The debugger pauses only between cycles, in a BeforeCycle hook: nothing else
// runs then, so every snapshot is consistent and the UI never races with an
// activation. A breakpoint on a component hits before a cycle in which that
// component will activate (it holds input signals); a breakpoint on a port
// hits before a cycle in which that port holds signals.
//
// Time spent paused counts against the mesh's time limit (fmesh's default is
// 5s), so build a debugged mesh with fmesh.WithUnlimitedTime() or a long
// fmesh.WithTimeLimit.
//
// The UI is one embedded HTML page with plain JavaScript, no build step. The
// same controls are methods ([Debugger.Step], [Debugger.Continue],
// [Debugger.Pause], [Debugger.Break]) for tests and other front-ends.
package debugger
