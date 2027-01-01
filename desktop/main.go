// The desktop client of KMule: KMule in its own window. It runs KMule on
// this computer, or connects to one on a server, or both.
package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kmule/desktop/client"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed build/icon.png
var icon []byte

//go:embed build/tray.png
var trayIcon []byte

const appID = "io.kmule.desktop"

func main() {
	link, args := client.LinkFromArgs(os.Args[1:])
	// The toolkit looks at a lone argument itself; ours have been read.
	os.Args = os.Args[:1]
	dataArg := ""
	for i, a := range args {
		if a == "--data" && i+1 < len(args) {
			dataArg = args[i+1]
		}
	}
	dir, portable, err := client.DataDir()
	if dataArg != "" {
		dir, portable, err = dataArg, true, nil
	}
	if err == nil {
		dir, err = filepath.Abs(dir)
	}
	if err != nil {
		fatal(err)
	}
	d := &desk{notes: notifications.New()}
	core, err := client.New(dir, portable, d, keys{dir})
	if err != nil {
		fatal(err)
	}
	d.core = core
	d.checkSystem()

	app := application.New(application.Options{
		Name: "KMule", Description: "eDonkey and Kad client", Icon: icon,
		Assets:   application.AssetOptions{Handler: core.Handler(), DisableLogging: true},
		Services: []application.Service{application.NewService(&quietNotes{d.notes})},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:       appID + instanceSuffix(dataArg, dir),
			AdditionalData: map[string]string{"link": link},
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if l := data.AdditionalData["link"]; l != "" {
					core.OfferLinks(l)
				} else {
					d.Show()
				}
			},
		},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		Windows:    application.WindowsOptions{DisableQuitOnLastWindowClosed: true, WebviewUserDataPath: filepath.Join(dir, "webview")},
		Linux:      application.LinuxOptions{DisableQuitOnLastWindowClosed: true, ProgramName: "kmule-desktop", ApplicationID: appID},
		OnShutdown: func() { d.stop() },
		ErrorHandler: func(err error) {
			fmt.Fprintln(os.Stderr, "kmule:", err)
		},
	})
	d.app = app
	c := core.Config()
	quiet := slices.Contains(args, "--hidden") && link == "" && d.HasTray()
	d.openWindow(c, quiet)
	d.openTray()
	if runtime.GOOS == "darwin" {
		app.Menu.SetApplicationMenu(application.DefaultApplicationMenu()) // without it Cmd+C and Cmd+V do nothing
		app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
			core.OfferLinks(e.Context().URL())
		})
		app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { d.Show() })
	}
	d.notes.OnNotificationResponse(func(notifications.NotificationResult) { d.Show() })
	ctx, cancel := context.WithCancel(context.Background())
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		core.Run(ctx)
		go d.trayLoop(ctx)
		if link != "" {
			core.OfferLinks(link)
		}
	})
	err = app.Run()
	cancel()
	d.stop()
	if err != nil {
		fatal(err)
	}
}

// instanceSuffix lets a client started on another data folder run beside
// the usual one; the same folder always gives the same instance.
func instanceSuffix(dataArg, dir string) string {
	if dataArg == "" {
		return ""
	}
	var h uint32 = 2166136261
	for _, b := range []byte(dir) {
		h = (h ^ uint32(b)) * 16777619
	}
	return fmt.Sprintf(".d%08x", h)
}

// desk is the system as the client uses it.
type desk struct {
	core  *client.App
	app   *application.App
	win   *application.WebviewWindow
	tray  *application.SystemTray
	menu  *application.Menu
	notes *notifications.NotificationService

	stopOnce sync.Once
	quitting atomic.Bool
	lines    []string
	lang     string
}

const minW, minH = 760, 480

func (d *desk) openWindow(c client.Config, hidden bool) {
	o := application.WebviewWindowOptions{Name: "main", Title: d.core.Title(), URL: "/", Width: 1280, Height: 820, MinWidth: minW, MinHeight: minH,
		BackgroundColour: application.NewRGB(8, 10, 13), Hidden: hidden, ZoomControlEnabled: true,
		Linux: application.LinuxWindow{Icon: icon}}
	if c.WinPlaced && c.WinW >= minW && c.WinH >= minH {
		o.Width, o.Height = c.WinW, c.WinH
	}
	switch c.Theme { // the title bar goes with the page
	case "system":
	case "light":
		o.Windows.Theme, o.Mac.Appearance = application.Light, application.NSAppearanceNameAqua
	default:
		o.Windows.Theme, o.Mac.Appearance = application.Dark, application.NSAppearanceNameDarkAqua
	}
	if c.WinMax {
		o.StartState = application.WindowStateMaximised
	}
	d.win = d.app.Window.NewWithOptions(o)
	d.win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		d.remember()
		if d.quitting.Load() {
			return
		}
		c := d.core.Config()
		if !c.KeepOpen {
			e.Cancel()
			go d.Quit()
			return
		}
		e.Cancel()
		if !d.HasTray() { // nothing to click to bring it back: keep it in the task list
			d.win.Minimise()
			return
		}
		d.win.Hide()
		if !c.TrayTold {
			d.core.UpdateConfig(func(c *client.Config) { c.TrayTold = true })
			d.Notify(d.core.Text("desk_still"), d.core.Text("desk_still_text"))
		}
	})
}

