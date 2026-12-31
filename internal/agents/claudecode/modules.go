package claudecode

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Limits on the module files read for native_review.
const (
	maxModuleFiles = 200
	maxModuleBytes = 1 << 20
)

// moduleDocs returns the text of the Markdown files gentle-ai keeps under
// <root>/gentle-ai, in path order. Reading only: a linked folder is read where
// it leads, and links inside it are not followed. What cannot be read is left
// out, so a heading that was only there is reported as not found.
func moduleDocs(root string) []string {
	dir, err := filepath.EvalSymlinks(filepath.Join(root, "gentle-ai"))
	if err != nil {
		return nil
	}
	var docs []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(p), ".md") || len(docs) >= maxModuleFiles {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > maxModuleBytes {
			return nil
		}
		if data, err := os.ReadFile(p); err == nil {
			docs = append(docs, string(data))
		}
		return nil
	})
	return docs
}
