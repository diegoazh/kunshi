package postrules

import (
	"reflect"
	"strings"
	"testing"
)

func TestUnknownBlocksListsTopLevelAndNested(t *testing.T) {
	in := "<!-- a -->\nx\n<!-- b -->\ny\n<!-- /b -->\n<!-- /a -->\n<!-- c -->\nz\n<!-- /c -->\n<!-- c -->\nagain\n<!-- /c -->\n<!-- d:start -->\nplain\n<!-- d:end -->\n"
	got, err := UnknownBlocks(in, []string{"a"}, []string{"b"})
	if err != nil || !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("got=%v err=%v (keep/drop known, duplicates once, range markers are text)", got, err)
	}
	got, _ = UnknownBlocks(in, nil, nil)
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("got=%v", got)
	}
	if got, _ := UnknownBlocks(in, []string{"a", "b", "c"}, nil); len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
}

func TestUnknownBlocksNestedInsideDroppedBlock(t *testing.T) {
	in := "<!-- drop -->\n<!-- hidden -->\nq\n<!-- /hidden -->\n<!-- /drop -->\n"
	got, _ := UnknownBlocks(in, nil, []string{"drop"})
	if !reflect.DeepEqual(got, []string{"hidden"}) {
		t.Fatalf("got=%v", got)
	}
}

func TestUnknownBlocksParseError(t *testing.T) {
	if _, err := UnknownBlocks("<!-- a -->\n", nil, nil); err == nil || !strings.Contains(err.Error(), "instruction file markers") {
		t.Fatalf("err=%v", err)
	}
}
