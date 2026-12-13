package debugger

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/hovsep/fmesh"
)

// Mode is what the run does at the next cycle boundary.
type Mode string

const (
	// Paused means the run waits before the next cycle.
	Paused Mode = "paused"
	// Stepping means the run does one cycle, then pauses.
	Stepping Mode = "stepping"
	// Running means the run goes on until a breakpoint, a pause or its end.
	Running Mode = "running"
	// Finished means the run has ended.
	Finished Mode = "finished"
)

// Breakpoint stops the run before a cycle. Build it with [OnComponent] or
// [OnPort].
type Breakpoint struct {
	Component string `json:"component"`
	Port      string `json:"port,omitempty"` // empty: the component's activation
}

// OnComponent stops before a cycle in which the component activates.
func OnComponent(name string) Breakpoint { return Breakpoint{Component: name} }

// OnPort stops before a cycle in which the component's input port holds signals.
func OnPort(component, port string) Breakpoint {
	return Breakpoint{Component: component, Port: port}
}

func (b Breakpoint) String() string {
	if b.Port == "" {
		return b.Component
	}
	return b.Component + "." + b.Port
}

// Option configures New.
type Option func(*Debugger)

// WithStartRunning lets the run go until the first breakpoint instead of
// pausing before cycle 1.
func WithStartRunning() Option {
	return func(d *Debugger) { d.mode = Running }
}

// WithBreakpoints sets breakpoints up front.
func WithBreakpoints(bps ...Breakpoint) Option {
	return func(d *Debugger) {
		for _, b := range bps {
			d.breakpoints[b] = true
		}
	}
}

// WithAllowedHosts lets Handler answer requests for these host names too,
// besides localhost, 127.0.0.1 and ::1: for example the machine's name when
// the UI is opened from another computer. Ports are ignored.
func WithAllowedHosts(hosts ...string) Option {
	return func(d *Debugger) {
		for _, h := range hosts {
			d.allowedHosts[hostName(h)] = true
		}
	}
}

// Debugger controls one mesh. Its methods are safe for concurrent use.
type Debugger struct {
	fm *fmesh.FMesh

	mu          sync.Mutex
	mode        Mode
	next        Mode // mode the next Run starts in, set by controls used between runs
	breakpoints map[Breakpoint]bool
	// allowedHosts are the Host header names Handler answers, besides the
	// loopback names.
	allowedHosts map[string]bool
	snapshot     *Snapshot
	hit          []Breakpoint
	resume       chan struct{} // closed to let a paused run go on
	changed      chan struct{} // closed and replaced on every state change
}

// New attaches a debugger to fm. Call it before Run; it fails while fm runs.
// By default the run pauses before its first cycle.
func New(fm *fmesh.FMesh, opts ...Option) (*Debugger, error) {
	d := &Debugger{
		fm:           fm,
		mode:         Paused,
		next:         Paused,
		breakpoints:  map[Breakpoint]bool{},
		allowedHosts: map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true},
		changed:      make(chan struct{}),
	}
	for _, opt := range opts {
		opt(d)
	}
	err := fm.SetupHooks(func(h *fmesh.Hooks) {
		h.BeforeRun(func(context.Context, *fmesh.FMesh) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.mode == Finished {
				d.mode = d.next
			}
			d.next = Paused
			d.notifyLocked()
			return nil
		})
		h.BeforeCycle(d.beforeCycle)
		h.AfterRun(func(_ context.Context, fm *fmesh.FMesh) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.mode = Finished
			d.resume = nil // a run canceled while paused leaves no waiter
			d.snapshot = takeSnapshot(fm, d.snapshot.Cycle, d.snapshot.LastCycle, Finished)
			d.notifyLocked()
			return nil
		})
		h.AfterCycle(func(_ context.Context, c *fmesh.CycleContext) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.snapshot.LastCycle = results(c.Cycle)
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("debugger: %w", err)
	}
	// Only now: SetupHooks fails while fm runs, and reading ports then races
	// with the drain.
	d.snapshot = takeSnapshot(fm, 0, nil, d.mode)
	return d, nil
}

