package client

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"sync"

	"kmule/internal/web"
)

// texts gives the tray and the notifications the same texts, in the same
// language, as the page.
type texts struct {
	mu    sync.Mutex
	langs map[string]map[string]string
}

var codeForm = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z]{2,4})?$`)

func (t *texts) lang(code string) map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if m, ok := t.langs[code]; ok {
		return m
	}
	m := map[string]string{}
	if codeForm.MatchString(code) {
		if b, err := fs.ReadFile(web.Static(), "lang/"+code+".json"); err == nil {
			json.Unmarshal(b, &m)
		}
	}
	if t.langs == nil {
		t.langs = map[string]map[string]string{}
	}
	t.langs[code] = m
	return m
}

// Text returns a text in the language of the page, or in English. {0}, {1}…
// are replaced in order.
func (a *App) Text(key string, args ...any) string {
	code := a.conf.get().Language
	if code == "" {
		code = strings.Split(strings.Split(os.Getenv("LANG"), ".")[0], "_")[0]
	}
	s := a.texts.lang(code)[key]
	if s == "" {
		s = a.texts.lang("en")[key]
	}
	for i, v := range args {
		s = strings.ReplaceAll(s, fmt.Sprintf("{%d}", i), fmt.Sprint(v))
	}
	return s
}
