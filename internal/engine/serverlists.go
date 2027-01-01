package engine

import (
	"slices"
	"strings"
)

// ServerListSource is a server list (server.met) that KMule knows where
// to fetch, so that a new installation has servers without the user
// hunting for addresses.
type ServerListSource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Curated bool   `json:"curated"` // its maintainers check the servers before listing them
	Default bool   `json:"default"` // used unless the user chooses otherwise
}

// ServerListSources is the built-in catalogue. A list is in it only if it
// is served as a plain server.met over HTTPS today and is named as a
// source by documentation independent of its maintainer. Only the list
// that is curated, and that aMule ships as its default, is on by default:
// a server sees every search and every shared file name of its users, so
// a wider list is the user's choice. KMule never adds servers that other
// servers or clients tell it about, which is how fake servers spread.
var ServerListSources = []ServerListSource{
	{ID: "emule-security", Name: "eMule Security", URL: "https://upd.emule-security.org/server.met", Curated: true, Default: true},
	{ID: "shortypower", Name: "shortypower.org", URL: "https://shortypower.org/server.met"},
}

func defaultServerLists() []string {
	var ids []string
	for _, s := range ServerListSources {
		if s.Default {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// serverListURLs returns the addresses to fetch: the chosen built-in lists
// and the user's own.
func serverListURLs(set *Settings) (urls []string) {
	for _, s := range ServerListSources {
		if slices.Contains(set.ServerLists, s.ID) {
			urls = append(urls, s.URL)
		}
	}
	// The user's own lists: any number of addresses.
	for _, u := range strings.Fields(set.ServerMetURL) {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	return urls
}

// migrateServerLists moves a setting from before the catalogue: the old
// default address becomes the built-in list of the same address.
func migrateServerLists(set *Settings) {
	if set.ServerLists != nil {
		return
	}
	set.ServerLists = []string{}
	for _, s := range ServerListSources {
		if set.ServerMetURL == s.URL {
			set.ServerLists, set.ServerMetURL = []string{s.ID}, ""
		}
	}
}
