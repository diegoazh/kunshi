package config

import (
	"fmt"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

// Holds reports whether cur still says everything that the edit from before to
// after added or took away. Settings are compared by what they mean, so a
// comment, a new layout, a profile added, removed or renamed, or any other edit
// made since does not count against it. A profile that is no longer there says
// nothing either way.
func Holds(before, after, cur []byte) bool {
	var b, a, c any
	if yaml.Unmarshal(before, &b) != nil || yaml.Unmarshal(after, &a) != nil || yaml.Unmarshal(cur, &c) != nil {
		return false
	}
	return holds(b, a, c)
}

func holds(before, after, cur any) bool {
	if reflect.DeepEqual(before, after) {
		return true
	}
	bm, bIsMap := before.(map[string]any)
	am, aIsMap := after.(map[string]any)
	if (bIsMap || before == nil) && aIsMap {
		cm, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		for key, value := range am {
			if !holds(bm[key], value, cm[key]) {
				return false
			}
		}
		for key := range bm {
			if _, kept := am[key]; !kept && cm[key] != nil {
				return false
			}
		}
		return true
	}
	bl, bIsList := before.([]any)
	al, aIsList := after.([]any)
	if (bIsList || before == nil) && aIsList {
		cl, _ := cur.([]any)
		for _, item := range al {
			key, profile := identity(item)
			old, existed := find(bl, key)
			now, there := find(cl, key)
			switch {
			case profile && !there: // removed since
			case !there || (existed && !holds(old, item, now)) || (!existed && !holds(nil, item, now)):
				return false
			}
		}
		for _, item := range bl {
			key, profile := identity(item)
			if _, kept := find(al, key); kept || profile {
				continue
			}
			if _, there := find(cl, key); there {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(after, cur)
}

// identity names a list item: a profile by its folder, which a rename keeps, an
// adapted section by its heading, anything else by its value.
func identity(item any) (key string, profile bool) {
	m, ok := item.(map[string]any)
	switch {
	case ok && m["name"] != nil:
		if m["root"] != nil {
			return fmt.Sprint("root ", m["root"]), true
		}
		return fmt.Sprint("name ", m["name"]), true
	case ok && m["heading"] != nil:
		return fmt.Sprint("heading ", m["heading"]), false
	}
	return fmt.Sprint("value ", item), false
}

func find(list []any, key string) (any, bool) {
	i := slices.IndexFunc(list, func(item any) bool { k, _ := identity(item); return k == key })
	if i < 0 {
		return nil, false
	}
	return list[i], true
}
