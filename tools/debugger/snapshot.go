package debugger

import (
	"fmt"
	"maps"
	"slices"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/cycle"
	"github.com/hovsep/fmesh/port"
)

// Snapshot is the mesh as the UI shows it. Payloads, state values and errors
// are rendered as text with fmt.
type Snapshot struct {
	Mesh        string       `json:"mesh"`
	Description string       `json:"description,omitempty"`
	Cycle       int          `json:"cycle"` // the cycle about to run; 0 before the run
	Mode        Mode         `json:"mode"`
	Hit         []Breakpoint `json:"hit,omitempty"`
	Breakpoints []Breakpoint `json:"breakpoints"`
	Components  []Component  `json:"components"`
	Pipes       []Pipe       `json:"pipes"`
	LastCycle   []Activation `json:"lastCycle,omitempty"`
}

// Component is one component in a snapshot.
type Component struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Meta        map[string]string `json:"meta,omitempty"`
	State       map[string]string `json:"state,omitempty"`
	Inputs      []Port            `json:"inputs"`
	Outputs     []Port            `json:"outputs"`
	WillRun     bool              `json:"willRun"` // holds input signals, so it activates in the next cycle
}

// Port is one port in a snapshot.
type Port struct {
	Name    string   `json:"name"`
	Signals []Signal `json:"signals,omitempty"`
}

// Signal is one signal in a snapshot.
type Signal struct {
	Payload string            `json:"payload"`
	Type    string            `json:"type"`
	Meta    map[string]string `json:"meta,omitempty"`
}

// Pipe connects an output port to an input port.
type Pipe struct {
	FromComponent string `json:"fromComponent"`
	FromPort      string `json:"fromPort"`
	ToComponent   string `json:"toComponent"`
	ToPort        string `json:"toPort"`
}

// Activation is one activation result of the last cycle.
type Activation struct {
	Component string `json:"component"`
	Code      string `json:"code"`
	Error     string `json:"error,omitempty"`
}

// takeSnapshot must run while the mesh is not activating: before Run, in a
// cycle hook or after Run.
func takeSnapshot(fm *fmesh.FMesh, cycleNumber int, last []Activation, mode Mode) *Snapshot {
	s := &Snapshot{Mesh: fm.Name(), Description: fm.Description(), Cycle: cycleNumber, Mode: mode, LastCycle: last}
	for c := range fm.Components().All() {
		sc := Component{
			Name:        c.Name(),
			Description: c.Description(),
			Meta:        textMap(c.Meta().All()),
			State:       textMap(maps.Collect(c.State().All())),
			Inputs:      ports(c.Inputs().All()),
			Outputs:     ports(c.Outputs().All()),
		}
		for p := range c.Inputs().All() {
			sc.WillRun = sc.WillRun || p.HasSignals()
		}
		for out := range c.Outputs().All() {
			for dest := range out.Pipes().All() {
				s.Pipes = append(s.Pipes, Pipe{
					FromComponent: c.Name(), FromPort: out.Name(),
					ToComponent: dest.ComponentName(), ToPort: dest.Name(),
				})
			}
		}
		s.Components = append(s.Components, sc)
	}
	slices.SortFunc(s.Components, func(a, b Component) int { return compareText(a.Name, b.Name) })
	slices.SortFunc(s.Pipes, func(a, b Pipe) int {
		for _, pair := range [][2]string{
			{a.FromComponent, b.FromComponent}, {a.FromPort, b.FromPort},
			{a.ToComponent, b.ToComponent}, {a.ToPort, b.ToPort},
		} {
			if c := compareText(pair[0], pair[1]); c != 0 {
				return c
			}
		}
		return 0
	})
	return s
}

func compareText(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func ports(all func(func(*port.Port) bool)) []Port {
	out := []Port{}
	for p := range all {
		sp := Port{Name: p.Name()}
		for sig := range p.Signals().All() {
			sp.Signals = append(sp.Signals, Signal{
				Payload: fmt.Sprintf("%v", sig.Payload()),
				Type:    fmt.Sprintf("%T", sig.Payload()),
				Meta:    textMap(sig.Meta().All()),
			})
		}
		out = append(out, sp)
	}
	slices.SortFunc(out, func(a, b Port) int { return compareText(a.Name, b.Name) })
	return out
}

func textMap[V any](m map[string]V) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out[k] = fmt.Sprintf("%v", m[k])
	}
	return out
}

func results(c *cycle.Cycle) []Activation {
	var out []Activation
	for r := range c.ActivationResults().All() {
		if !r.Activated() {
			continue
		}
		a := Activation{Component: r.ComponentName(), Code: r.Code().String()}
		if err := r.Err(); err != nil {
			a.Error = err.Error()
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Activation) int { return compareText(a.Component, b.Component) })
	return out
}
