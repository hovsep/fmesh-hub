package cron

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// busyMesh returns a mesh whose "ticker" loops a signal back to itself until it
// has activated n times, so a run lasts n cycles plus the final idle one.
func busyMesh(t *testing.T, n int, opts ...fmesh.Option) *fmesh.FMesh {
	t.Helper()
	ticker := mustComponent("ticker",
		component.WithInputs("tick"),
		component.WithOutputs("tick"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			count := this.State().GetOrDefault("count", 0).(int) + 1
			this.State().Set("count", count)
			if count < n {
				return this.OutputByName("tick").PutSignals(signal.New(count))
			}
			return nil
		}),
	)
	require.NoError(t, ticker.LoopbackPipe("tick", "tick"))
	fm, err := fmesh.New("mesh", opts...)
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(ticker))
	return fm
}

func kick(t *testing.T, fm *fmesh.FMesh) {
	t.Helper()
	ticker := fm.ComponentByName("ticker")
	ticker.ResetState()
	require.NoError(t, ticker.InputByName("tick").PutSignals(signal.New(0)))
}

// recorder returns a job that appends the cycle number to *got.
func recorder(got *[]int) Job {
	return func(_ context.Context, c *fmesh.CycleContext) error {
		*got = append(*got, c.Cycle.Number())
		return nil
	}
}

func run(t *testing.T, fm *fmesh.FMesh) {
	t.Helper()
	_, err := fm.Run(context.Background())
	require.NoError(t, err)
}

func TestSchedules(t *testing.T) {
	tests := []struct {
		name     string
		schedule func(job Job) *Schedule
		want     []int
	}{
		{name: "every", schedule: func(j Job) *Schedule { return Every(3, j) }, want: []int{3, 6, 9, 12, 15}},
		{name: "every cycle", schedule: func(j Job) *Schedule { return Every(1, j, WithTimes(4)) }, want: []int{1, 2, 3, 4}},
		{name: "offset and times", schedule: func(j Job) *Schedule { return Every(5, j, WithOffset(2), WithTimes(3)) }, want: []int{2, 7, 12}},
		{name: "offset 1", schedule: func(j Job) *Schedule { return Every(4, j, WithOffset(1)) }, want: []int{1, 5, 9, 13}},
		{name: "at", schedule: func(j Job) *Schedule { return At([]int{1, 4, 99}, j) }, want: []int{1, 4}},
		{name: "when", schedule: func(j Job) *Schedule {
			return When(func(c int) bool { return c*c > 100 }, j, WithTimes(2))
		}, want: []int{11, 12}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []int
			// 14 busy cycles plus the idle one that ends the run: 15 cycles.
			fm := busyMesh(t, 14, WithSchedules(tt.schedule(recorder(&got))))
			kick(t, fm)
			run(t, fm)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTimesResetsPerRun(t *testing.T) {
	var got []int
	s := Every(2, recorder(&got), WithTimes(2))
	fm := busyMesh(t, 10, WithSchedules(s))

	kick(t, fm)
	run(t, fm)
	kick(t, fm)
	run(t, fm)

	assert.Equal(t, []int{2, 4, 2, 4}, got, "cycle numbers and WithTimes restart with each Run")
	assert.Equal(t, 2, s.Fired())
}

// A schedule does not keep a mesh alive: the run ends after the first idle
// cycle, before the job is due.
func TestDoesNotKeepMeshAlive(t *testing.T) {
	var got []int
	fm := busyMesh(t, 3, WithSchedules(Every(10, recorder(&got))))
	kick(t, fm)
	run(t, fm)
	assert.Empty(t, got)
}

// A BeforeCycle job's signals activate their component in that same cycle.
func TestBeforeCycleFeedsSameCycle(t *testing.T) {
	var activatedIn []int
	sink := mustComponent("sink",
		component.WithInputs("in"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			activatedIn = append(activatedIn, this.InputByName("in").Signals().Len())
			return nil
		}),
	)
	inject := func(_ context.Context, c *fmesh.CycleContext) error {
		return c.FMesh.ComponentByName("sink").InputByName("in").PutSignals(signal.New(c.Cycle.Number()))
	}
	fm, err := fmesh.New("mesh", WithSchedules(Every(1, inject, WithTimes(3))))
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(sink))

	_, err = fm.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []int{1, 1, 1}, activatedIn, "one activation per injected cycle, then the mesh settles")
}

// An AfterCycle job sees the cycle's activation results.
func TestAfterCycleSeesActivations(t *testing.T) {
	var activated []bool
	probe := func(_ context.Context, c *fmesh.CycleContext) error {
		activated = append(activated, c.Cycle.HasActivatedComponents())
		return nil
	}
	fm := busyMesh(t, 2, WithSchedules(Every(1, probe, WithAfterCycle())))
	kick(t, fm)
	run(t, fm)
	assert.Equal(t, []bool{true, true, false}, activated)
}

func TestPhaseOrder(t *testing.T) {
	var got []string
	note := func(s string) Job {
		return func(context.Context, *fmesh.CycleContext) error { got = append(got, s); return nil }
	}
	fm := busyMesh(t, 1, WithSchedules(
		At([]int{1}, note("after"), WithAfterCycle()),
		At([]int{1}, note("before-1")),
		At([]int{1}, note("before-2")),
	))
	kick(t, fm)
	run(t, fm)
	assert.Equal(t, []string{"before-1", "before-2", "after"}, got)
}

