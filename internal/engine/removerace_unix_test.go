//go:build !windows

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Another process swaps directories for links to a tree outside while the
// removal runs. Nothing outside may be deleted, however the swap interleaves.
// Rounds are fixed and small, so the test is bounded; the removal cannot
// follow a link by construction, so it passes every time, while a removal that
// walks by path and deletes files itself loses files of the victim in nearly
// every round.
func TestRemoveTreeCannotBeSteeredOutsideByASwapDuringTheRemoval(t *testing.T) {
	victim, files := victimTree(t, 300)
	for round := 0; round < 6; round++ {
		dir := t.TempDir()
		wr(t, filepath.Join(dir, ownerMarker), "state\n")
		for i := 0; i < 400; i++ {
			wr(t, filepath.Join(dir, fmt.Sprintf("d%03d", i), "f"), "s")
		}
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 399; i >= 0; i-- {
				select {
				case <-stop:
					return
				default:
				}
				p := filepath.Join(dir, fmt.Sprintf("d%03d", i))
				if os.Rename(p, p+".bak") == nil {
					_ = os.Symlink(victim, p)
				}
			}
		}()
		_ = removeTree(dir)
		close(stop)
		wg.Wait()
		if !allExist(files) {
			t.Fatalf("round %d: files outside the directory were deleted", round)
		}
	}
}
