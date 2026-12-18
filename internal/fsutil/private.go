package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"strconv"
)

// MkdirTempPrivate is os.MkdirTemp for a directory that will hold secrets: on
// Windows it is created with an access list limited to the current user,
// SYSTEM and Administrators (see MkdirPrivate).
func MkdirTempPrivate(parent, prefix string) (string, error) {
	for try := 0; ; try++ {
		name := parent + string(os.PathSeparator) + prefix + strconv.FormatUint(uint64(rand.Uint32()), 10)
		err := MkdirPrivate(name)
		if err == nil {
			return name, nil
		}
		if errors.Is(err, fs.ErrExist) && try < 10000 {
			continue
		}
		return "", fmt.Errorf("create a private temporary directory in %s: %w", parent, err)
	}
}
