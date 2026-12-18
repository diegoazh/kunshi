// Package jsonedit makes minimal, formatting-preserving edits to JSON objects.
//
// Files such as ~/.claude.json hold secrets and user state that must survive
// byte-for-byte, so edits splice the original bytes instead of re-marshalling.
// Errors never include document content.
package jsonedit

import (
	"bytes"
	"encoding/json"
	"errors"
)

type member struct {
	key                        string
	keyStart, valStart, valEnd int
}

// object describes one JSON object located inside a larger document.
type object struct {
	open, close int // offsets of '{' and '}'
	members     []member
}

var errNotObject = errors.New("jsonedit: value is not an object")

// parseObject parses the object that starts at data[lo:hi] (leading
// whitespace allowed). Offsets in the result are absolute.
func parseObject(data []byte, lo, hi int) (object, error) {
	dec := json.NewDecoder(bytes.NewReader(data[lo:hi]))
	tok, err := dec.Token()
	if err != nil {
		return object{}, errors.New("jsonedit: invalid JSON")
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return object{}, errNotObject
	}
	obj := object{open: lo + int(dec.InputOffset()) - 1}
	for dec.More() {
		prev := int(dec.InputOffset())
		ktok, err := dec.Token()
		if err != nil {
			return object{}, errors.New("jsonedit: invalid JSON")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return object{}, errors.New("jsonedit: invalid JSON")
		}
		keyStart := prev + bytes.IndexByte(data[lo+prev:hi], '"')
		end := lo + int(dec.InputOffset())
		obj.members = append(obj.members, member{key: ktok.(string), keyStart: lo + keyStart - 0, valStart: end - len(raw), valEnd: end})
	}
	if _, err := dec.Token(); err != nil {
		return object{}, errors.New("jsonedit: invalid JSON")
	}
	obj.close = lo + int(dec.InputOffset()) - 1
	return obj, nil
}

func find(o object, key string) (int, bool) {
	for i, m := range o.members {
		if m.key == key {
			return i, true
		}
	}
	return 0, false
}

// locate walks path from the document root and returns the object found.
// found is false when a path element is absent or not an object.
func locate(data []byte, path []string) (obj object, found bool, err error) {
	if !json.Valid(data) {
		return object{}, false, errors.New("jsonedit: invalid JSON")
	}
	obj, err = parseObject(data, 0, len(data))
	if err != nil {
		return object{}, false, err
	}
	for _, p := range path {
		i, ok := find(obj, p)
		if !ok {
			return object{}, false, nil
		}
		m := obj.members[i]
		obj, err = parseObject(data, m.valStart, m.valEnd)
		if errors.Is(err, errNotObject) {
			return object{}, false, nil
		}
		if err != nil {
			return object{}, false, err
		}
	}
	return obj, true, nil
}

// Get returns the raw value at path (object keys only).
func Get(data []byte, path ...string) ([]byte, bool, error) {
	if len(path) == 0 {
		if !json.Valid(data) {
			return nil, false, errors.New("jsonedit: invalid JSON")
		}
		return bytes.TrimSpace(data), true, nil
	}
	parent, found, err := locate(data, path[:len(path)-1])
	if err != nil || !found {
		return nil, false, err
	}
	i, ok := find(parent, path[len(path)-1])
	if !ok {
		return nil, false, nil
	}
	m := parent.members[i]
	return data[m.valStart:m.valEnd], true, nil
}

// Keys lists the member names of the object at path, in order.
func Keys(data []byte, path ...string) ([]string, error) {
	obj, found, err := locate(data, path)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	keys := make([]string, len(obj.members))
	for i, m := range obj.members {
		keys[i] = m.key
	}
	return keys, nil
}

func splice(data []byte, from, to int, repl []byte) []byte {
	out := make([]byte, 0, len(data)-(to-from)+len(repl))
	out = append(out, data[:from]...)
	out = append(out, repl...)
	return append(out, data[to:]...)
}

// Set sets key to the already-encoded JSON value inside the object at parent.
func Set(data []byte, parent []string, key string, value []byte) ([]byte, error) {
	if !json.Valid(value) {
		return nil, errors.New("jsonedit: value is not valid JSON")
	}
	obj, found, err := locate(data, parent)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("jsonedit: parent object not found")
	}
	if i, ok := find(obj, key); ok {
		m := obj.members[i]
		return splice(data, m.valStart, m.valEnd, value), nil
	}
	k, _ := json.Marshal(key)
	if len(obj.members) == 0 {
		return splice(data, obj.open+1, obj.close, []byte("\n  "+string(k)+": "+string(value)+"\n")), nil
	}
	last := obj.members[len(obj.members)-1]
	ws := last.keyStart
	for ws > obj.open+1 && bytes.IndexByte([]byte(" \t\r\n"), data[ws-1]) >= 0 {
		ws--
	}
	ins := append([]byte(","), data[ws:last.keyStart]...)
	ins = append(ins, k...)
	ins = append(ins, ": "...)
	ins = append(ins, value...)
	return splice(data, last.valEnd, last.valEnd, ins), nil
}

// Delete removes key from the object at parent. A missing key or parent is a no-op.
func Delete(data []byte, parent []string, key string) ([]byte, error) {
	obj, found, err := locate(data, parent)
	if err != nil || !found {
		return data, err
	}
	i, ok := find(obj, key)
	if !ok {
		return data, nil
	}
	n := len(obj.members)
	m := obj.members[i]
	switch {
	case n == 1:
		return splice(data, obj.open+1, obj.close, nil), nil
	case i < n-1:
		return splice(data, m.keyStart, obj.members[i+1].keyStart, nil), nil
	default:
		return splice(data, obj.members[i-1].valEnd, m.valEnd, nil), nil
	}
}
