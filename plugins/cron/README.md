# cron: run a job every N-th cycle

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/plugins/cron/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

Simulations need clocks, load generators need periodic injection, long runs need a sample every
so often. All of that is "do X on cycle N, 2N, 3N", and a `BeforeCycle` hook with
`cycle % n` does it, once. `cron` gives the pattern a name, plus offsets, limits and several
schedules per mesh:

```go
import "github.com/hovsep/fmesh-hub/plugins/cron"

fm, err := fmesh.New("sim", cron.WithSchedules(
    cron.Every(10, tick),                                  // cycles 10, 20, 30 ...
    cron.Every(5, sample, cron.WithOffset(2), cron.WithTimes(3)), // cycles 2, 7, 12
    cron.At([]int{1, 100}, snapshot),                      // cycles 1 and 100
    cron.When(func(c int) bool { return c%7 == 0 }, check),
))
```

`cron.WithSchedules` is a mesh option that adds the `cron` plugin. A mesh holds one, so pass every
schedule in one call; a second `WithSchedules` on the same mesh fails `fmesh.New`.

A job is `func(ctx context.Context, c *fmesh.CycleContext) error`. It may do anything a cycle
hook may: put signals on ports, read state, record metrics, return an error to stop the run.

## Schedules

| Constructor | Fires on |
|---|---|
| `cron.Every(n, job)` | cycles `n, 2n, 3n, ...` |
| `cron.Every(n, job, cron.WithOffset(k))` | cycles `k, k+n, k+2n, ...` |
| `cron.At(cycles, job)` | the listed cycles |
| `cron.When(pred, job)` | every cycle for which `pred(cycle)` is true |

Options for any schedule:

- `cron.WithTimes(k)`: stop after `k` runs of the job (`k` at least 1; a failed run counts).
- `cron.WithAfterCycle()`: run after the cycle's activations, before the drain, instead of before them.

## Semantics

- **Phase.** By default a job runs in `BeforeCycle`, so signals it puts on input ports activate
  their components in that same cycle. `WithAfterCycle()` runs it after the activations; the
  cycle's activation results are visible in `c.Cycle`. That phase is for **observing**, not
  feeding: the drain clears the inputs of every component that activated in the cycle, so a
  signal put there is lost, and on the final idle cycle it stays behind as the next run's seed.
- **Cycle numbers restart with every `Run`**, and so does `WithTimes`: a schedule follows the run,
  not the mesh's lifetime.
- **Order.** Schedules due in the same cycle and phase run in the order given to `WithSchedules`.
- **Errors.** A failing job fails the cycle like any failing cycle hook: the run stops and returns
  the error, wrapped with the schedule and the cycle (`cron every 10, cycle 20: ...`). The first
  failing job ends its phase: later jobs of that cycle do not run, and neither do the after-cycle
  jobs of a cycle whose before-cycle job failed.
- **A schedule does not keep a mesh alive, and it is not a wall clock.** It counts cycles. The run
  still ends naturally after a cycle in which nothing activated, and a job due after that never
  fires. To keep jobs firing, keep something busy (a component looping a signal back to itself).
  A job that puts signals every cycle also keeps the mesh running, until the cycle or time limit.
  An inbox (`fmesh.WithInbox`) does not help here: a mesh waiting on its inbox runs no cycles.
- **Invalid schedules fail `fmesh.New`**: interval or offset below 1, `WithOffset` on `At` or
  `When`, an empty or non-positive cycle list, a nil job or predicate, `WithTimes` below 1. All
  wrap `cron.ErrInvalidSchedule`.
- A `WithSchedules` option and its schedules hold per-run counters (`Fired()`), so each belongs
  to one mesh. Passing one to a second mesh fails that mesh's `New`.

## Install

```bash
go get github.com/hovsep/fmesh-hub/plugins/cron
```

## More

- [Hooks wiki page](https://github.com/hovsep/fmesh/wiki/501.-Hooks): cycle hooks and what they
  may do.
- [API reference](https://pkg.go.dev/github.com/hovsep/fmesh-hub/plugins/cron).
