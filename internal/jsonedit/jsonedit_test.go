package jsonedit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const doc = `{
  "a": 1,
  "mcpServers": {
    "engram": {"command": "engram", "env": {"TOKEN": "s3cret"}},
    "other":   {"command": "x"}
  },
  "z": [1, 2, {"k": "v,}"}]
}
`

func TestGetAndKeys(t *testing.T) {
	v, ok, err := Get([]byte(doc), "mcpServers", "other")
	if err != nil || !ok || string(v) != `{"command": "x"}` {
		t.Fatalf("v=%q ok=%v err=%v", v, ok, err)
	}
	if _, ok, _ := Get([]byte(doc), "nope"); ok {
		t.Error("missing key found")
	}
	if _, ok, _ := Get([]byte(doc), "a", "b"); ok {
		t.Error("path through non-object found")
	}
	keys, err := Keys([]byte(doc), "mcpServers")
	if err != nil || !reflect.DeepEqual(keys, []string{"engram", "other"}) {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
	if k, _ := Keys([]byte(doc)); !reflect.DeepEqual(k, []string{"a", "mcpServers", "z"}) {
		t.Fatalf("top keys=%v", k)
	}
}

func TestGetRejectsInvalid(t *testing.T) {
	for _, in := range []string{"", "[1]", `{"a": }`, `{"a": 1`} {
		if _, _, err := Get([]byte(in), "a"); err == nil {
			t.Errorf("expected error for %q", in)
		}
	}
}

func TestDeleteMiddleFirstLastOnly(t *testing.T) {
	out, err := Delete([]byte(doc), []string{"mcpServers"}, "engram")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(doc, `    "engram": {"command": "engram", "env": {"TOKEN": "s3cret"}},
`, "", 1)
	if string(out) != want {
		t.Fatalf("first delete:\n%s", out)
	}
	out, _ = Delete([]byte(doc), []string{"mcpServers"}, "other")
	want = strings.Replace(doc, `,
    "other":   {"command": "x"}`, "", 1)
	if string(out) != want {
		t.Fatalf("last delete:\n%s", out)
	}
	out, _ = Delete([]byte(doc), nil, "mcpServers")
	if !json.Valid(out) || strings.Contains(string(out), "mcpServers") || !strings.Contains(string(out), `"z": [1, 2`) {
		t.Fatalf("middle delete:\n%s", out)
	}
	out, _ = Delete([]byte(`{"a": 1}`), nil, "a")
	if string(out) != `{}` {
		t.Fatalf("only member: %q", out)
	}
	out, _ = Delete([]byte(doc), nil, "absent")
	if string(out) != doc {
		t.Fatal("absent key changed the document")
	}
}

func TestDeleteMissingParentIsNoop(t *testing.T) {
	out, err := Delete([]byte(`{"a":1}`), []string{"mcpServers"}, "x")
	if err != nil || string(out) != `{"a":1}` {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestSetReplaceAppendAndEmpty(t *testing.T) {
	in := "{\n  \"a\": 1,\n  \"outputStyle\": \"Old\",\n  \"b\": 2\n}\n"
	out, err := Set([]byte(in), nil, "outputStyle", []byte(`"New"`))
	if err != nil || string(out) != strings.Replace(in, `"Old"`, `"New"`, 1) {
		t.Fatalf("replace: %q err=%v", out, err)
	}
	out, _ = Set([]byte("{\n  \"a\": 1\n}\n"), nil, "outputStyle", []byte(`"X"`))
	if string(out) != "{\n  \"a\": 1,\n  \"outputStyle\": \"X\"\n}\n" {
		t.Fatalf("append: %q", out)
	}
	out, _ = Set([]byte("{}"), nil, "k", []byte(`1`))
	if string(out) != "{\n  \"k\": 1\n}" {
		t.Fatalf("empty: %q", out)
	}
	out, _ = Set([]byte(`{"a":1}`), nil, "k", []byte(`1`))
	if string(out) != `{"a":1,"k": 1}` {
		t.Fatalf("compact: %q", out)
	}
	out, err = Set([]byte(`{"p": {"q": 1}}`), []string{"p"}, "r", []byte(`2`))
	if err != nil || !json.Valid(out) {
		t.Fatalf("nested: %q err=%v", out, err)
	}
	if _, err := Set([]byte(`{"p": 1}`), []string{"p"}, "r", []byte(`2`)); err == nil {
		t.Fatal("expected error setting inside a non-object")
	}
	if _, err := Set([]byte(`{}`), []string{"missing"}, "r", []byte(`2`)); err == nil {
		t.Fatal("expected error for missing parent")
	}
}

func TestDeleteErrorsOnInvalidJSON(t *testing.T) {
	if _, err := Delete([]byte(`{"a": `), nil, "a"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := Keys([]byte(`[1]`)); err == nil {
		t.Fatal("expected error")
	}
}
