//go:build windows

package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// On a desktop the web interface answers this computer only, unless -listen
// says otherwise.
const defaultListen = "127.0.0.1:4711"

// defaultData is a folder beside the program, so a trial leaves nothing
// elsewhere on the disk.
func defaultData() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "data")
	}
	return "data"
}

// openInterface shows the web interface in the default browser.
// KMULE_NO_BROWSER=1 keeps it from doing so.
func openInterface(listen string) {
	if os.Getenv("KMULE_NO_BROWSER") != "" {
		return
	}
	if url := interfaceURL(listen); url != "" {
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}

func interfaceURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// startFailed keeps the console open after an error, since a window opened
// by a double click would close before anyone could read it. When the
// reason is a KMule that is running already, it says so and shows that one.
func startFailed(listen string) {
	url := interfaceURL(listen)
	running := false
	if url != "" {
		c := http.Client{Timeout: 2 * time.Second}
		if r, err := c.Get(url); err == nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			r.Body.Close()
			running = strings.Contains(string(b), "KMule")
		}
	}
	fmt.Println()
	if running {
		fmt.Println("KMule is already running on this computer: this second start changes nothing.")
		fmt.Println("Its interface is at", url)
		fmt.Println()
		fmt.Println("KMule e' gia' in funzione su questo computer: questo secondo avvio non cambia nulla.")
		fmt.Println("La sua interfaccia e' su", url)
		openInterface(listen)
	} else {
		fmt.Println("KMule could not start. If another program uses the port, close it or change the port in data\\engine.json.")
		fmt.Println("KMule non e' partito. Se un altro programma usa la porta, chiudilo o cambia la porta in data\\engine.json.")
	}
	fmt.Println()
	fmt.Print("Press Enter to close this window / Premi Invio per chiudere questa finestra ")
	bufio.NewReader(os.Stdin).ReadString('\n')
}