// beforeCycle runs on the run's goroutine, between cycles: it decides whether
// to pause and blocks until told to go on.
func (d *Debugger) beforeCycle(ctx context.Context, c *fmesh.CycleContext) error {
	d.mu.Lock()
	hit := d.hitsLocked()
	if len(hit) > 0 {
		d.mode = Paused
	}
	if d.mode == Stepping {
		// The previous resume was one step; this boundary pauses.
		d.mode = Paused
	}
	d.hit = hit
	d.snapshot = takeSnapshot(d.fm, c.Cycle.Number(), d.snapshot.LastCycle, d.mode)
	d.snapshot.Hit = hit
	if d.mode != Paused {
		d.notifyLocked()
		d.mu.Unlock()
		return nil
	}
	resume := make(chan struct{})
	d.resume = resume
	d.notifyLocked()
	d.mu.Unlock()

	select {
	case <-resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Debugger) hitsLocked() []Breakpoint {
	var hit []Breakpoint
	for _, b := range slices.SortedFunc(maps.Keys(d.breakpoints), compareBreakpoints) {
		c := d.fm.ComponentByName(b.Component)
		if c == nil {
			continue
		}
		if b.Port == "" {
			for p := range c.Inputs().All() {
				if p.HasSignals() {
					hit = append(hit, b)
					break
				}
			}
			continue
		}
		if p := c.InputByName(b.Port); p != nil && p.HasSignals() {
			hit = append(hit, b)
		}
	}
	return hit
}

func compareBreakpoints(a, b Breakpoint) int {
	if a.Component != b.Component {
		if a.Component < b.Component {
			return -1
		}
		return 1
	}
	switch {
	case a.Port < b.Port:
		return -1
	case a.Port > b.Port:
		return 1
	}
	return 0
}

// releaseLocked lets a paused run go on in the given mode.
func (d *Debugger) releaseLocked(mode Mode) {
	if d.mode == Finished {
		// Between runs: the next Run starts this way.
		if mode == Stepping {
			mode = Paused // it pauses before cycle 1 either way
		}
		d.next = mode
		return
	}
	d.mode = mode
	d.snapshot.Mode = mode
	if d.resume != nil {
		close(d.resume)
		d.resume = nil
	}
	d.notifyLocked()
}

func (d *Debugger) notifyLocked() {
	close(d.changed)
	d.changed = make(chan struct{})
}

// Step runs one cycle and pauses again. Between runs it does nothing: the next
// Run pauses before cycle 1 anyway.
func (d *Debugger) Step() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.releaseLocked(Stepping)
}

// Continue runs until a breakpoint, Pause or the end of the run. Between runs
// it makes the next Run start running.
func (d *Debugger) Continue() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.releaseLocked(Running)
}

// Pause stops the run before its next cycle.
func (d *Debugger) Pause() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mode == Running {
		d.mode = Paused
		d.notifyLocked()
	}
}

// Break adds a breakpoint.
func (d *Debugger) Break(b Breakpoint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.breakpoints[b] = true
	d.notifyLocked()
}

// Clear removes a breakpoint.
func (d *Debugger) Clear(b Breakpoint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.breakpoints, b)
	d.notifyLocked()
}

// Breakpoints returns the breakpoints, sorted.
func (d *Debugger) Breakpoints() []Breakpoint {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.SortedFunc(maps.Keys(d.breakpoints), compareBreakpoints)
}

// Mode returns what the run is doing.
func (d *Debugger) Mode() Mode {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mode
}

// Snapshot returns the state taken at the last cycle boundary. While the run
// is paused it is the current state.
func (d *Debugger) Snapshot() *Snapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := *d.snapshot
	s.Mode = d.mode
	s.Breakpoints = slices.SortedFunc(maps.Keys(d.breakpoints), compareBreakpoints)
	return &s
}

// WaitPaused blocks until the run is paused or finished, or ctx is done, and
// returns the mode it found.
func (d *Debugger) WaitPaused(ctx context.Context) (Mode, error) {
	for {
		d.mu.Lock()
		mode, waiting, changed := d.mode, d.resume != nil, d.changed
		d.mu.Unlock()
		if mode == Finished || (mode == Paused && waiting) {
			return mode, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return mode, ctx.Err()
		}
	}
}

// changes returns a channel closed at the next state change.
func (d *Debugger) changes() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.changed
}
