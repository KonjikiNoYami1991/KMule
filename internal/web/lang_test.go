package web

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestLanguages checks every language file against English, the reference:
// valid JSON, no unknown keys, no empty texts, and the same {n} placeholders.
// Missing keys are allowed (the interface shows English for them) and are
// reported with -v.
func TestLanguages(t *testing.T) {
	read := func(name string, into any) {
		t.Helper()
		data, err := fs.ReadFile(staticFiles, "static/lang/"+name)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, into); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var index []struct{ Code, Name string }
	read("index.json", &index)
	en := map[string]string{}
	read("en.json", &en)
	holes := regexp.MustCompile(`\{\d\}`)
	set := func(s string) string {
		found := holes.FindAllString(s, -1)
		sort.Strings(found)
		return strings.Join(found, "")
	}
	if len(index) == 0 || index[0].Code != "en" {
		t.Fatal("index.json must start with English")
	}
	for _, l := range index[1:] {
		if l.Name == "" {
			t.Errorf("%s: no name in index.json", l.Code)
		}
		texts := map[string]string{}
		read(l.Code+".json", &texts)
		missing := 0
		for key, ref := range en {
			got, ok := texts[key]
			switch {
			case !ok:
				missing++
			case strings.TrimSpace(got) == "":
				t.Errorf("%s: %s is empty", l.Code, key)
			case set(got) != set(ref):
				t.Errorf("%s: %s has placeholders %q, English has %q", l.Code, key, set(got), set(ref))
			}
		}
		for key := range texts {
			if _, ok := en[key]; !ok {
				t.Errorf("%s: unknown key %s", l.Code, key)
			}
		}
		t.Logf("%s (%s): %d of %d texts, %d missing", l.Code, l.Name, len(en)-missing, len(en), missing)
	}
}
