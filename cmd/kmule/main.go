// KMule is an eD2K client for servers with a web interface.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"kmule/internal/engine"
	"kmule/internal/vpn"
	"kmule/internal/web"
)

func main() {
	data := flag.String("data", defaultData(), "folder for settings and state")
	listen := flag.String("listen", defaultListen, "address of the web interface")
	showVersion := flag.Bool("version", false, "print the version and exit")
	vpnHelper := flag.Bool("vpn-helper", false, "run the privileged VPN helper instead of KMule (as root)")
	vpnUser := flag.String("user", "kmule", "with -vpn-helper: the user KMule runs as")
	flag.Parse()
	if *showVersion {
		fmt.Println("KMule", engine.Version)
		return
	}
	if *vpnHelper {
		if err := runVPNHelper(*data, *listen, *vpnUser); err != nil {
			fmt.Fprintln(os.Stderr, "kmule vpn helper:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*data, *listen); err != nil {
		fmt.Fprintln(os.Stderr, "kmule:", err)
		startFailed(*listen)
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
	openInterface(listen)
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

// runVPNHelper is the root side of the VPN support: it starts OpenVPN, sets
// the kill switch for KMule's user and reports the state to KMule.
func runVPNHelper(data, listen, userName string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("the VPN helper must run as root")
	}
	uid, err := strconv.Atoi(userName)
	if err != nil {
		u, err := user.Lookup(userName)
		if err != nil {
			return err
		}
		uid, _ = strconv.Atoi(u.Uid)
	}
	_, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	port, _ := strconv.Atoi(portText)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logf := func(format string, args ...any) {
		fmt.Printf(time.Now().Format("2006-01-02 15:04:05 ")+format+"\n", args...)
	}
	logf("VPN helper started for user %d", uid)
	return vpn.RunHelper(ctx, vpn.HelperConfig{DataDir: data, UID: uid, WebPort: port, Logf: logf,
		ProbeEvery: envSeconds("KMULE_VPN_PROBE_SECONDS"), HealthEvery: envSeconds("KMULE_VPN_HEALTH_SECONDS")})
}

// envSeconds reads a test override; 0 keeps the default.
func envSeconds(name string) time.Duration {
	n, _ := strconv.Atoi(os.Getenv(name))
	return time.Duration(n) * time.Second
}
