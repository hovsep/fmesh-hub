package statestore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/hovsep/fmesh/component"
)

// PluginName is the name of the component plugin that [WithStore] adds.
const PluginName = "statestore"

// ErrStateStore is wrapped by every failure to load, save, encode or decode
// State.
var ErrStateStore = errors.New("state store failed")

// ErrInvalidOption is returned by component.New for a nil store or codec.
var ErrInvalidOption = errors.New("invalid statestore option")

// Option configures [WithStore].
type Option func(*plugin)

// WithCodec sets the codec. The default is [Gob].
func WithCodec(codec Codec) Option {
	return func(p *plugin) { p.codec = codec }
}

// WithScopePrefix puts prefix in front of the scope, for several processes or
// meshes sharing one store.
func WithScopePrefix(prefix string) Option {
	return func(p *plugin) { p.prefix = prefix }
}

// WithStore is a component option that keeps the component's State in store.
// It adds the component plugin [PluginName], so a component holds one store.
// Every value in State must be encodable by the codec. The option can be
// reused: each component gets its own plugin. See the package documentation
// for when State is loaded, committed and rolled back.
func WithStore(store Store, opts ...Option) component.Option {
	return func(c *component.Component) error {
		p := &plugin{store: store, codec: Gob()}
		for _, opt := range opts {
			opt(p)
		}
		return component.WithPlugins(p)(c)
	}
}

// plugin is the write-back between State and a store. One per component: it
// holds the bytes last committed for it.
type plugin struct {
	store       Store
	codec       Codec
	prefix      string
	loaded      bool
	loadedScope string            // the scope committed holds
	committed   map[string][]byte // what the store holds for loadedScope
}

var _ component.Plugin = (*plugin)(nil)

// Name implements component.Plugin.
func (*plugin) Name() string { return PluginName }

// Init implements component.Plugin: it registers the load and commit hooks.
func (p *plugin) Init(c *component.Component) error {
	if p.store == nil {
		return fmt.Errorf("%w: nil store", ErrInvalidOption)
	}
	if p.codec == nil {
		return fmt.Errorf("%w: nil codec", ErrInvalidOption)
	}
	return c.SetupHooks(func(h *component.Hooks) {
		h.BeforeActivation(p.load)
		h.AfterActivation(p.settle)
	})
}

func (p *plugin) scope(c *component.Component) string {
	return p.prefix + c.MeshName() + "/" + c.Name()
}

func stateErr(scope, action string, err error) error {
	return fmt.Errorf("%w: %s %s: %w", ErrStateStore, action, scope, err)
}

// load loads the stored State before the first activation, and again when the
// scope changed. Stored values win; keys the store lacks are saved right away.
func (p *plugin) load(ctx context.Context, c *component.Component) error {
	scope := p.scope(c)
	if p.loaded && p.loadedScope == scope {
		return nil
	}
	stored, err := p.store.Load(ctx, scope)
	if err != nil {
		return stateErr(scope, "load", err)
	}
	// Decode everything first, so a bad key leaves State untouched.
	decoded := make(map[string]any, len(stored))
	for _, k := range slices.Sorted(maps.Keys(stored)) {
		v, decErr := p.codec.Unmarshal(stored[k])
		if decErr != nil {
			return stateErr(scope, fmt.Sprintf("decode key %q of", k), decErr)
		}
		decoded[k] = v
	}
	missing := make(map[string][]byte)
	for k, v := range c.State().All() {
		if _, ok := stored[k]; ok {
			continue
		}
		b, encErr := p.codec.Marshal(v)
		if encErr != nil {
			return stateErr(scope, fmt.Sprintf("encode key %q of", k), encErr)
		}
		missing[k] = b
	}
	if len(missing) > 0 {
		if err := p.store.Save(ctx, scope, missing, nil); err != nil {
			return stateErr(scope, "save", err)
		}
	}
	state := c.State()
	for k, v := range decoded {
		state.Set(k, v)
	}
	committed := maps.Clone(stored)
	if committed == nil {
		committed = map[string][]byte{} // a store may return a nil map
	}
	maps.Copy(committed, missing)
	p.committed = committed
	p.loadedScope = scope
	p.loaded = true
	return nil
}

// settle commits State after an activation that succeeded or is waiting, and
// rolls it back after any other.
func (p *plugin) settle(ctx context.Context, ac *component.ActivationContext) error {
	if !p.loaded {
		return nil // the load failed: nothing to commit or roll back to
	}
	if ac.Result.Code() == component.ActivationCodeOK || ac.Result.IsWaiting() {
		// The work is done: a run deadline or cancellation must not throw it
		// away.
		return p.commit(context.WithoutCancel(ctx), ac.Component)
	}
	return p.rollback(ac.Component)
}

// commit saves what changed since the last commit. On a failed save State is
// rolled back.
func (p *plugin) commit(ctx context.Context, c *component.Component) error {
	values := c.State().All()
	current, err := p.encode(c, values)
	if err != nil {
		return errors.Join(err, p.rollback(c))
	}
	put := make(map[string][]byte)
	for k, b := range current {
		if !p.holds(k, b, values[k]) {
			put[k] = b
		}
	}
	var del []string
	for k := range p.committed {
		if _, ok := current[k]; !ok {
			del = append(del, k)
		}
	}
	if len(put) == 0 && len(del) == 0 {
		return nil
	}
	slices.Sort(del)
	scope := p.scope(c)
	if err := p.store.Save(ctx, scope, put, del); err != nil {
		return errors.Join(stateErr(scope, "save", err), p.rollback(c))
	}
	maps.Copy(p.committed, put)
	for _, k := range del {
		delete(p.committed, k)
	}
	return nil
}

func (p *plugin) encode(c *component.Component, values map[string]any) (map[string][]byte, error) {
	out := make(map[string][]byte, len(values))
	for k, v := range values {
		b, err := p.codec.Marshal(v)
		if err != nil {
			return nil, stateErr(p.scope(c), fmt.Sprintf("encode key %q of", k), err)
		}
		out[k] = b
	}
	return out, nil
}

// holds reports whether key k, encoded as b from v, still holds its committed
// value. Equal bytes settle it. Different bytes may still be the same value,
// because gob writes maps in iteration order, so the committed bytes are
// decoded and compared.
func (p *plugin) holds(k string, b []byte, v any) bool {
	old, ok := p.committed[k]
	if !ok {
		return false
	}
	if bytes.Equal(old, b) {
		return true
	}
	prev, err := p.codec.Unmarshal(old)
	return err == nil && reflect.DeepEqual(prev, v)
}

// rollback sets State back to the committed values, in place, so a State the
// activation function holds stays valid. Keys that still hold their committed
// value keep their Go value, so an int stays an int with a codec that does
// not keep types.
func (p *plugin) rollback(c *component.Component) error {
	state := c.State()
	values := state.All()
	decoded := make(map[string]any, len(p.committed))
	for _, k := range slices.Sorted(maps.Keys(p.committed)) {
		if v, ok := values[k]; ok {
			if b, err := p.codec.Marshal(v); err == nil && p.holds(k, b, v) {
				continue
			}
		}
		v, err := p.codec.Unmarshal(p.committed[k])
		if err != nil {
			return stateErr(p.scope(c), fmt.Sprintf("roll back key %q of", k), err)
		}
		decoded[k] = v
	}
	for k := range values {
		if _, ok := p.committed[k]; !ok {
			state.Delete(k)
		}
	}
	for k, v := range decoded {
		state.Set(k, v)
	}
	return nil
}
