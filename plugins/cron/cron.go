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

// ErrInvalidSchedule is returned by New for a schedule that can never be valid.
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

// Offset sets the first cycle an [Every] schedule fires on. The default is
// the interval itself: Every(10) fires on 10, 20, 30; Every(10, Offset(1)) on
// 1, 11, 21.
func Offset(cycle int) Option {
	return func(s *Schedule) { s.offset = cycle }
}

// Times stops the schedule after it has fired n times in one run.
func Times(n int) Option {
	return func(s *Schedule) { s.times = n }
}

// AfterCycle runs the job after the cycle's activations instead of before them.
func AfterCycle() Option {
	return func(s *Schedule) { s.phase = after }
}

// Schedule is one job and the cycles it runs on. Build it with [Every], [At]
// or [When].
type Schedule struct {
	name   string
	job    Job
	due    func(cycle int) bool
	every  int
	offset int
	times  int
	phase  phase
	fired  int
	err    error
}

// Every runs job on every n-th cycle of a run, starting at cycle n, or at
// [Offset] when given.
func Every(n int, job Job, opts ...Option) *Schedule {
	s := &Schedule{name: fmt.Sprintf("every %d", n), job: job, every: n, offset: n}
	apply(s, opts)
	switch {
	case n < 1:
		s.err = fmt.Errorf("%w: every %d: interval must be at least 1", ErrInvalidSchedule, n)
	case s.offset < 1:
		s.err = fmt.Errorf("%w: every %d: offset %d must be at least 1", ErrInvalidSchedule, n, s.offset)
	}
	s.due = func(cycle int) bool {
		return cycle >= s.offset && (cycle-s.offset)%s.every == 0
	}
	return s
}

// At runs job on the listed cycles of a run.
func At(cycles []int, job Job, opts ...Option) *Schedule {
	set := slices.Clone(cycles)
	s := &Schedule{name: fmt.Sprintf("at %v", set), job: job}
	apply(s, opts)
	for _, c := range set {
		if c < 1 {
			s.err = fmt.Errorf("%w: at %v: cycle %d must be at least 1", ErrInvalidSchedule, set, c)
		}
	}
	if s.offset != 0 {
		s.err = fmt.Errorf("%w: at %v: Offset applies to Every only", ErrInvalidSchedule, set)
	}
	s.due = func(cycle int) bool { return slices.Contains(set, cycle) }
	return s
}

// When runs job on every cycle for which due returns true.
func When(due func(cycle int) bool, job Job, opts ...Option) *Schedule {
	s := &Schedule{name: "when", job: job, due: due}
	apply(s, opts)
	if due == nil {
		s.err = fmt.Errorf("%w: when: nil predicate", ErrInvalidSchedule)
	}
	if s.offset != 0 {
		s.err = fmt.Errorf("%w: when: Offset applies to Every only", ErrInvalidSchedule)
	}
	return s
}

func apply(s *Schedule, opts []Option) {
	for _, opt := range opts {
		opt(s)
	}
	if s.job == nil {
		s.err = fmt.Errorf("%w: %s: nil job", ErrInvalidSchedule, s.name)
	}
	if s.times < 0 {
		s.err = fmt.Errorf("%w: %s: Times(%d) must not be negative", ErrInvalidSchedule, s.name, s.times)
	}
}

// Fired reports how many times the schedule has run in the current or last run.
func (s *Schedule) Fired() int { return s.fired }

func (s *Schedule) maybeRun(ctx context.Context, c *fmesh.CycleContext) error {
	if s.times > 0 && s.fired >= s.times {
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

// Cron is the mesh plugin returned by [New].
type Cron struct {
	schedules []*Schedule
}

// New returns a mesh plugin that runs the given schedules. Cycle numbers start
// at 1 in every Run, and so does each schedule: Times counts per run.
//
// Schedules that are due in the same cycle and phase run in the order given
// here. A Schedule belongs to one mesh; do not pass the same one to two.
func New(schedules ...*Schedule) *Cron {
	return &Cron{schedules: schedules}
}

// Name implements fmesh.Plugin.
func (*Cron) Name() string { return PluginName }

// Init implements fmesh.Plugin.
func (cr *Cron) Init(fm *fmesh.FMesh) error {
	var errs error
	for _, s := range cr.schedules {
		if s == nil {
			errs = errors.Join(errs, fmt.Errorf("%w: nil schedule", ErrInvalidSchedule))
			continue
		}
		errs = errors.Join(errs, s.err)
	}
	if errs != nil {
		return errs
	}

	return fm.SetupHooks(func(h *fmesh.Hooks) {
		h.BeforeRun(func(context.Context, *fmesh.FMesh) error {
			for _, s := range cr.schedules {
				s.fired = 0
			}
			return nil
		})
		h.BeforeCycle(cr.runPhase(before))
		h.AfterCycle(cr.runPhase(after))
	})
}

func (cr *Cron) runPhase(p phase) func(context.Context, *fmesh.CycleContext) error {
	return func(ctx context.Context, c *fmesh.CycleContext) error {
		for _, s := range cr.schedules {
			if s.phase != p {
				continue
			}
			if err := s.maybeRun(ctx, c); err != nil {
				return err
			}
		}
		return nil
	}
}
