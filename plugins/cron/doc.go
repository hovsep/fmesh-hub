// Package cron runs jobs on a cycle schedule: every N-th cycle of a run, at
// given cycles, or whenever a predicate on the cycle number holds.
//
//	fm, err := fmesh.New("sim", fmesh.WithPlugins(cron.New(
//		cron.Every(10, tick),                                  // cycles 10, 20, 30 ...
//		cron.Every(5, sample, cron.WithOffset(2), cron.WithTimes(3)), // cycles 2, 7, 12
//	)))
//
// A job runs between cycles, in a BeforeCycle hook by default, so signals it
// puts on input ports activate their components in that same cycle. With
// [WithAfterCycle] it runs after the cycle's activations and before the drain,
// which suits observing a cycle, not feeding one.
//
// A schedule does not keep a mesh alive and is not a wall clock: it counts
// cycles, and the run still ends naturally after a cycle in which nothing
// activated. A job due after that never fires. To keep jobs firing, keep
// something in the mesh busy, for example a component that loops a signal
// back to itself.
package cron
