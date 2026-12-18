package agents

import (
	"fmt"
	"sort"
	"sync"
)

var (
	mu       sync.RWMutex
	drivers  = map[string]Driver{}
	defaultD string
)

// Register adds a driver. It panics on a duplicate id: registration happens at
// start-up from internal/agents/all.
func Register(d Driver) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := drivers[d.ID()]; dup {
		panic(fmt.Sprintf("agents: driver %q registered twice", d.ID()))
	}
	drivers[d.ID()] = d
}

// SetDefault names the agent used by profiles that omit `agent:`.
func SetDefault(id string) {
	mu.Lock()
	defer mu.Unlock()
	defaultD = id
}

// Default returns the id used by profiles that omit `agent:`.
func Default() string {
	mu.RLock()
	defer mu.RUnlock()
	return defaultD
}

// Lookup returns the driver for id.
func Lookup(id string) (Driver, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := drivers[id]
	return d, ok
}

// IDs lists the registered agent ids, sorted.
func IDs() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(drivers))
	for id := range drivers {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// All returns every registered driver, sorted by id.
func All() []Driver {
	var out []Driver
	for _, id := range IDs() {
		d, _ := Lookup(id)
		out = append(out, d)
	}
	return out
}
