package client

import (
	"errors"
	"strings"

	"kmule/internal/ed2k"
)

// Link is an ed2k link that came from outside, waiting for the user's yes.
type Link struct {
	Link string `json:"link"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

const (
	maxLink  = 16 << 10
	maxLinks = 500
)

// ParseLink checks a link handed over by another program. Only file links
// are taken: a page must not be able to add servers.
func ParseLink(s string) (Link, error) {
	s = strings.TrimSpace(s)
	if len(s) > maxLink {
		return Link{}, errors.New("the link is too long")
	}
	// Browsers write the bars as %7C, and some add a third slash.
	if low := strings.ToLower(s); strings.HasPrefix(low, "ed2k:") {
		rest := strings.TrimLeft(s[len("ed2k:"):], "/")
		if strings.HasPrefix(strings.ToLower(rest), "%7c") {
			rest = strings.NewReplacer("%7C", "|", "%7c", "|").Replace(rest)
		}
		s = "ed2k://" + rest
	}
	s = strings.Join(strings.Fields(s), "%20") // the server splits a list of links at spaces
	l, err := ed2k.ParseLink(s)
	if err != nil {
		return Link{}, err
	}
	return Link{Link: s, Name: l.Name, Size: l.Size}, nil
}

// LinkFromArgs finds the link in a command line. The system starts the
// client as "kmule-desktop --link LINK": whatever follows --link is the
// link and nothing else, so a crafted one cannot pass other options.
func LinkFromArgs(args []string) (link string, rest []string) {
	for i, a := range args {
		if a == "--link" {
			return strings.Join(args[i+1:], " "), args[:i]
		}
		if strings.HasPrefix(strings.ToLower(a), "ed2k:") {
			return a, args[:i]
		}
	}
	return "", args
}
