package engine

import (
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
)

// Restore puts back the files of a backup taken by this tool. Hashes are
// verified first and only paths inside the profile's configured locations are
// written.
func Restore(env Env, cfg *config.Config, name, id string) (backup.RestoreResult, error) {
	p, err := findProfile(cfg, name)
	if err != nil {
		return backup.RestoreResult{}, err
	}
	pa := env.pathsOf(p)
	return backup.Restore(env.StateDir, name, id, pa.root, pa.allowed(), false)
}
