// KMule is an eD2K client for servers with a web interface.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"kmule/internal/engine"
	"kmule/internal/web"
)

func main() {
	data := flag.String("data", "/var/lib/kmule", "folder for settings and state")
	listen := flag.String("listen", ":4711", "address of the web interface")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("KMule", engine.Version)
		return
	}
	if err := run(*data, *listen); err != nil {
		fmt.Fprintln(os.Stderr, "kmule:", err)
		os.Exit(1)
	}
}

func run(data, listen string) error {
	eng, err := engine.Open(data)
	if err != nil {
		return err
	}
	ui, err := web.New(eng, data)
	if err != nil {
		return err
	}
	if err := eng.Start(); err != nil {
		return err
	}
	srv := &http.Server{Addr: listen, Handler: ui.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	eng.Logf("web interface on %s", listen)
	if code := ui.SetupCode(); code != "" {
		eng.Logf("first start: open the web interface and enter the setup code %s", code)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errc:
		eng.Stop()
		return err
	case <-sig:
	}
	eng.Logf("stopping")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	eng.Stop()
	return nil
}
