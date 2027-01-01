package web

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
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
	// A placeholder is {0} or a choice of plural forms, {0|one:…|other:…}.
	holes := regexp.MustCompile(`\{(\d)(?:\|([^{}]*))?\}`)
	classes := map[string]bool{"zero": true, "one": true, "two": true, "few": true, "many": true, "other": true}
	set := func(s string) string {
		seen := map[string]bool{}
		for _, m := range holes.FindAllStringSubmatch(s, -1) {
			seen[m[1]] = true
		}
		found := make([]string, 0, len(seen))
		for n := range seen {
			found = append(found, n)
		}
		sort.Strings(found)
		return strings.Join(found, "")
	}
	// plurals reports what is wrong with the plural forms of a text.
	plurals := func(s string) string {
		for _, m := range holes.FindAllStringSubmatch(s, -1) {
			if !strings.Contains(m[0], "|") {
				continue
			}
			other := false
			for _, form := range strings.Split(m[2], "|") {
				class, _, ok := strings.Cut(form, ":")
				if !ok || !classes[class] {
					return "bad plural form " + form
				}
				other = other || class == "other"
			}
			if !other {
				return "no form for other in " + m[0]
			}
		}
		if rest := holes.ReplaceAllString(s, ""); strings.ContainsAny(rest, "{}") {
			return "stray brace"
		}
		return ""
	}
	for key, text := range en {
		if why := plurals(text); why != "" {
			t.Errorf("en: %s: %s", key, why)
		}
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
			case plurals(got) != "":
				t.Errorf("%s: %s: %s", l.Code, key, plurals(got))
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

// TestToldMessages: the err_ texts are messages written in the code, which
// the page recognises by their words. One reworded in only one of the two
// places would quietly stay in English.
func TestToldMessages(t *testing.T) {
	data, err := fs.ReadFile(staticFiles, "static/lang/en.json")
	if err != nil {
		t.Fatal(err)
	}
	en := map[string]string{}
	if err := json.Unmarshal(data, &en); err != nil {
		t.Fatal(err)
	}
	var code strings.Builder
	for _, dir := range []string{"../../internal", "../../desktop/client"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, err := os.ReadFile(path)
			code.Write(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	source := strings.ReplaceAll(code.String(), `\"`, `"`)
	hole := regexp.MustCompile(`"?\{\d\}"?`)
	for key, text := range en {
		if !strings.HasPrefix(key, "err_") {
			continue
		}
		for _, piece := range hole.Split(text, -1) {
			if piece = strings.TrimSpace(piece); len(piece) > 3 && !strings.Contains(source, piece) {
				t.Errorf("%s: the code no longer says %q", key, piece)
			}
		}
	}
}
