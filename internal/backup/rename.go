package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// RenameManifest changes the profile name a backup's manifest records from
// from to to, and leaves every other byte as it was. The backup is the one in
// <state>/backups/<folder>/<id>; folder is wherever the profile's backups are
// right now. A manifest that already names to is left alone. One that names
// anything else is an error and is not written. Nothing is followed: the
// folders must be real directories and the manifest a regular file.
func RenameManifest(state, folder, id, from, to string) error {
	if !safeName.MatchString(folder) || !safeName.MatchString(id) {
		return fmt.Errorf("invalid profile or backup id %q/%q", folder, id)
	}
	path := filepath.Join(state, "backups")
	for _, part := range []string{"", folder, id, "manifest.json"} {
		path = filepath.Join(path, part)
		st, err := os.Lstat(path)
		if err != nil {
			return err
		}
		isFile := part == "manifest.json"
		if fsutil.IsReparsePoint(st) || isFile != st.Mode().IsRegular() || !isFile && !st.IsDir() {
			return fmt.Errorf("%s is a link or not what a backup holds; it was not touched", path)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := renameProfileValue(data, from, to)
	if err != nil {
		return fmt.Errorf("backup %s: %w", id, err)
	}
	if bytes.Equal(out, data) {
		return nil
	}
	return fsutil.WriteFileAtomic(path, out, 0o600)
}

var errManifest = errors.New("the manifest is corrupt or names another profile")

// renameProfileValue rewrites the top-level "profile" string of a manifest in
// place, so keys this version does not know and the layout survive.
func renameProfileValue(data []byte, from, to string) ([]byte, error) {
	var m struct {
		Profile string `json:"profile"`
	}
	switch err := json.Unmarshal(data, &m); {
	case err != nil:
		return nil, errManifest
	case m.Profile == to:
		return data, nil
	case m.Profile != from:
		return nil, errManifest
	}
	// The document parsed, so the decoder cannot fail below.
	dec := json.NewDecoder(bytes.NewReader(data))
	_, _ = dec.Token() // {
	var out []byte
	done := 0
	for dec.More() {
		key, _ := dec.Token()
		var raw json.RawMessage
		_ = dec.Decode(&raw)
		var v string
		// json matches the key ignoring case, so this does too.
		if k, _ := key.(string); !strings.EqualFold(k, "profile") || json.Unmarshal(raw, &v) != nil || v != from {
			continue
		}
		end := int(dec.InputOffset())
		out = append(out, data[done:end-len(raw)]...)
		out = append(out, strconv.Quote(to)...)
		done = end
	}
	return append(out, data[done:]...), nil
}
