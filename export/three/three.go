// Package three provides [Exporter], which exports an fmesh mesh as a walkable
// 3D scene: one HTML file in which components are buildings, ports are sockets
// on their walls and pipes are cables between them. The page draws the scene
// with Three.js, loaded from a CDN. ExportCycle colors each building by its
// activation result in one cycle.
package three

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-hub/export"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/cycle"
	"github.com/hovsep/fmesh/port"
)

var _ export.Exporter = (*Exporter)(nil)

const (
	defaultSpacing = 28.0
	// minSpacing leaves room to walk between two neighboring buildings.
	minSpacing = 16.0
)

// viewer is the HTML page. render fills in __FMESH_TITLE__ and __FMESH_SCENE__.
//
//go:embed viewer.html
var viewer string

// defaultColors returns a fresh copy of the default colors of a building in a
// cycle scene, by activation result.
func defaultColors() map[component.ActivationResultCode]string {
	return map[component.ActivationResultCode]string{
		component.ActivationCodeOK:                    "#38d996",
		component.ActivationCodeNoInput:               "#8795a8",
		component.ActivationCodeReturnedError:         "#ff5d68",
		component.ActivationCodePanicked:              "#ff5dba",
		component.ActivationCodeHookFailed:            "#ffa34d",
		component.ActivationCodeWaitingForInputsClear: "#5baaff",
		component.ActivationCodeWaitingForInputsKeep:  "#b48cff",
		component.ActivationCodeStateFailed:           "#b78a60",
	}
}

// Exporter exports a mesh as a walkable 3D scene in one HTML file. It holds
// only its options, so one value can export many meshes, also from an
// AfterCycle hook.
type Exporter struct {
	spacing float64
	colors  map[component.ActivationResultCode]string
}

// Option configures an Exporter.
type Option func(*Exporter)

// WithSpacing sets the distance between the centers of neighboring buildings:
// 28 by default. A building is 8 wide, and the spacing must be at least 16 so
// there is room to walk between buildings.
func WithSpacing(spacing float64) Option {
	return func(e *Exporter) { e.spacing = spacing }
}

// WithResultColor sets the color of a building in a cycle scene when its
// activation ended with code: a CSS color name or "#rrggbb". Codes it does not
// name keep their default colors.
func WithResultColor(code component.ActivationResultCode, color string) Option {
	return func(e *Exporter) { e.colors[code] = color }
}

// New returns an exporter with the given options. Export and ExportCycle
// report an invalid option.
func New(opts ...Option) *Exporter {
	e := &Exporter{spacing: defaultSpacing, colors: defaultColors()}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// Export returns the mesh structure as an HTML page with a walkable 3D scene.
func (e *Exporter) Export(fm *fmesh.FMesh) ([]byte, error) {
	return e.render(fm, nil)
}

// ExportCycle returns the scene in the state of cycle c, with buildings colored
// by their activation result. A component with no result in c had no input.
func (e *Exporter) ExportCycle(fm *fmesh.FMesh, c *cycle.Cycle) ([]byte, error) {
	if c == nil {
		return nil, export.ErrNilCycle
	}
	return e.render(fm, c)
}

// validate rejects options that would produce an unusable scene.
func (e *Exporter) validate() error {
	if math.IsNaN(e.spacing) || math.IsInf(e.spacing, 0) || e.spacing < minSpacing {
		return fmt.Errorf("three: spacing must be a finite number of at least %v, got %v", minSpacing, e.spacing)
	}
	return nil
}

// scene is the data the page draws. It is embedded in the page as JSON.
type scene struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Cycle       int        `json:"cycle,omitempty"`
	Spacing     float64    `json:"spacing"`
	Components  []building `json:"components"`
	Pipes       []cable    `json:"pipes"`
}

// building is one component, placed on the ground at (X, Z).
type building struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	X           float64  `json:"x"`
	Z           float64  `json:"z"`
	Inputs      []socket `json:"inputs"`
	Outputs     []socket `json:"outputs"`
	Status      string   `json:"status,omitempty"` // activation result in a cycle scene
	Color       string   `json:"color,omitempty"`  // empty: the page's structure color
	Error       string   `json:"error,omitempty"`
}

