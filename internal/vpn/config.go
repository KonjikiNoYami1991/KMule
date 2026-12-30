// Package vpn runs KMule behind OpenVPN tunnels made from exported .ovpn
// files: several profiles in order of preference, failover when one stops
// working, a controlled return to the preferred one, and a kill switch that
// keeps KMule's traffic off the plain network.
//
// The package has two sides. The store (this file and store.go) is used by
// KMule itself, which runs without privileges: it checks imported files and
// keeps profiles and settings. The helper (helper_linux.go) runs as root,
// starts OpenVPN, sets the firewall rule and reports the state in a file.
package vpn

import (
	"bufio"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Remote is one server of a profile.
type Remote struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Proto string `json:"proto"` // udp or tcp
}

// Directives that can run programs, load code, or read and write files
// chosen by the file's author. An imported file with any of them is refused.
var forbidden = map[string]bool{
	"up": true, "down": true, "route-up": true, "route-pre-down": true, "ipchange": true, "tls-verify": true,
	"auth-user-pass-verify": true, "client-connect": true, "client-disconnect": true, "learn-address": true,
	"plugin": true, "management": true, "management-client": true, "management-external-key": true,
	"iproute": true, "config": true, "cd": true, "chroot": true, "writepid": true, "log": true, "log-append": true,
	"status": true, "tmp-dir": true, "up-restart": true, "down-pre": true, "tls-export-cert": true,
	"client-config-dir": true, "ifconfig-pool-persist": true, "replay-persist": true, "engine": true, "pkcs11-providers": true,
	"http-proxy-user-pass": true, "askpass": true, "tls-crypt-v2-verify": true, "x509-track": true, "setenv-safe": true,
}

// Directives that are kept as they are.
var allowed = map[string]bool{
	"client": true, "pull": true, "tls-client": true, "dev-type": true, "resolv-retry": true, "remote-random": true,
	"remote-cert-tls": true, "ns-cert-type": true, "verify-x509-name": true, "cipher": true, "data-ciphers": true,
	"data-ciphers-fallback": true, "ncp-ciphers": true, "auth": true, "tls-version-min": true, "tls-version-max": true,
	"tls-cipher": true, "tls-ciphersuites": true, "tls-groups": true, "key-direction": true, "comp-lzo": true, "compress": true,
	"allow-compression": true, "tun-mtu": true, "tun-mtu-extra": true, "mssfix": true, "fragment": true, "reneg-sec": true,
	"reneg-bytes": true, "fast-io": true, "explicit-exit-notify": true, "sndbuf": true, "rcvbuf": true, "float": true,
	"hand-window": true, "tran-window": true, "tls-timeout": true, "server-poll-timeout": true, "mute": true,
	"mute-replay-warnings": true, "auth-retry": true, "tls-exit": true, "providers": true, "disable-dco": true,
}

// Directives that KMule sets itself; the file's own are left out silently.
var replaced = map[string]bool{
	"dev": true, "nobind": true, "persist-key": true, "persist-tun": true, "verb": true, "auth-user-pass": true,
	"auth-nocache": true, "script-security": true, "ping": true, "ping-restart": true, "ping-exit": true, "keepalive": true,
	"redirect-gateway": true, "route-delay": true, "connect-retry": true, "connect-retry-max": true, "connect-timeout": true,
	"user": true, "group": true, "daemon": true, "block-outside-dns": true, "route-method": true, "register-dns": true,
	"ping-timer-rem": true, "pull-filter": true, "route-noexec": true, "route-nopull": true, "ifconfig-noexec": true,
	"setenv": true, "inactive": true, "remap-usr1": true, "lport": true, "bind": true,
}

// Blocks that hold keys and certificates inside the file.
var inline = map[string]bool{"ca": true, "cert": true, "key": true, "tls-auth": true, "tls-crypt": true, "tls-crypt-v2": true, "extra-certs": true, "pkcs12": true}

// Clean is an imported file made safe.
type Clean struct {
	Text      string   // the directives that are kept, without remotes
	Remotes   []Remote // the servers, in the file's order
	Dropped   []string // directives KMule does not know and left out
	NeedsAuth bool     // the file asks for a user name and password
}

