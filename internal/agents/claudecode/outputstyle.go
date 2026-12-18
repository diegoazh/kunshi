package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/jsonedit"
)

// PlanOutputStyle computes the settings.json that SetOutputStyle would write,
// without writing. changed is false when outputStyle already has that value.
// A missing file plans a new document.
func PlanOutputStyle(path, style string) (out []byte, changed bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data = []byte("{}\n")
	} else if err != nil {
		return nil, false, err
	}
	value, err := encodeString(style)
	if err != nil {
		return nil, false, err
	}
	if cur, ok, err := jsonedit.Get(data, "outputStyle"); err != nil {
		return nil, false, err
	} else if ok && bytes.Equal(cur, value) {
		return data, false, nil
	}
	out, err = jsonedit.Set(data, nil, "outputStyle", value)
	return out, err == nil, err
}

// SetOutputStyle sets "outputStyle" in the settings.json at path, changing
// nothing else (formatting and key order are preserved by a minimal splice).
// A missing file is created. It reports whether the file was modified.
func SetOutputStyle(path, style string) (bool, error) {
	out, changed, err := PlanOutputStyle(path, style)
	if err != nil || !changed {
		return false, err
	}
	return true, fsutil.WriteFileAtomic(path, out, 0o600)
}

// encodeString JSON-encodes s without HTML escaping.
func encodeString(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
