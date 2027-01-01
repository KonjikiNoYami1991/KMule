// kmule-loadtest serves the web interface over an engine filled with
// made-up downloads, without touching the network. It is the tool behind the
// interface's performance figures:
//
//	go run ./cmd/kmule-loadtest -downloads 5000 -sources 60
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"kmule/internal/engine"
	"kmule/internal/web"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:4799", "address of the web interface")
	n := flag.Int("downloads", 5000, "number of made-up downloads")
	m := flag.Int("sources", 60, "sources per download")
	flag.Parse()
	dir, err := os.MkdirTemp("", "kmule-loadtest")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	eng, err := engine.Open(dir)
	if err != nil {
		log.Fatal(err)
	}
	ui, err := web.New(eng, dir)
	if err != nil {
		log.Fatal(err)
	}
	eng.SyntheticLoad(*n, *m)
	go func() {
		for range time.Tick(time.Second) {
			eng.SyntheticTick()
		}
	}()
	fmt.Printf("%d downloads with %d sources each on http://%s  setup code: %s\n", *n, *m, *listen, ui.SetupCode())
	l, err := ui.Listen(*listen, ui.Handler())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(<-l.Err())
}
