package debugger

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chain builds gen -> double -> sink. gen activates in cycle 1, double in 2,
// sink in 3; cycle 4 is idle and ends the run.
func chain(t *testing.T) *fmesh.FMesh {
	t.Helper()
	pass := func(f func(int) int) component.ActivationFunc {
		return func(_ context.Context, this *component.Component) error {
			n := this.InputByName("in").Signals().FirstPayloadOrDefault[int](0)
			this.State().Set("last", n)
			return this.OutputByName("out").PutSignals(signal.New(f(n)).WithMeta("from", this.Name()))
		}
	}
	gen := mustComponent("gen", component.WithInputs("in"), component.WithOutputs("out"),
		component.WithActivationFunc(pass(func(n int) int { return n + 1 })))
	double := mustComponent("double", component.WithInputs("in"), component.WithOutputs("out"),
		component.WithDescription("n * 2"),
		component.WithActivationFunc(pass(func(n int) int { return n * 2 })))
	sink := mustComponent("sink", component.WithInputs("in"), component.WithOutputs("out"),
		component.WithActivationFunc(pass(func(n int) int { return n })))
	require.NoError(t, gen.OutputByName("out").PipeTo(double.InputByName("in")))
	require.NoError(t, double.OutputByName("out").PipeTo(sink.InputByName("in")))

	fm, err := fmesh.New("chain", fmesh.WithUnlimitedTime())
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(gen, double, sink))
	require.NoError(t, gen.InputByName("in").PutSignals(signal.New(1)))
	return fm
}

type runResult struct {
	ri  *fmesh.RuntimeInfo
	err error
}

func start(ctx context.Context, fm *fmesh.FMesh) <-chan runResult {
	done := make(chan runResult, 1)
	go func() {
		ri, err := fm.Run(ctx)
		done <- runResult{ri, err}
	}()
	return done
}

func waitPaused(t *testing.T, d *Debugger) *Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := d.WaitPaused(ctx)
	require.NoError(t, err)
	return d.Snapshot()
}

func componentIn(s *Snapshot, name string) Component {
	for _, c := range s.Components {
		if c.Name == name {
			return c
		}
	}
	return Component{}
}

func TestStepThroughARun(t *testing.T) {
	fm := chain(t)
	d, err := New(fm)
	require.NoError(t, err)

	before := d.Snapshot()
	assert.Equal(t, 0, before.Cycle)
	assert.Equal(t, []Pipe{
		{FromComponent: "double", FromPort: "out", ToComponent: "sink", ToPort: "in"},
		{FromComponent: "gen", FromPort: "out", ToComponent: "double", ToPort: "in"},
	}, before.Pipes)

	done := start(context.Background(), fm)

	s := waitPaused(t, d)
	assert.Equal(t, 1, s.Cycle)
	assert.Equal(t, Paused, s.Mode)
	assert.True(t, componentIn(s, "gen").WillRun)
	assert.False(t, componentIn(s, "double").WillRun)

	d.Step()
	s = waitPaused(t, d)
	assert.Equal(t, 2, s.Cycle)
	assert.Equal(t, []Activation{{Component: "gen", Code: "Success"}}, s.LastCycle)
	in := componentIn(s, "double").Inputs[0]
	require.Len(t, in.Signals, 1)
	assert.Equal(t, Signal{Payload: "2", Type: "int", Meta: map[string]string{"from": "gen"}}, in.Signals[0])
	assert.Equal(t, map[string]string{"last": "1"}, componentIn(s, "gen").State)
	assert.Equal(t, "n * 2", componentIn(s, "double").Description)

	d.Step()
	s = waitPaused(t, d)
	assert.Equal(t, 3, s.Cycle)
	assert.Equal(t, "4", componentIn(s, "sink").Inputs[0].Signals[0].Payload)

	d.Continue()
	r := <-done
	require.NoError(t, r.err)
	assert.Equal(t, Finished, d.Mode())
	assert.Equal(t, 4, r.ri.Cycles.Len())
}

func TestBreakpoints(t *testing.T) {
	fm := chain(t)
	d, err := New(fm, WithStartRunning(), WithBreakpoints(OnComponent("sink")))
	require.NoError(t, err)
	done := start(context.Background(), fm)

	s := waitPaused(t, d)
	assert.Equal(t, 3, s.Cycle, "sink activates in cycle 3")
	assert.Equal(t, []Breakpoint{OnComponent("sink")}, s.Hit)

	d.Clear(OnComponent("sink"))
	assert.Empty(t, d.Breakpoints())
	d.Continue()
	require.NoError(t, (<-done).err)
}