type socket struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// cable is a pipe between two sockets, by socket ID.
type cable struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (e *Exporter) render(fm *fmesh.FMesh, activationCycle *cycle.Cycle) ([]byte, error) {
	if fm == nil {
		return nil, export.ErrNilMesh
	}
	if err := e.validate(); err != nil {
		return nil, err
	}
	b := &sceneBuilder{
		exporter: e,
		cycle:    activationCycle,
		ports:    make(map[*port.Port]string),
		scene:    scene{Spacing: e.spacing, Components: []building{}, Pipes: []cable{}},
	}
	if err := fm.Walk(b); err != nil {
		return nil, err
	}
	b.layout()

	// encoding/json escapes '<', '>' and '&', so no name can close the script
	// element that holds the scene.
	data, err := json.Marshal(b.scene)
	if err != nil {
		return nil, fmt.Errorf("three: encode scene: %w", err)
	}
	title := fm.Name()
	if activationCycle != nil {
		title = fmt.Sprintf("%s — cycle %d", title, activationCycle.Number())
	}
	page := strings.NewReplacer(
		"__FMESH_TITLE__", html.EscapeString(title),
		"__FMESH_SCENE__", string(data),
	).Replace(viewer)
	return []byte(page), nil
}

// sceneBuilder collects the scene from a walk. IDs are generated in walk
// order, so they are stable and never depend on user-chosen names.
type sceneBuilder struct {
	exporter *Exporter
	cycle    *cycle.Cycle

	scene      scene
	components int
	sockets    int
	ports      map[*port.Port]string // port -> socket ID
}

// layout places the buildings on a square grid centered on the origin, in
// walk order.
func (b *sceneBuilder) layout() {
	n := len(b.scene.Components)
	if n == 0 {
		return
	}
	spacing := b.scene.Spacing
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	rows := (n + cols - 1) / cols
	offsetX := float64(cols-1) * spacing / 2
	offsetZ := float64(rows-1) * spacing / 2
	for i := range b.scene.Components {
		b.scene.Components[i].X = float64(i%cols)*spacing - offsetX
		b.scene.Components[i].Z = float64(i/cols)*spacing - offsetZ
	}
}

func (b *sceneBuilder) VisitMesh(fm *fmesh.FMesh) error {
	b.scene.Name = fm.Name()
	b.scene.Description = fm.Description()
	if b.cycle != nil {
		b.scene.Cycle = b.cycle.Number()
	}
	return nil
}

func (b *sceneBuilder) VisitComponent(c *component.Component) error {
	b.components++
	bld := building{
		ID:          fmt.Sprintf("c%d", b.components),
		Name:        c.Name(),
		Description: c.Description(),
		Inputs:      []socket{},
		Outputs:     []socket{},
	}
	if b.cycle != nil {
		result := b.cycle.ActivationResults().ByName(c.Name())
		code := component.ActivationCodeNoInput // no result means the component had no input
		if result != nil {
			code = result.Code()
			if result.Err() != nil {
				bld.Error = result.Err().Error()
			}
		}
		bld.Status = code.String()
		bld.Color = b.exporter.colors[code]
	}
	b.scene.Components = append(b.scene.Components, bld)
	return nil
}

// VisitPort adds a socket to the building visited last: a walk visits a
// component's ports right after the component.
func (b *sceneBuilder) VisitPort(_ *component.Component, p *port.Port) error {
	b.sockets++
	s := socket{ID: fmt.Sprintf("p%d", b.sockets), Name: p.Name()}
	b.ports[p] = s.ID
	last := &b.scene.Components[len(b.scene.Components)-1]
	if p.IsInput() {
		last.Inputs = append(last.Inputs, s)
	} else {
		last.Outputs = append(last.Outputs, s)
	}
	return nil
}

func (b *sceneBuilder) VisitPipe(from, to *port.Port) error {
	fromID, ok := b.ports[from]
	if !ok {
		return fmt.Errorf("pipe source port %q is not in the mesh", from.Name())
	}
	toID, ok := b.ports[to]
	if !ok {
		return fmt.Errorf("pipe destination port %q is not in the mesh", to.Name())
	}
	b.scene.Pipes = append(b.scene.Pipes, cable{From: fromID, To: toID})
	return nil
}
