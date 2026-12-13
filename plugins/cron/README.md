# cron: run a job every N-th cycle

Simulations need clocks, load generators need periodic injection, long runs need a sample every
so often. All of that is "do X on cycle N, 2N, 3N", and a `BeforeCycle` hook with
`cycle % n` does it, once. `cron` gives the pattern a name, plus offsets, limits and several
schedules per mesh:

```go
import "github.com/hovsep/fmesh-hub/plugins/cron"

fm, err := fmesh.New("sim", fmesh.WithPlugins(cron.New(
    cron.Every(10, tick),                                  // cycles 10, 20, 30 ...
    cron.Every(5, sample, cron.Offset(2), cron.Times(3)), // cycles 2, 7, 12
    cron.At([]int{1, 100}, snapshot),                      // cycles 1 and 100
    cron.When(func(c int) bool { return c%7 == 0 }, check),
)))
```

A job is `func(ctx context.Context, c *fmesh.CycleContext) error`. It may do anything a cycle
hook may: put signals on ports, read state, record metrics, return an error to stop the run.

## Schedules

| Constructor | Fires on |
|---|---|
| `cron.Every(n, job)` | cycles `n, 2n, 3n, ...` |
| `cron.Every(n, job, cron.Offset(k))` | cycles `k, k+n, k+2n, ...` |
| `cron.At(cycles, job)` | the listed cycles |
| `cron.When(pred, job)` | every cycle for which `pred(cycle)` is true |

Options for any schedule:

- `cron.Times(k)`: stop after `k` runs of the job.
- `cron.AfterCycle()`: run after the cycle's activations, before the drain, instead of before them.

## Semantics

- **Phase.** By default a job runs in `BeforeCycle`, so signals it puts on input ports activate
  their components in that same cycle. `AfterCycle()` runs it after the activations; the cycle's
  activation results are visible in `c.Cycle`.
- **Cycle numbers restart with every `Run`**, and so does `Times`: a schedule follows the run,
  not the mesh's lifetime.
- **Order.** Schedules due in the same cycle and phase run in the order given to `New`.
- **Errors.** A failing job fails the cycle like any failing cycle hook: the run stops and returns
  the error, wrapped with the schedule and the cycle (`cron every 10, cycle 20: ...`).
- **A schedule does not keep a mesh alive.** The run still ends naturally after a cycle in which
  nothing activated. A job due after that never fires. To keep jobs firing on an idle mesh, keep
  something busy (a component looping a signal back to itself), or feed the mesh from outside with
  `fmesh.WithInbox`. A job that puts signals every cycle does keep the mesh running, by activating
  something, until the cycle or time limit.
- **Invalid schedules fail `fmesh.New`**: interval or offset below 1, a cycle below 1 in `At`, a
  nil job or predicate, negative `Times`. All wrap `cron.ErrInvalidSchedule`.
- A `Schedule` holds its run count (`Fired()`), so give each mesh its own.

## Install

```bash
go get github.com/hovsep/fmesh-hub/plugins/cron
```

## More

- [Hooks wiki page](https://github.com/hovsep/fmesh/wiki/501.-Hooks): cycle hooks and what they
  may do.
- [API reference](https://pkg.go.dev/github.com/hovsep/fmesh-hub/plugins/cron).