func TestPortBreakpointAndSecondRun(t *testing.T) {
	fm := chain(t)
	d, err := New(fm, WithStartRunning())
	require.NoError(t, err)
	d.Break(OnPort("double", "in"))
	d.Break(OnPort("double", "missing"))
	d.Break(OnComponent("nobody"))

	done := start(context.Background(), fm)
	s := waitPaused(t, d)
	assert.Equal(t, 2, s.Cycle)
	assert.Equal(t, []Breakpoint{OnPort("double", "in")}, s.Hit)
	d.Continue()
	require.NoError(t, (<-done).err)

	// A second run pauses before its first cycle again.
	require.NoError(t, fm.ComponentByName("gen").InputByName("in").PutSignals(signal.New(5)))
	done = start(context.Background(), fm)
	require.Eventually(t, func() bool { return d.Mode() != Finished }, 5*time.Second, time.Millisecond)
	s = waitPaused(t, d)
	assert.Equal(t, 1, s.Cycle)
	assert.Equal(t, Paused, s.Mode)
	d.Continue()
	assert.Equal(t, 2, waitPaused(t, d).Cycle, "the port breakpoint still holds")
	d.Continue()
	require.NoError(t, (<-done).err)
}

func TestPause(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 100)
	slow := mustComponent("slow", component.WithInputs("in"), component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			started <- struct{}{}
			<-release
			return this.OutputByName("out").PutSignals(signal.New(1))
		}))
	require.NoError(t, slow.LoopbackPipe("out", "in"))
	fm, err := fmesh.New("loop", fmesh.WithCyclesLimit(100))
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(slow))
	require.NoError(t, slow.InputByName("in").PutSignals(signal.New(0)))

	d, err := New(fm, WithStartRunning())
	require.NoError(t, err)
	done := start(context.Background(), fm)

	<-started // cycle 1 is activating
	d.Pause()
	release <- struct{}{} // let cycle 1 finish
	s := waitPaused(t, d)
	assert.Equal(t, 2, s.Cycle)

	close(release)
	d.Continue()
	r := <-done
	require.ErrorIs(t, r.err, fmesh.ErrReachedMaxAllowedCycles)
}

func TestCancelWhilePaused(t *testing.T) {
	fm := chain(t)
	d, err := New(fm)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := start(ctx, fm)
	waitPaused(t, d)
	cancel()
	r := <-done
	require.ErrorIs(t, r.err, context.Canceled)
	assert.Equal(t, Finished, d.Mode())
}

func TestNextRunAfterCancelAndContinueBetweenRuns(t *testing.T) {
	fm := chain(t)
	d, err := New(fm)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := start(ctx, fm)
	waitPaused(t, d)
	cancel()
	require.Error(t, (<-done).err)

	// Continue between runs: the next run starts running.
	d.Continue()
	gen := fm.ComponentByName("gen")
	for c := range fm.Components().All() {
		require.NoError(t, c.ClearInputs(context.Background()))
	}
	require.NoError(t, gen.InputByName("in").PutSignals(signal.New(1)))
	r := <-start(context.Background(), fm)
	require.NoError(t, r.err)
	assert.Equal(t, Finished, d.Mode())
}

