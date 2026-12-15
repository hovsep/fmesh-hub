package statestore

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
)

// Store keeps the state of many components, each under its own scope.
// Implementations must be safe for concurrent use: components of one cycle
// commit in parallel.
type Store interface {
	// Load returns every key stored for scope. A scope never saved returns an
	// empty map and no error.
	Load(ctx context.Context, scope string) (map[string][]byte, error)
	// Save writes put and removes del for scope, atomically: after an error
	// the stored scope is unchanged.
	Save(ctx context.Context, scope string, put map[string][]byte, del []string) error
}

// Codec turns state values into bytes and back. Marshal must return a slice
// the caller owns, and Unmarshal a fresh value on every call: the plugin
// keeps the bytes as its committed copy and decodes them again on rollback.
type Codec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte) (any, error)
}

// Gob returns the default codec, encoding/gob over an interface value. It keeps
// Go types exactly, with gob's rules: every non-basic type (even
// map[string]int) must be registered with gob.Register, a pointer comes back as
// its value, unexported fields are dropped, and a nil *T in State cannot be
// encoded.
func Gob() Codec { return gobCodec{} }

type gobCodec struct{}

func (gobCodec) Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(&v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (gobCodec) Unmarshal(data []byte) (any, error) {
	var v any
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// JSON returns a codec over encoding/json. Stored values are readable by other
// systems, but types are not kept: every number comes back as float64, a
// struct as map[string]any, a slice as []any.
func JSON() Codec { return jsonCodec{} }

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }

func (jsonCodec) Unmarshal(data []byte) (any, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return v, nil
}
