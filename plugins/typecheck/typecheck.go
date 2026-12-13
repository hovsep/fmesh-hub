package typecheck

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/hovsep/fmesh/port"
)

// PluginName is the name of the port plugin that [WithType] adds.
const PluginName = "typecheck"

// ErrUnexpectedType is wrapped by every [MismatchError].
var ErrUnexpectedType = errors.New("unexpected payload type")

// MismatchError reports a payload that failed a port's type check.
type MismatchError struct {
	Component string // owning component; empty for a port outside a component
	Port      string
	Index     int    // position of the signal within the rejected batch
	Want      string // the expected type
	Got       string // the payload's dynamic type, or "nil"
}

func (e *MismatchError) Error() string {
	where := e.Port
	if e.Component != "" {
		where = e.Component + "." + e.Port
	}
	return fmt.Sprintf("port %s: signal %d: %s: got %s, want %s",
		where, e.Index, ErrUnexpectedType, e.Got, e.Want)
}

// Unwrap makes errors.Is(err, ErrUnexpectedType) hold.
func (e *MismatchError) Unwrap() error { return ErrUnexpectedType }

// Option configures one check.
type Option func(*check)

// WithNil accepts a nil payload. Without it a nil payload is rejected for
// every T, including any and other interfaces. A typed nil such as (*int)(nil)
// is not a nil payload: it passes when T matches its type.
func WithNil() Option {
	return func(c *check) { c.allowNil = true }
}

type check struct {
	want     string
	accepts  func(any) bool
	allowNil bool
}

func newCheck[T any](opts []Option) *check {
	c := &check{
		want: reflect.TypeFor[T]().String(),
		accepts: func(payload any) bool {
			_, ok := payload.(T)
			return ok
		},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *check) hook(_ context.Context, sc *port.SignalsAddedContext) error {
	for i, s := range sc.SignalsAdded {
		payload := s.Payload()
		if payload == nil && c.allowNil {
			continue
		}
		if c.accepts(payload) {
			continue
		}
		got := "nil"
		if payload != nil {
			got = reflect.TypeOf(payload).String()
		}
		return &MismatchError{
			Component: sc.Port.ComponentName(),
			Port:      sc.Port.Name(),
			Index:     i,
			Want:      c.want,
			Got:       got,
		}
	}
	return nil
}

// WithType is a port option that accepts only payloads assignable to T: a
// concrete T matches exactly, an interface T matches every type that
// implements it. It adds the port plugin named [PluginName], so a port holds
// one check, and port.Port.HasPlugin(typecheck.PluginName) tells a checked
// port.
//
// Type names in errors come from reflect: a type argument of a generic type
// carries its full import path.
//
//	component.WithInput("count", typecheck.WithType[int]())
//	in, err := port.NewInput("count", typecheck.WithType[int]())
func WithType[T any](opts ...Option) port.Option {
	return port.WithPlugins(&plugin{check: newCheck[T](opts)})
}

// plugin is the port plugin WithType adds.
type plugin struct {
	check *check
}

// plugin is a port plugin: the compiler rejects it anywhere else.
var _ port.Plugin = (*plugin)(nil)

func (*plugin) Name() string { return PluginName }

// Init registers the check. SetupHooks fails only while the port's mesh runs;
// Init runs inside port.NewInput or port.NewOutput, before the port can join
// a mesh.
func (p *plugin) Init(target *port.Port) error {
	return target.SetupHooks(func(h *port.Hooks) {
		h.OnSignalsAdded(p.check.hook)
	})
}
