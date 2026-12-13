package debugger

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
)

//go:embed ui
var uiFiles embed.FS

// Handler serves the UI at / and its JSON API under /api/:
//
//	GET    /api/snapshot     the current Snapshot
//	GET    /api/events       server-sent events, one Snapshot per change
//	POST   /api/step         run one cycle
//	POST   /api/continue     run to the next breakpoint
//	POST   /api/pause        pause before the next cycle
//	POST   /api/breakpoints  add a Breakpoint (JSON body)
//	DELETE /api/breakpoints  remove a Breakpoint (JSON body)
//
// It has no authentication: serve it on localhost. Two checks keep other web
// pages open in the same browser out:
//
//   - Requests whose Host header is not localhost, 127.0.0.1 or [::1] (any
//     port), or a host given with WithAllowedHosts, get 403. This stops DNS
//     rebinding, where a page on a name that resolves to 127.0.0.1 would be
//     same-origin and could read the snapshot and drive the run.
//   - Cross-origin requests that change state are refused
//     (http.CrossOriginProtection).
func (d *Debugger) Handler() http.Handler {
	mux := http.NewServeMux()
	ui, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		panic(err) // the embedded directory is part of the build
	}
	mux.Handle("GET /", http.FileServerFS(ui))
	mux.HandleFunc("GET /api/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, d.Snapshot())
	})
	mux.HandleFunc("GET /api/events", d.events)
	mux.HandleFunc("POST /api/step", d.control(d.Step))
	mux.HandleFunc("POST /api/continue", d.control(d.Continue))
	mux.HandleFunc("POST /api/pause", d.control(d.Pause))
	mux.HandleFunc("POST /api/breakpoints", d.breakpoint(d.Break))
	mux.HandleFunc("DELETE /api/breakpoints", d.breakpoint(d.Clear))
	return d.checkHost(http.NewCrossOriginProtection().Handler(mux))
}

// hostName is host without its port and IPv6 brackets, in lower case:
// "[::1]:8080" gives "::1".
func hostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

// checkHost refuses requests for a host name the debugger does not answer.
func (d *Debugger) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !d.allowedHosts[hostName(r.Host)] {
			http.Error(w, "host not allowed: open the debugger on localhost, or see WithAllowedHosts", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (d *Debugger) control(action func()) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		action()
		writeJSON(w, d.Snapshot())
	}
}

func (d *Debugger) breakpoint(action func(Breakpoint)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var b Breakpoint
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&b); err != nil || b.Component == "" {
			http.Error(w, "want a JSON body {\"component\": ..., \"port\": ...}", http.StatusBadRequest)
			return
		}
		action(b)
		writeJSON(w, d.Snapshot())
	}
}

func (d *Debugger) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	for {
		changed := d.changes()
		data, err := json.Marshal(d.Snapshot())
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		flusher.Flush()
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	// Headers are sent once encoding starts; a failure here is a gone client.
	_ = json.NewEncoder(w).Encode(v)
}
