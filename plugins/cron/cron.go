package cron

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/hovsep/fmesh"
)

// PluginName is the name the plugin registers under.
const PluginName = "cron"

// ErrInvalidSchedule is returned by fmesh.New for a schedule that can never be valid.
var ErrInvalidSchedule = errors.New("invalid schedule")

// Job is the work a schedule runs. It gets the run context and the current
// cycle. An error fails the cycle like any failing BeforeCycle or AfterCycle
// hook: the run stops and returns it.
type Job func(ctx context.Context, c *fmesh.CycleContext) error

// phase is where in a cycle a job runs.
type phase int

const (
	before phase = iota // BeforeCycle: before the cycle's activations
	after               // AfterCycle: after the activations, before the drain
)

// Option configures one schedule.
type Option func(*Schedule)

// WithOffset sets the first cycle an [Every] schedule fires on. The default is
// the interval itself: Every(10) fires on 10, 20, 30; Every(10, WithOffset(1))
// on 1, 11, 21.
func WithOffset(cycle int) Option {
	return func(s *Schedule) { s.offset, s.offsetSet = cycle, true }
}

// WithTimes stops the schedule after its job has run n times in one run (n is
// at least 1). A run whose job failed counts.
func WithTimes(n int) Option {
	return func(s *Schedule) { s.times, s.timesSet = n, true }
}

// WithAfterCycle runs the job after the cycle's activations, before the drain,
// instead of before the activations. Use it to observe a cycle, not to feed
// one: the drain clears the inputs of every component that activated in the
// cycle, so signals put there are lost.
func WithAfterCycle() Option {
	return func(s *Schedule) { s.phase = after }
}

// Schedule is one job and the cycles it runs on. Build it with [Every], [At]
// or [When].
type Schedule struct {
	name      string
	job       Job
	due       func(cycle int) bool
	offset    int
	offsetSet bool
	times     int
	timesSet  bool
	phase     phase
	fired     int
	owner     *cron
	err       error
}

// Every runs job on every n-th cycle of a run, starting at cycle n, or at the
// cycle given by [WithOffset].
func Every(n int, job Job, opts ...Option) *Schedule {
	s := newSchedule(fmt.Sprintf("every %d", n), job, opts)
	if !s.offsetSet {
		s.offset = n
	}
	if n < 1 {
		s.fail("interval must be at least 1")
	}
	if s.offset < 1 {
		s.fail(fmt.Sprintf("offset %d must be at least 1", s.offset))
	}
	s.due = func(cycle int) bool {
		return cycle >= s.offset && (cycle-s.offset)%n == 0
	}
	return s
}

// At runs job on the listed cycles of a run.
func At(cycles []int, job Job, opts ...Option) *Schedule {
	set := slices.Clone(cycles)
	s := newSchedule(fmt.Sprintf("at %v", set), job, opts)
	if len(set) == 0 {
		s.fail("no cycles")
	}
	for _, c := range set {
		if c < 1 {
			s.fail(fmt.Sprintf("cycle %d must be at least 1", c))
		}
	}
	s.rejectOffset()
	s.due = func(cycle int) bool { return slices.Contains(set, cycle) }
	return s
}

// When runs job on every cycle for which due returns true.
func When(due func(cycle int) bool, job Job, opts ...Option) *Schedule {
	s := newSchedule("when", job, opts)
	if due == nil {
		s.fail("nil predicate")
	}
	s.rejectOffset()
	s.due = due
	return s
}

func newSchedule(name string, job Job, opts []Option) *Schedule {
	s := &Schedule{name: name, job: job}
	for _, opt := range opts {
		opt(s)
	}
	if job == nil {
		s.fail("nil job")
	}
	if s.timesSet && s.times < 1 {
		s.fail(fmt.Sprintf("WithTimes(%d) must be at least 1", s.times))
	}
	return s
}

// fail records the first problem only: like fmesh.New and component.New,
// building fails fast on the first bad option.
func (s *Schedule) fail(reason string) {
	if s.err == nil {
		s.err = fmt.Errorf("%w: %s: %s", ErrInvalidSchedule, s.name, reason)
	}
}

func (s *Schedule) rejectOffset() {
	if s.offsetSet {
		s.fail("WithOffset applies to Every only")
	}
}

// Fired reports how many times the job has run in the current or last run.
func (s *Schedule) Fired() int { return s.fired }

func (s *Schedule) maybeRun(ctx context.Context, c *fmesh.CycleContext) error {
	if s.timesSet && s.fired >= s.times {
		return nil
	}
	if !s.due(c.Cycle.Number()) {
		return nil
	}
	s.fired++
	if err := s.job(ctx, c); err != nil {
		return fmt.Errorf("cron %s, cycle %d: %w", s.name, c.Cycle.Number(), err)
	}
	return nil
}

// cron is the mesh plugin [WithSchedules] adds.
type cron struct {
	schedules []*Schedule
	// beforeFailed is the number of the cycle whose before phase failed: fmesh
	// still runs AfterCycle for it, and the after phase skips it.
	beforeFailed int
	initialized  bool
}

// cron is a mesh plugin: the compiler rejects it anywhere else.
var _ fmesh.Plugin = (*cron)(nil)

// WithSchedules is a mesh option that runs the given schedules. Cycle numbers start
// at 1 in every Run, and so does each schedule: WithTimes counts per run.
//
// Schedules that are due in the same cycle and phase run in the order given
// here, and the first failing job ends the phase: later jobs of that cycle do
// not run, nor does the after phase of a cycle whose before phase failed.
//
// A mesh holds one cron plugin, so pass every schedule in one WithSchedules.
// The option and its schedules hold per-run counters, so each belongs to one
// mesh: passing one to a second mesh fails that mesh's New.
func WithSchedules(schedules ...*Schedule) fmesh.Option {
	return fmesh.WithPlugins(&cron{schedules: schedules})
}

func (*cron) Name() string { return PluginName }

func (cr *cron) Init(fm *fmesh.FMesh) error {
	if cr.initialized {
		return fmt.Errorf("%w: this WithSchedules option already belongs to another mesh", ErrInvalidSchedule)
	}
	for _, s := range cr.schedules {
		switch {
		case s == nil:
			return fmt.Errorf("%w: nil schedule", ErrInvalidSchedule)
		case s.owner != nil:
			return fmt.Errorf("%w: %s: schedule already belongs to another WithSchedules option", ErrInvalidSchedule, s.name)
		case s.err != nil:
			return s.err
		}
	}
	for _, s := range cr.schedules {
		s.owner = cr
	}
	cr.initialized = true

	return fm.SetupHooks(func(h *fmesh.Hooks) {
		h.BeforeRun(func(context.Context, *fmesh.FMesh) error {
			for _, s := range cr.schedules {
				s.fired = 0
			}
			cr.beforeFailed = 0
			return nil
		})
		h.BeforeCycle(cr.runPhase(before))
		h.AfterCycle(cr.runPhase(after))
	})
}

func (cr *cron) runPhase(p phase) func(context.Context, *fmesh.CycleContext) error {
	return func(ctx context.Context, c *fmesh.CycleContext) error {
		if p == after && cr.beforeFailed == c.Cycle.Number() {
			return nil
		}
		for _, s := range cr.schedules {
			if s.phase != p {
				continue
			}
			if err := s.maybeRun(ctx, c); err != nil {
				if p == before {
					cr.beforeFailed = c.Cycle.Number()
				}
				return err
			}
		}
		return nil
	}
}