func TestJobErrorStopsRun(t *testing.T) {
	boom := errors.New("boom")
	var got []int
	fm := busyMesh(t, 10, WithSchedules(
		Every(1, recorder(&got)),
		At([]int{3}, func(context.Context, *fmesh.CycleContext) error { return boom }),
	))
	kick(t, fm)
	_, err := fm.Run(context.Background())
	require.ErrorIs(t, err, boom)
	require.ErrorContains(t, err, "cron at [3], cycle 3")
	assert.Equal(t, []int{1, 2, 3}, got)
}

func TestInvalidSchedules(t *testing.T) {
	job := func(context.Context, *fmesh.CycleContext) error { return nil }
	tests := []struct {
		name     string
		schedule *Schedule
		want     string
	}{
		{"zero interval", Every(0, job), "interval must be at least 1"},
		{"zero offset", Every(2, job, WithOffset(0)), "offset 0 must be at least 1"},
		{"nil job", Every(2, nil), "nil job"},
		{"zero times", Every(2, job, WithTimes(0)), "WithTimes(0) must be at least 1"},
		{"no cycles", At(nil, job), "no cycles"},
		{"zero offset on at", At([]int{1}, job, WithOffset(0)), "WithOffset applies to Every only"},
		{"every error joins apply error", Every(0, nil), "nil job"},
		{"cycle 0", At([]int{0}, job), "cycle 0 must be at least 1"},
		{"offset on at", At([]int{1}, job, WithOffset(3)), "WithOffset applies to Every only"},
		{"nil predicate", When(nil, job), "nil predicate"},
		{"nil schedule", nil, "nil schedule"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := fmesh.New("mesh", WithSchedules(tt.schedule))
			require.ErrorIs(t, err, ErrInvalidSchedule)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestAfterPhaseSkippedWhenBeforeFails(t *testing.T) {
	boom := errors.New("boom")
	var after []int
	fm := busyMesh(t, 5, WithSchedules(
		At([]int{2}, func(context.Context, *fmesh.CycleContext) error { return boom }),
		Every(1, recorder(&after), WithAfterCycle()),
	))
	kick(t, fm)
	_, err := fm.Run(context.Background())
	require.ErrorIs(t, err, boom)
	assert.Equal(t, []int{1}, after)
}

func TestOneMeshPerCron(t *testing.T) {
	job := func(context.Context, *fmesh.CycleContext) error { return nil }
	opt := WithSchedules(Every(1, job))
	_, err := fmesh.New("first", opt)
	require.NoError(t, err)

	_, err = fmesh.New("second", opt)
	require.ErrorContains(t, err, "this WithSchedules option already belongs to another mesh")

	shared := Every(1, job)
	_, err = fmesh.New("third", WithSchedules(shared))
	require.NoError(t, err)
	_, err = fmesh.New("fourth", WithSchedules(shared))
	require.ErrorContains(t, err, "schedule already belongs to another WithSchedules option")
}

// A mesh holds one cron plugin: two WithSchedules are a duplicate, not a merge.
func TestOneWithSchedulesPerMesh(t *testing.T) {
	job := func(context.Context, *fmesh.CycleContext) error { return nil }
	_, err := fmesh.New("mesh", WithSchedules(Every(1, job)), WithSchedules(Every(2, job)))
	require.ErrorContains(t, err, "plugin cron already registered")
}

// After-cycle signals on a component that activated in the cycle are cleared by
// the drain: the phase is for observing.
func TestAfterCycleInjectionIsLost(t *testing.T) {
	activations := 0
	worker := mustComponent("worker",
		component.WithInputs("in"),
		component.WithActivationFunc(func(context.Context, *component.Component) error {
			activations++
			return nil
		}),
	)
	inject := func(_ context.Context, c *fmesh.CycleContext) error {
		return c.FMesh.ComponentByName("worker").InputByName("in").PutSignals(signal.New("late"))
	}
	fm, err := fmesh.New("mesh", WithSchedules(At([]int{1}, inject, WithAfterCycle())))
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(worker))
	require.NoError(t, worker.InputByName("in").PutSignals(signal.New("seed")))

	_, err = fm.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, activations)
	assert.False(t, worker.InputByName("in").HasSignals())
}

func ExampleWithSchedules() {
	// A heartbeat feeds the monitor on cycles 1, 2 and 3; a sampler looks at
	// every second cycle. Once the heartbeats stop, the mesh settles.
	monitor, err := component.New("monitor",
		component.WithInputs("beat"),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	beat := func(_ context.Context, c *fmesh.CycleContext) error {
		return c.FMesh.ComponentByName("monitor").InputByName("beat").PutSignals(signal.New(c.Cycle.Number()))
	}
	sample := func(_ context.Context, c *fmesh.CycleContext) error {
		fmt.Println("sample at cycle", c.Cycle.Number())
		return nil
	}

	fm, err := fmesh.New("heartbeat", WithSchedules(
		Every(1, beat, WithTimes(3)),
		Every(2, sample),
	))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := fm.AddComponents(monitor); err != nil {
		fmt.Println(err)
		return
	}
	if _, err := fm.Run(context.Background()); err != nil {
		fmt.Println(err)
	}
	// Output:
	// sample at cycle 2
	// sample at cycle 4
}