// Sanitize checks an .ovpn file. It refuses files with directives that run
// programs or touch other files, keeps the ones known to be harmless, and
// reports the ones it leaves out.
func Sanitize(text string) (*Clean, error) {
	if len(text) > 256*1024 {
		return nil, errors.New("the file is too large for an OpenVPN profile")
	}
	out := &Clean{}
	var b strings.Builder
	proto, port := "udp", 1194
	type rawRemote struct {
		host, port, proto string
	}
	var remotes []rawRemote
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 256*1024)
	block := ""
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if block != "" {
			b.WriteString(line + "\n")
			if line == "</"+block+">" {
				block = ""
			} else if strings.HasPrefix(line, "<") {
				return nil, fmt.Errorf("line %d: unexpected %s inside <%s>", n, line, block)
			}
			continue
		}
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "<") {
			name := strings.Trim(line, "<>")
			if !strings.HasSuffix(line, ">") || !inline[name] {
				return nil, fmt.Errorf("line %d: the block %s is not supported", n, line)
			}
			block = name
			b.WriteString(line + "\n")
			continue
		}
		f := strings.Fields(line)
		name := strings.ToLower(strings.TrimPrefix(f[0], "--"))
		switch {
		case forbidden[name]:
			return nil, fmt.Errorf("line %d: \"%s\" can run programs or touch files on this machine; KMule does not import profiles that use it", n, name)
		case inline[name]:
			return nil, fmt.Errorf("line %d: \"%s\" points to a separate file; export a profile with the keys and certificates inside it", n, name)
		case name == "proto" && len(f) > 1:
			proto = f[1]
		case (name == "port" || name == "rport") && len(f) > 1:
			if v, err := strconv.Atoi(f[1]); err == nil {
				port = v
			}
		case name == "remote" && len(f) > 1:
			r := rawRemote{host: f[1]}
			if len(f) > 2 {
				r.port = f[2]
			}
			if len(f) > 3 {
				r.proto = f[3]
			}
			remotes = append(remotes, r)
		case name == "auth-user-pass":
			out.NeedsAuth = true
		case replaced[name]:
		case allowed[name]:
			if strings.ContainsAny(line, "\"'`\\$") && name != "verify-x509-name" {
				return nil, fmt.Errorf("line %d: unexpected characters in \"%s\"", n, name)
			}
			b.WriteString(line + "\n")
		default:
			out.Dropped = append(out.Dropped, name)
		}
	}
	if block != "" {
		return nil, fmt.Errorf("the block <%s> is not closed", block)
	}
	for _, r := range remotes {
		rem := Remote{Host: r.host, Port: port, Proto: proto}
		if r.port != "" {
			v, err := strconv.Atoi(r.port)
			if err != nil {
				return nil, fmt.Errorf("remote %s: bad port %q", r.host, r.port)
			}
			rem.Port = v
		}
		if r.proto != "" {
			rem.Proto = r.proto
		}
		switch {
		case strings.HasPrefix(rem.Proto, "udp"):
			rem.Proto = "udp"
		case strings.HasPrefix(rem.Proto, "tcp"):
			rem.Proto = "tcp"
		default:
			return nil, fmt.Errorf("remote %s: unknown protocol %q", r.host, rem.Proto)
		}
		if rem.Port < 1 || rem.Port > 65535 || !validHost(rem.Host) {
			return nil, fmt.Errorf("remote %q is not a valid server address", r.host)
		}
		out.Remotes = append(out.Remotes, rem)
	}
	if len(out.Remotes) == 0 {
		return nil, errors.New("the file names no server (no \"remote\" line): is it an OpenVPN client profile?")
	}
	if len(out.Remotes) > 64 {
		out.Remotes = out.Remotes[:64]
	}
	out.Text = b.String()
	return out, nil
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == ':') {
			return false
		}
	}
	return true
}

// RunConfig is the file OpenVPN is started with: the kept directives, the
// servers, and KMule's own settings. A probe connects without touching the
// routes, to test a profile while traffic stays on another one.
func RunConfig(c *Clean, dev, authFile string, probe bool) string {
	var b strings.Builder
	b.WriteString("# written by KMule; changes are overwritten\nclient\n")
	b.WriteString(c.Text)
	for _, r := range c.Remotes {
		proto := r.Proto
		if proto == "tcp" {
			proto = "tcp-client"
		}
		fmt.Fprintf(&b, "remote %s %d %s\n", r.Host, r.Port, proto)
	}
	fmt.Fprintf(&b, "dev %s\ndev-type tun\nnobind\npersist-key\nverb 3\nscript-security 1\nauth-nocache\n", dev)
	if authFile != "" {
		fmt.Fprintf(&b, "auth-user-pass %s\nauth-retry none\n", authFile)
	}
	// A dead tunnel must end the process, so that the helper can move on.
	b.WriteString("connect-retry 2 5\nconnect-retry-max 2\nconnect-timeout 15\nresolv-retry 15\n")
	b.WriteString("pull-filter ignore \"ping-restart\"\nping 10\nping-exit 60\n")
	b.WriteString("pull-filter ignore \"ifconfig-ipv6\"\npull-filter ignore \"route-ipv6\"\npull-filter ignore \"block-outside-dns\"\n")
	if probe {
		b.WriteString("route-noexec\n")
	} else {
		b.WriteString("redirect-gateway def1\n")
	}
	return b.String()
}