// remember notes the size of the window for the next start.
func (d *desk) remember() {
	if d.win == nil || !d.win.IsVisible() || d.win.IsMinimised() {
		return
	}
	max := d.win.IsMaximised()
	w, h := d.win.Size()
	d.core.UpdateConfig(func(c *client.Config) {
		c.WinMax = max
		if !max && w >= minW && h >= minH {
			c.WinPlaced, c.WinW, c.WinH = true, w, h
		}
	})
}

func (d *desk) openTray() {
	d.tray = d.app.SystemTray.New()
	d.tray.SetIcon(trayIcon)
	d.tray.SetTooltip("KMule")
	d.fillMenu(nil)
	if runtime.GOOS != "darwin" { // there a click opens the menu, as users expect
		d.tray.OnClick(func() { d.Show() })
		d.tray.OnRightClick(func() { d.tray.OpenMenu() })
	}
}

func (d *desk) fillMenu(lines []string) {
	m := d.app.NewMenu()
	m.Add(d.core.Text("desk_open")).OnClick(func(*application.Context) { d.Show() })
	m.AddSeparator()
	for _, l := range lines {
		m.Add(l).SetEnabled(false)
	}
	if len(lines) > 0 {
		m.AddSeparator()
	}
	m.Add(d.core.Text("desk_quit")).OnClick(func(*application.Context) { d.Quit() })
	d.menu = m
	d.tray.SetMenu(m)
}

// trayLoop keeps the speeds beside the icon current. The menu is built
// again only when it says something else.
func (d *desk) trayLoop(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		lines, lang := d.core.TrayLines(), d.core.Config().Language
		if !slices.Equal(lines, d.lines) || lang != d.lang {
			d.lines, d.lang = lines, lang
			tip := "KMule"
			for _, l := range lines {
				tip += "\n" + l
			}
			if r := []rune(tip); len(r) > 120 { // Windows takes 127 characters
				tip = string(r[:120])
			}
			d.tray.SetTooltip(tip)
			d.fillMenu(lines)
		}
		select {
		case <-ctx.Done():
			return
		case <-d.core.TrayChanged():
		case <-tick.C:
		}
	}
}

func (d *desk) Show() {
	if d.win == nil {
		return
	}
	d.win.Show()
	if d.win.IsMinimised() {
		d.win.UnMinimise()
	}
	d.win.Focus()
}

func (d *desk) Quit() {
	d.remember()
	d.quitting.Store(true)
	d.win.Hide() // writing the state down can take a moment
	d.stop()
	d.app.Quit()
}

// stop ends the local KMule once, however the program ends.
func (d *desk) stop() { d.stopOnce.Do(d.core.Stop) }

func (d *desk) SetTitle(t string) {
	if d.win != nil {
		d.win.SetTitle(t)
	}
}

func (d *desk) Notify(title, body string) {
	go func() {
		if err := d.notes.SendNotification(notifications.NotificationOptions{ID: fmt.Sprint(time.Now().UnixNano()), Title: title, Body: body}); err != nil {
			fmt.Fprintln(os.Stderr, "kmule: notification:", err)
		}
	}()
}

func (d *desk) PickFolder(title, start string) (string, error) {
	dlg := d.app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).SetTitle(title).AttachToWindow(d.win)
	if st, err := os.Stat(start); err == nil && st.IsDir() {
		dlg.SetDirectory(start)
	}
	path, err := dlg.PromptForSingleSelection()
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "cancel") { // on Windows the toolkit calls it an error
		return "", nil
	}
	return path, err
}

func (d *desk) Reveal(path string) error { return d.app.Env.OpenFileManager(path, true) }

func (d *desk) Autostart(on bool) error {
	if on {
		return d.app.Autostart.EnableWithOptions(application.AutostartOptions{Arguments: []string{"--hidden"}})
	}
	return d.app.Autostart.Disable()
}

func (d *desk) AutostartOn() bool {
	on, err := d.app.Autostart.IsEnabled()
	return err == nil && on
}

// quietNotes lets the client run where notifications cannot start.
type quietNotes struct {
	ns *notifications.NotificationService
}

func (q *quietNotes) ServiceName() string { return "notifications" }

func (q *quietNotes) ServiceStartup(ctx context.Context, o application.ServiceOptions) error {
	if err := q.ns.ServiceStartup(ctx, o); err != nil {
		fmt.Fprintln(os.Stderr, "kmule: no notifications:", err)
	}
	return nil
}

func (q *quietNotes) ServiceShutdown() error { q.ns.ServiceShutdown(); return nil }
