package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"kmule/internal/vpn"
)

// VPNView is the VPN page: the user's choices and the helper's report.
type VPNView struct {
	vpn.Settings
	Status      vpn.Status `json:"status"`
	Supported   bool       `json:"supported"` // false: this system has no tunnels and no kill switch
	HelperAlive bool       `json:"helper_alive"`
	Allowed     bool       `json:"allowed"` // KMule may use the network right now
}

// VPN returns settings and state. Passwords never leave the server.
func (e *Engine) VPN() VPNView {
	st := e.vpn.Status()
	return VPNView{Settings: e.vpn.Load(), Status: st, Supported: vpn.Supported, HelperAlive: st.Fresh(), Allowed: e.online()}
}

func (e *Engine) VPNStore() *vpn.Store { return e.vpn }

// online is the gate in front of every connection KMule makes or accepts:
// with the VPN enabled, nothing moves unless the helper reported, a moment
// ago, that a tunnel is up. This holds even where the firewall rule is
// missing, for example when the helper is not running.
func (e *Engine) online() bool { return e.netOK.Load() }

// vpnLoop follows the helper's report. When the tunnel changes, the old
// connections belong to another public address: they are closed and the
// server connection starts again.
func (e *Engine) vpnLoop() {
	lastGen, first := -1, true
	for {
		set, st := e.vpn.Load(), e.vpn.Status()
		// Without the kill switch KMule goes on over the plain connection
		// while no tunnel is up: the user's choice.
		ok := !set.Enabled || set.NoKillSwitch || (st.Fresh() && st.State == "up")
		was := e.netOK.Swap(ok)
		var dns []string
		if set.Enabled && ok && st.Fresh() && st.State == "up" {
			dns = st.DNS
		}
		e.mu.Lock()
		e.vpnOn, e.vpnDNS = set.Enabled, dns
		e.mu.Unlock()
		changed := set.Enabled && ok && st.Generation != lastGen && lastGen != -1
		switch {
		case first:
			if set.Enabled && !ok {
				e.Logf("VPN is enabled and no tunnel is up yet: KMule stays off the network until one is")
			}
		case was && !ok:
			e.Logf("VPN: the tunnel is down, all connections closed until one is up again")
			e.dropConnections()
		case !was && ok && set.Enabled:
			e.Logf("VPN: tunnel up, back on the network")
			e.dropConnections()
		case changed:
			e.Logf("VPN: the tunnel changed, reconnecting")
			e.dropConnections()
		}
		if set.Enabled && ok {
			lastGen = st.Generation
		}
		first = false
		select {
		case <-e.stop:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

// dropConnections closes every peer connection and the server connection.
func (e *Engine) dropConnections() {
	e.mu.Lock()
	peers := make([]*peer, 0, len(e.peers))
	for p := range e.peers {
		peers = append(peers, p)
	}
	e.mu.Unlock()
	for _, p := range peers {
		p.close()
	}
	e.Reconnect()
}

// dnsServer is the resolver KMule should use: the one chosen in the
// settings, else the one the VPN gave, else (inside a tunnel that gave
// none) a public one reached through the tunnel. Empty means the system's.
func (e *Engine) dnsServer() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.set.DNSServer != "":
		return e.set.DNSServer
	case e.vpnOn && len(e.vpnDNS) > 0:
		return e.vpnDNS[0]
	case e.vpnOn:
		return "9.9.9.9"
	}
	return ""
}

func (e *Engine) resolver() *net.Resolver {
	server := e.dnsServer()
	if server == "" {
		return net.DefaultResolver
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		return d.DialContext(ctx, network, net.JoinHostPort(server, "53"))
	}}
}

// dial opens a TCP connection, resolving names with KMule's resolver.
func (e *Engine) dial(addr string, timeout time.Duration) (net.Conn, error) {
	if !e.online() {
		return nil, errors.New("off the network: the VPN tunnel is not up")
	}
	d := net.Dialer{Timeout: timeout, Resolver: e.resolver()}
	return d.Dial("tcp", addr)
}

// fetch downloads a small file over HTTPS (server list, Kad nodes, IP filter).
func (e *Engine) fetch(url string, limit int64) ([]byte, error) {
	if !e.online() {
		return nil, errors.New("off the network: the VPN tunnel is not up")
	}
	d := &net.Dialer{Timeout: 15 * time.Second, Resolver: e.resolver()}
	client := http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: d.DialContext,
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second, DisableKeepAlives: true}}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP status %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// DNSTest is the answer of the resolver test in the settings.
type DNSTest struct {
	Server    string   `json:"server"` // "" = the system's resolver
	Addresses []string `json:"addresses"`
	Millis    int64    `json:"millis"`
	Blocked   bool     `json:"blocked"` // answered with no address or with a null one, as filtering resolvers do
	Error     string   `json:"error"`
}

// ResolveTest looks a name up with the resolver KMule uses.
func (e *Engine) ResolveTest(name string) DNSTest {
	out := DNSTest{Server: e.dnsServer(), Addresses: []string{}}
	if !e.online() {
		out.Error = "off the network: the VPN tunnel is not up"
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	start := time.Now()
	ips, err := e.resolver().LookupIPAddr(ctx, name)
	out.Millis = time.Since(start).Milliseconds()
	null := len(ips) > 0
	for _, ip := range ips {
		out.Addresses = append(out.Addresses, ip.IP.String())
		if !ip.IP.IsUnspecified() {
			null = false
		}
	}
	var dnsErr *net.DNSError
	switch {
	case err != nil && errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		out.Blocked = true // a filter, or a name that does not exist: the page says both
	case err != nil:
		out.Error = err.Error()
	case null:
		out.Blocked = true
	}
	return out
}

// VPNBrief is the VPN line of the status bar.
type VPNBrief struct {
	Enabled bool   `json:"enabled"`
	State   string `json:"state"` // off, up, connecting, waiting, unavailable, no_helper
	Name    string `json:"name"`  // the profile in use
	Problem string `json:"problem"`
}

func (e *Engine) vpnBrief() VPNBrief {
	set := e.vpn.Load()
	if !set.Enabled {
		return VPNBrief{State: "off"}
	}
	st := e.vpn.Status()
	out := VPNBrief{Enabled: true, State: st.State, Problem: st.Problem}
	if !st.Fresh() {
		out.State, out.Problem = "no_helper", ""
	}
	for _, p := range set.Profiles {
		if p.ID == st.Active {
			out.Name = p.Name
		}
	}
	return out
}
