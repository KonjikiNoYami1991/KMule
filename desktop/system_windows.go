package main

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const ed2kKey = `Software\Classes\ed2k`

func (d *desk) HasTray() bool { return true }

// Open starts the program Windows has for a file or folder. The path goes
// to the shell as it is, with no command line around it.
func (d *desk) Open(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("open")
	return windows.ShellExecute(0, verb, p, nil, nil, windows.SW_SHOWNORMAL)
}

func ed2kCommand() string {
	exe, _ := os.Executable()
	return `"` + exe + `" --link "%1"`
}

func (d *desk) Ed2k() (supported, ours bool) {
	return true, strings.EqualFold(readEd2k(), ed2kCommand())
}

func readEd2k() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, ed2kKey+`\shell\open\command`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue("")
	return s
}

// SetEd2k makes this program open ed2k links, for this user only, or gives
// them back to the program that had them.
func (d *desk) SetEd2k(on bool, previous string) (string, error) {
	now := readEd2k()
	if !on {
		if !strings.EqualFold(now, ed2kCommand()) {
			return previous, nil // another program has them: nothing of ours to undo
		}
		if previous != "" {
			return "", writeEd2k(previous)
		}
		for _, k := range []string{`\shell\open\command`, `\shell\open`, `\shell`, `\DefaultIcon`, ``} {
			if err := registry.DeleteKey(registry.CURRENT_USER, ed2kKey+k); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return "", err
			}
		}
		return "", nil
	}
	if strings.EqualFold(now, ed2kCommand()) {
		return previous, nil
	}
	return now, writeEd2k(ed2kCommand())
}

func writeEd2k(command string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, ed2kKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := errors.Join(k.SetStringValue("", "URL:ed2k Protocol"), k.SetStringValue("URL Protocol", "")); err != nil {
		return err
	}
	c, _, err := registry.CreateKey(registry.CURRENT_USER, ed2kKey+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.SetStringValue("", command)
}

// edgeView is Microsoft's id of the WebView2 runtime that draws the window.
const edgeView = `Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`

const edgeViewPage = "https://developer.microsoft.com/microsoft-edge/webview2/"

// checkSystem says what is missing, and where it is, instead of letting
// the program end with no window and no word.
func (d *desk) checkSystem() {
	if os.Getenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER") != "" {
		return
	}
	for _, at := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\` + edgeView},
		{registry.LOCAL_MACHINE, `SOFTWARE\` + edgeView},
		{registry.CURRENT_USER, `Software\` + edgeView},
	} {
		k, err := registry.OpenKey(at.root, at.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("pv")
		k.Close()
		if err == nil && v != "" && v != "0.0.0.0" {
			return
		}
	}
	d.Open(edgeViewPage)
	fatal(errors.New(d.core.Text("desk_no_webview") + "\n" + edgeViewPage))
}

// fatal shows an error that leaves no window to show it in.
func fatal(err error) {
	t, _ := windows.UTF16PtrFromString("KMule")
	m, _ := windows.UTF16PtrFromString(err.Error())
	windows.MessageBox(0, m, t, windows.MB_ICONERROR)
	os.Exit(1)
}