func TestCrossOriginControlIsRefused(t *testing.T) {
	d, err := New(chain(t))
	require.NoError(t, err)
	srv := httptest.NewServer(d.Handler())
	defer srv.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/continue", http.NoBody) //nolint:noctx // test server
	require.NoError(t, err)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestOtherHostsAreRefused(t *testing.T) {
	d, err := New(chain(t), WithAllowedHosts("Debug.Box", "other.box:9000", "[fe80::1]"))
	require.NoError(t, err)
	srv := httptest.NewServer(d.Handler())
	defer srv.Close()

	get := func(host string) int {
		req, reqErr := http.NewRequest(http.MethodGet, srv.URL+"/api/snapshot", http.NoBody) //nolint:noctx // test server
		require.NoError(t, reqErr)
		req.Host = host
		resp, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode
	}
	for _, host := range []string{"localhost:8080", "LOCALHOST", "127.0.0.1:1", "[::1]:8080", "[::1]", "debug.box:80", "other.box", "[fe80::1]:8080"} {
		assert.Equal(t, http.StatusOK, get(host), host)
	}
	// A page on a rebound name is same-origin for the browser: only the Host
	// header tells it apart.
	for _, host := range []string{"attacker.example:8080", "attacker.example", "127.0.0.2", "localhost.attacker.example"} {
		assert.Equal(t, http.StatusForbidden, get(host), host)
	}
}

func TestNewWhileRunningFails(t *testing.T) {
	fm := chain(t)
	d, err := New(fm)
	require.NoError(t, err)
	done := start(context.Background(), fm)
	waitPaused(t, d)

	_, err = New(fm)
	require.ErrorIs(t, err, fmesh.ErrStructureLocked)
	d.Continue()
	require.NoError(t, (<-done).err)
}

func TestHTTP(t *testing.T) {
	fm := chain(t)
	d, err := New(fm)
	require.NoError(t, err)
	srv := httptest.NewServer(d.Handler())
	defer srv.Close()

	for _, path := range []string{"/", "/app.js", "/style.css"} {
		resp, getErr := http.Get(srv.URL + path) //nolint:noctx // test server
		require.NoError(t, getErr)
		body, _ := io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusOK, resp.StatusCode, path)
		assert.NotEmpty(t, body, path)
	}

	events, err := http.Get(srv.URL + "/api/events") //nolint:noctx // test server
	require.NoError(t, err)
	defer func() { _ = events.Body.Close() }()
	assert.Equal(t, "text/event-stream", events.Header.Get("Content-Type"))
	lines := bufio.NewScanner(events.Body)
	nextEvent := func() *Snapshot {
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				var s Snapshot
				require.NoError(t, json.Unmarshal([]byte(data), &s))
				return &s
			}
		}
		t.Fatal("event stream ended")
		return nil
	}
	assert.Equal(t, "chain", nextEvent().Mesh)

	done := start(context.Background(), fm)
	waitPaused(t, d)

	post := func(method, path, body string) *http.Response {
		req, reqErr := http.NewRequest(method, srv.URL+path, strings.NewReader(body)) //nolint:noctx // test server
		require.NoError(t, reqErr)
		resp, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		require.NoError(t, resp.Body.Close())
		return resp
	}
	assert.Equal(t, http.StatusOK, post(http.MethodPost, "/api/breakpoints", `{"component":"sink"}`).StatusCode)
	assert.Equal(t, http.StatusBadRequest, post(http.MethodPost, "/api/breakpoints", `{}`).StatusCode)
	assert.Equal(t, []Breakpoint{OnComponent("sink")}, d.Breakpoints())

	post(http.MethodPost, "/api/continue", "")
	s := waitPaused(t, d)
	assert.Equal(t, 3, s.Cycle)

	var seen *Snapshot
	for seen == nil || seen.Cycle != 3 || seen.Mode != Paused {
		seen = nextEvent()
	}
	assert.Equal(t, []Breakpoint{OnComponent("sink")}, seen.Hit)

	post(http.MethodDelete, "/api/breakpoints", `{"component":"sink"}`)
	post(http.MethodPost, "/api/step", "")
	waitPaused(t, d)
	post(http.MethodPost, "/api/continue", "")
	require.NoError(t, (<-done).err)

	resp, err := http.Get(srv.URL + "/api/snapshot") //nolint:noctx // test server
	require.NoError(t, err)
	var final Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&final))
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, Finished, final.Mode)
}

var errTest = errors.New("test")

func TestFailedActivationShows(t *testing.T) {
	bad := mustComponent("bad", component.WithInputs("in"),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return errTest }))
	fm, err := fmesh.New("m", fmesh.WithErrorHandlingStrategy(fmesh.IgnoreAll))
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(bad))
	require.NoError(t, bad.InputByName("in").PutSignals(signal.New(1)))
	d, err := New(fm)
	require.NoError(t, err)
	done := start(context.Background(), fm)
	waitPaused(t, d)
	d.Step()
	s := waitPaused(t, d)
	require.Len(t, s.LastCycle, 1)
	assert.Equal(t, "Finished with error", s.LastCycle[0].Code)
	assert.Contains(t, s.LastCycle[0].Error, "test")
	d.Continue()
	require.NoError(t, (<-done).err)
}
