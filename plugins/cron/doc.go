// Package cron runs jobs on a cycle schedule: every N-th cycle of a run, at
// given cycles, or whenever a predicate on the cycle number holds.
//
//	fm, err := fmesh.New("sim", fmesh.WithPlugins(cron.New(
//		cron.Every(10, tick),                                  // cycles 10, 20, 30 ...
//		cron.Every(5, sample, cron.Offset(2), cron.Times(3)), // cycles 2, 7, 12
//	)))
//
// A job runs between cycles, in a BeforeCycle hook by default, so signals it
// puts on input ports activate their components in that same cycle. With
// [AfterCycle] it runs after the cycle's activations and before the drain.
//
// A schedule does not keep a mesh alive: the run still ends naturally after a
// cycle in which nothing activated, and a job due after that never fires. Keep
// the mesh busy (a component that loops back on itself), or feed it through
// fmesh.WithInbox, when jobs must fire on an otherwise idle mesh.
package cron
