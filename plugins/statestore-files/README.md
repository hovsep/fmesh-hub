# statestore-files: component State in files

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/plugins/statestore-files/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

fmesh keeps a component's `State()` in a state store when the component has one. fmesh itself
ships the contract (`statestore.Store`), the Gob and JSON codecs and an in-memory store. This
module is a component plugin with a store that outlives the process: one JSON file per scope in a
directory.

## Install

```sh
go get github.com/hovsep/fmesh-hub/plugins/statestore-files
```

## Use

`files.WithStore(dir)` is a component option:

```go
import files "github.com/hovsep/fmesh-hub/plugins/statestore-files"

c, err := component.New("counter",
    files.WithStore("/var/lib/myapp/state"),
    component.WithActivationFunc(count),
)
```

It adds the component plugin named `files.PluginName`, which creates the directory and sets the
store on the component:

- `component.New` fails when the directory cannot be created.
- A component holds one file store: a second `files.WithStore` fails `component.New`.
- `c.HasPlugin(files.PluginName)` tells a file-backed component.
- State options go after the directory:
  `files.WithStore(dir, component.WithStateCodec(statestore.JSON()))`.
- Plugins start after every option has run, so `files.WithStore` replaces a store set with
  `component.WithStateStore` on the same component.

`files.New(dir)` returns the `statestore.Store` behind the plugin, for code that wants the store
value itself: `component.WithStateStore(store)`, `c.SetStateStore(store)` or a test.

The component now loads its State from `dir` before its first activation and writes
changes back after every activation that succeeds or waits. A failed activation rolls State back.
How loading, committing and rollback work is described in the fmesh wiki:
[Keeping state in a store](https://github.com/hovsep/fmesh/wiki/301.-Component#keeping-state-in-a-store).

## The files

- One file per scope (`mesh name/component name`, with the optional
  `component.WithStateScopePrefix` in front). The scope is URL-escaped into the file name, so
  `app/counter` is `app%2Fcounter.json`.
- The file is a JSON object of key to value bytes (base64). With
  `component.WithStateCodec(statestore.JSON())` those bytes are
  themselves JSON, readable by other systems; with the default Gob codec they keep Go types
  exactly.
- A save writes a temporary file, syncs it, renames it over the old one and syncs the directory,
  so a crash leaves the old or the new file, never half of one.
- A scope whose last key is deleted removes its file.
- One lock per directory covers all scopes and every `Store` on that directory in the process.
  Two processes writing the same scope is last-write-wins.
- The directory sync after the rename is best effort: once the new file is in place, `Save`
  reports success.
- File names have limits the store does not hide: on a case-insensitive file system, scopes that
  differ only in case share a file; a scope whose escaped name passes 255 bytes (each non-ASCII
  byte escapes to 3) cannot be saved; on Windows, reserved names such as `con` or `nul` fail.

## Tests

The store passes fmesh's conformance suite, `statestoretest.Run`, plus tests for restarts, the
file layout and broken files. Write your own store the same way:

```go
func TestMyStore(t *testing.T) {
    statestoretest.Run(t, func(t *testing.T) statestore.Store { return newMyStore(t) })
}
```
