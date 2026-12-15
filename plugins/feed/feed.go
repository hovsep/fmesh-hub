package feed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/signal"
)

// PluginName is the name the plugin registers under. A mesh holds one feed.
const PluginName = "feed"

var (
	// ErrDeliveryFailed is returned when a message cannot be delivered: an
	// unknown component or input port, nil signals, or a failing port hook.
	ErrDeliveryFailed = errors.New("failed to deliver signals")

	// ErrInvalidOption is returned by fmesh.New for an invalid WithChannel call.
	ErrInvalidOption = errors.New("invalid feed option")
)

// Delivery is signals to put on one input port.
type Delivery struct {
	// Component is the name of the component that receives the signals.
	Component string
	// Port is the name of one of its input ports.
	Port string
	// Signals are put on the port in order. An empty group delivers nothing;
	// a nil group fails the delivery.
	Signals *signal.Group
}

// Message is what goes on the channel: deliveries that land together, at one
// cycle boundary, in order. Every target is checked before any signal is put,
// so a message with a wrong name delivers nothing. A port hook that fails a
// put undoes that put only: deliveries before it stay. The run reads a sent
// message later, on its own goroutine: do not change it after sending.
type Message []Delivery

// PutSignals returns a message that puts signals on one input port.
func PutSignals(component, port string, signals ...*signal.Signal) Message {
	return Message{{Component: component, Port: port, Signals: signal.NewGroup().With(signals...)}}
}

// PutPayloads returns a message that puts one signal per payload on one input port.
func PutPayloads(component, port string, payloads ...any) Message {
	return Message{{Component: component, Port: port, Signals: signal.NewGroup(payloads...)}}
}

// Option configures how the mesh reads the channel.
type Option func(*config)

type config struct {
	every       int
	readTimeout time.Duration
	batch       int
	err         error
}

// WithEvery reads the channel on every n-th cycle only: cycles 1, 1+n, 1+2n,
// and so on. n must be at least 1; the default is 1, every cycle.
func WithEvery(n int) Option {
	return func(c *config) {
		if n < 1 {
			c.err = errors.Join(c.err, fmt.Errorf("%w: WithEvery(%d): n must be at least 1", ErrInvalidOption, n))
		}
		c.every = n
	}
}

// WithReadTimeout lets a read wait up to d for the first message when the
// channel is empty. The cycle waits with it, so this delays every read that
// finds nothing. d must not be negative; the default 0 never waits.
func WithReadTimeout(d time.Duration) Option {
	return func(c *config) {
		if d < 0 {
			c.err = errors.Join(c.err, fmt.Errorf("%w: WithReadTimeout(%s): must not be negative", ErrInvalidOption, d))
		}
		c.readTimeout = d
	}
}

// WithBatch sets how many messages one read takes at most. 0 takes every
// message already on the channel, still without waiting for more. n must not
// be negative; the default is 1.
func WithBatch(n int) Option {
	return func(c *config) {
		if n < 0 {
			c.err = errors.Join(c.err, fmt.Errorf("%w: WithBatch(%d): must not be negative", ErrInvalidOption, n))
		}
		c.batch = n
	}
}

// WithChannel is a mesh option that delivers the messages sent on ch into the
// running mesh. The sender owns ch: it picks the buffer and closes it when
// done; a closed channel is not read again for the rest of the run. Meshes
// that share a channel compete for its messages.
//
// Sending on ch from the mesh's own activation functions or hooks blocks the
// run once the buffer is full, since only the run reads it: use a select.
func WithChannel(ch <-chan Message, opts ...Option) fmesh.Option {
	return func(fm *fmesh.FMesh) error {
		if ch == nil {
			return fmt.Errorf("%w: nil channel", ErrInvalidOption)
		}
		cfg := config{every: 1, batch: 1}
		for _, opt := range opts {
			opt(&cfg)
		}
		if cfg.err != nil {
			return cfg.err
		}
		// A plugin per mesh, so one option value can serve several meshes.
		return fmesh.WithPlugins(&feed{src: ch, config: cfg})(fm)
	}
}

type feed struct {
	config
	src <-chan Message
	ch  <-chan Message // per run, nil once closed
}

var _ fmesh.Plugin = (*feed)(nil)

func (*feed) Name() string { return PluginName }

func (f *feed) Init(fm *fmesh.FMesh) error {
	return fm.SetupHooks(func(h *fmesh.Hooks) {
		h.BeforeRun(func(context.Context, *fmesh.FMesh) error {
			f.ch = f.src
			return nil
		})
		h.BeforeCycle(f.read)
	})
}

// read delivers up to batch messages. Only the first may wait, and only up to
// readTimeout, so a read never holds a cycle longer than that.
func (f *feed) read(ctx context.Context, cc *fmesh.CycleContext) error {
	if f.ch == nil || (cc.Cycle.Number()-1)%f.every != 0 {
		return nil
	}
	n := f.batch
	if n == 0 {
		// At least one: an unbuffered channel with a blocked sender has len 0.
		n = max(len(f.ch), 1)
	}
	for i := range n {
		msg, ok := f.receive(ctx, i == 0)
		if !ok {
			return nil
		}
		if err := deliver(ctx, cc.FMesh, msg); err != nil {
			return fmt.Errorf("cycle %d: %w", cc.Cycle.Number(), err)
		}
	}
	return nil
}

// receive takes one message if there is one. first lets it wait up to
// readTimeout. A done ctx ends the wait without an error: the run reports the
// cancellation itself.
func (f *feed) receive(ctx context.Context, first bool) (Message, bool) {
	select {
	case msg, ok := <-f.ch:
		return f.got(msg, ok)
	default:
	}
	if !first || f.readTimeout == 0 {
		return nil, false
	}
	timer := time.NewTimer(f.readTimeout)
	defer timer.Stop()
	select {
	case msg, ok := <-f.ch:
		return f.got(msg, ok)
	case <-timer.C:
	case <-ctx.Done():
	}
	return nil, false
}

func (f *feed) got(msg Message, ok bool) (Message, bool) {
	if !ok {
		f.ch = nil
	}
	return msg, ok
}

// deliver checks every target, then puts the signals in order.
func deliver(ctx context.Context, fm *fmesh.FMesh, msg Message) error {
	for _, d := range msg {
		c := fm.ComponentByName(d.Component)
		if c == nil {
			return fmt.Errorf("%w: component %q not found", ErrDeliveryFailed, d.Component)
		}
		if c.InputByName(d.Port) == nil {
			return fmt.Errorf("%w: component %q has no input port %q", ErrDeliveryFailed, d.Component, d.Port)
		}
		if d.Signals == nil {
			return fmt.Errorf("%w: delivery to %q.%q has nil signals", ErrDeliveryFailed, d.Component, d.Port)
		}
	}
	for _, d := range msg {
		if d.Signals.Len() == 0 {
			continue
		}
		p := fm.ComponentByName(d.Component).InputByName(d.Port)
		if err := p.PutSignalGroupsContext(ctx, d.Signals); err != nil {
			return fmt.Errorf("%w: port %q.%q: %w", ErrDeliveryFailed, d.Component, d.Port, err)
		}
	}
	return nil
}
