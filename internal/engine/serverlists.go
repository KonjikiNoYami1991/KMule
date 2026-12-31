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

// serverSnapshot is the eMule Security list as it was on 2026-12-31. It is
// used only while no chosen list can be fetched, so that the first start
// works even then.
var serverSnapshot = []string{
	"176.123.5.89:4725",
	"176.125.242.230:5555",
	"85.17.116.222:6082",
	"91.208.162.87:4232",
	"176.116.0.51:6555",
	"85.121.5.137:4232",
	"91.208.162.182:4232",
	"77.42.68.79:4232",
	"176.116.0.62:7555",
	"212.95.35.240:4232",
	"91.208.162.55:4235",
	"57.128.161.24:6666",
	"57.131.35.107:4232",
	"146.19.248.158:4325",
	"82.192.72.186:4661",
	"54.37.74.32:4661",
	"143.246.192.192:4232",
	"37.15.63.130:4232",
	"85.137.248.210:56612",
	"185.213.22.235:4661",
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
// and the user's own, and whether the curated default is among them.
func serverListURLs(set *Settings) (urls []string, curated bool) {
	for _, s := range ServerListSources {
		if slices.Contains(set.ServerLists, s.ID) {
			urls = append(urls, s.URL)
			curated = curated || s.Default
		}
	}
	// The user's own lists: any number of addresses.
	for _, u := range strings.Fields(set.ServerMetURL) {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	return urls, curated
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
