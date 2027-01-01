package vpn

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Supported says whether this system can run tunnels and a kill switch.
const Supported = true

const (
	mainDev  = "tunkm0"
	probeDev = "tunkm1"
	nftTable = "kmule_vpn"
	probeRT  = "4711" // routing table used only by the probe tunnel
)

// HelperConfig is what the privileged helper needs to know.
type HelperConfig struct {
	DataDir string
	UID     int    // KMule's user: its traffic is held to the tunnel
	WebPort int    // answers of the web interface may leave on the plain network
	RunDir  string // for the files OpenVPN is started with
	Logf    func(format string, args ...any)

	// Shorter times for tests.
	ProbeEvery  time.Duration
	HealthEvery time.Duration
}

// tunnel is one running OpenVPN process.
type tunnel struct {
	id, name, dev string
	cmd           *exec.Cmd
	started       time.Time
	done          chan struct{}

	mu      sync.Mutex
	up      bool
	upSince time.Time
	ip      string
	dns     []string
	problem string
}

var (
	reIfconfig = regexp.MustCompile(`ifconfig (\d+\.\d+\.\d+\.\d+)`)
	reDNS      = regexp.MustCompile(`dhcp-option DNS (\d+\.\d+\.\d+\.\d+)`)
)

func (t *tunnel) state() (up bool, since time.Time, ip string, dns []string, problem string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.up, t.upSince, t.ip, t.dns, t.problem
}

func (t *tunnel) exited() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *tunnel) stop() {
	if t == nil {
		return
	}
	if !t.exited() {
		t.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-t.done:
		case <-time.After(5 * time.Second):
			t.cmd.Process.Kill()
			<-t.done
		}
	}
}

type helper struct {
	cfg   HelperConfig
	store *Store
	st    Status

	cur         *tunnel
	want        string // profile to start next; "" = the preferred one
	nextStart   time.Time
	failsInRow  int
	healthFails int
	healthBusy  bool
	healthAt    time.Time
	healthRes   chan bool

	probeBusy   bool
	probeAt     time.Time
	probeRes    chan bool
	okSince     time.Time // the preferred profile has answered every probe since
	penalty     int       // doubles the wait after a return that did not last
	lastReturn  time.Time
	returnSeen  int64
	killOn      bool
	killRule    string
	lastProblem string
}

// RunHelper is the privileged side: it never returns while ctx lives.
func RunHelper(ctx context.Context, cfg HelperConfig) error {
	store, err := Open(cfg.DataDir)
	if err != nil {
		return err
	}
	// The folder belongs to KMule's user, whoever started first.
	os.Chown(store.Dir(), cfg.UID, -1)
	if cfg.ProbeEvery == 0 {
		cfg.ProbeEvery = 5 * time.Minute
	}
	if cfg.HealthEvery == 0 {
		cfg.HealthEvery = 20 * time.Second
	}
	if cfg.RunDir == "" {
		cfg.RunDir = "/run/kmule-vpn"
	}
	if err := os.MkdirAll(cfg.RunDir, 0o700); err != nil {
		return err
	}
	h := &helper{cfg: cfg, store: store, healthRes: make(chan bool, 1), probeRes: make(chan bool, 1)}
	h.st.Events = []Event{}
	h.returnSeen = store.Load().ReturnNow
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		h.step()
		h.writeStatus()
		select {
		case <-ctx.Done():
			// The tunnel goes, the kill switch stays while the VPN is
			// enabled: a stopped helper must not open the plain network.
			h.cur.stop()
			return nil
		case <-tick.C:
		}
	}
}

func (h *helper) event(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	h.cfg.Logf("%s", text)
	h.st.Events = append(h.st.Events, Event{time.Now(), text})
	if len(h.st.Events) > 60 {
		h.st.Events = h.st.Events[len(h.st.Events)-60:]
	}
}

func (h *helper) writeStatus() {
	h.st.Time = time.Now()
	b, _ := json.Marshal(h.st)
	path := filepath.Join(h.store.Dir(), "status.json")
	if os.WriteFile(path+".tmp", b, 0o644) == nil {
		os.Chown(path+".tmp", h.cfg.UID, -1)
		os.Rename(path+".tmp", path)
	}
}

// lanDNS is the DNS server chosen in KMule's settings when it is on the
// local network: the one address KMule may reach outside the tunnel.
func (h *helper) lanDNS() string {
	var set struct {
		DNS string `json:"dns_server"`
	}
	if b, err := os.ReadFile(filepath.Join(h.cfg.DataDir, "engine.json")); err == nil {
		json.Unmarshal(b, &set)
	}
	if ip := net.ParseIP(set.DNS); ip != nil && ip.To4() != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return ip.String()
	}
	return ""
}

// KillSwitchRules is the firewall rule set: packets of KMule's user leave
// only through the tunnel. Answers of the web interface and, if chosen, a
// DNS server on the local network are the exceptions.
func KillSwitchRules(uid, webPort int, lanDNS string) string {
	dns := ""
	if lanDNS != "" {
		dns = fmt.Sprintf("    ip daddr %s udp dport 53 accept\n    ip daddr %s tcp dport 53 accept\n", lanDNS, lanDNS)
	}
	return fmt.Sprintf(`table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
  chain out {
    type filter hook output priority filter; policy accept;
    meta skuid != %[2]d accept
    oifname "lo" accept
    oifname "%[3]s" accept
    tcp sport %[4]d accept
%[5]s    counter drop
  }
}
`, nftTable, uid, mainDev, webPort, dns)
}

func (h *helper) killSwitch(on bool, why string) error {
	if !on {
		if h.killOn {
			exec.Command("nft", "delete", "table", "inet", nftTable).Run()
			h.killOn, h.killRule = false, ""
			h.event("kill switch removed: %s", why)
		}
		return nil
	}
	rules := KillSwitchRules(h.cfg.UID, h.cfg.WebPort, h.lanDNS())
	if h.killOn && rules == h.killRule {
		return nil
	}
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("nft: %v %s", err, strings.TrimSpace(string(out)))
	}
	if !h.killOn {
		h.event("kill switch on: KMule's traffic can leave only through the tunnel")
	}
	h.killOn, h.killRule = true, rules
	return nil
}

func (h *helper) problem(text string) {
	h.st.Problem = text
	if text != "" && text != h.lastProblem {
		h.event("%s", text)
	}
	h.lastProblem = text
}

func enabledProfiles(set Settings) []Profile {
	var out []Profile
	for _, p := range set.Profiles {
		if p.Enabled {
			out = append(out, p)
		}
	}
	return out
}

func find(list []Profile, id string) int {
	for i, p := range list {
		if p.ID == id {
			return i
		}
	}
	return -1
}

func (h *helper) start(p Profile, dev string, probe bool) (*tunnel, error) {
	raw, err := os.ReadFile(h.store.profilePath(p.ID))
	if err != nil {
		return nil, err
	}
	clean, err := Sanitize(string(raw)) // checked again: the file may have been changed on disk
	if err != nil {
		return nil, err
	}
	auth := ""
	if _, err := os.Stat(h.store.authPath(p.ID)); err == nil {
		// OpenVPN wants the password file private to its own user.
		auth = filepath.Join(h.cfg.RunDir, p.ID+"."+dev+".auth")
		b, err := os.ReadFile(h.store.authPath(p.ID))
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(auth, b, 0o600); err != nil {
			return nil, err
		}
	}
	conf := filepath.Join(h.cfg.RunDir, p.ID+"."+dev+".conf")
	if err := os.WriteFile(conf, []byte(RunConfig(clean, dev, auth, probe)), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command("openvpn", "--config", conf)
	cmd.Dir = h.cfg.RunDir
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	t := &tunnel{id: p.ID, name: p.Name, dev: dev, cmd: cmd, started: time.Now(), done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			t.mu.Lock()
			switch {
			case strings.Contains(line, "PUSH_REPLY"):
				if m := reIfconfig.FindStringSubmatch(line); m != nil {
					t.ip = m[1]
				}
				t.dns = nil
				for _, m := range reDNS.FindAllStringSubmatch(line, -1) {
					t.dns = append(t.dns, m[1])
				}
			case strings.Contains(line, "Initialization Sequence Completed"):
				t.up, t.upSince = true, time.Now()
			case strings.Contains(line, "AUTH_FAILED"):
				t.problem = "the server refused the user name or password"
			case strings.Contains(line, "Cannot open TUN/TAP dev") || strings.Contains(line, "ERROR: Cannot ioctl TUNSETIFF"):
				t.problem = "no tunnel device: /dev/net/tun is missing or not allowed in this container"
			case strings.Contains(line, "Options error") || strings.Contains(line, "Exiting due to fatal error"):
				if t.problem == "" {
					if i := strings.Index(line, "Options error"); i >= 0 {
						t.problem = line[i:]
					}
				}
			case strings.Contains(line, "TLS Error") || strings.Contains(line, "Connection refused") || strings.Contains(line, "RESOLVE: Cannot resolve"):
				if t.problem == "" {
					t.problem = "the server did not answer"
				}
			}
			t.mu.Unlock()
		}
		cmd.Wait()
		t.mu.Lock()
		t.up = false
		t.mu.Unlock()
		os.Remove(conf)
		if auth != "" {
			os.Remove(auth)
		}
		close(t.done)
	}()
	return t, nil
}

// reaches tells whether a TCP connection to one of the targets can be made
// through the given tunnel device.
func reaches(dev string, targets []string) bool {
	d := net.Dialer{Timeout: 6 * time.Second, Control: func(network, address string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, dev)
		}); err != nil {
			return err
		}
		return serr
	}}
	for _, target := range targets {
		if c, err := d.Dial("tcp4", target); err == nil {
			c.Close()
			return true
		}
	}
	return false
}

// probe connects the preferred profile beside the tunnel in use, without
// moving any traffic, and checks that it carries data.
func (h *helper) probe(p Profile, targets []string) bool {
	t, err := h.start(p, probeDev, true)
	if err != nil {
		return false
	}
	defer func() {
		t.stop()
		exec.Command("ip", "rule", "del", "oif", probeDev, "table", probeRT).Run()
	}()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) && !t.exited() {
		if up, _, _, _, _ := t.state(); up {
			// Packets of sockets bound to the probe device take their own table.
			exec.Command("ip", "route", "replace", "default", "dev", probeDev, "table", probeRT).Run()
			exec.Command("ip", "rule", "del", "oif", probeDev, "table", probeRT).Run()
			exec.Command("ip", "rule", "add", "oif", probeDev, "table", probeRT).Run()
			return reaches(probeDev, targets)
		}
		time.Sleep(300 * time.Millisecond)
	}
	return false
}

func (h *helper) dropCurrent(next string) {
	h.cur.stop()
	h.cur, h.want, h.healthFails = nil, next, 0
	h.st.Generation++
	h.st.TunIP, h.st.DNS, h.st.Active = "", nil, ""
}

func (h *helper) step() {
	set := h.store.Load()
	list := enabledProfiles(set)
	now := time.Now()
	h.st.ReturnInfo, h.st.ReturnAt = "", time.Time{}
	if !set.Enabled {
		if h.cur != nil {
			h.dropCurrent("")
			h.event("VPN switched off: tunnel closed")
		}
		h.killSwitch(false, "the VPN is switched off")
		h.st.State, h.st.KillSwitch = "off", false
		h.problem("")
		h.returnSeen = set.ReturnNow
		return
	}
	for _, tool := range []string{"openvpn", "nft", "ip"} {
		if _, err := exec.LookPath(tool); err != nil {
			h.st.State = "unavailable"
			h.problem(fmt.Sprintf("the program \"%s\" is not installed on this machine", tool))
			return
		}
	}
	if set.NoKillSwitch {
		h.killSwitch(false, "switched off in the settings; without a tunnel KMule uses the plain connection")
		h.st.KillSwitch = false
	} else {
		if err := h.killSwitch(true, ""); err != nil {
			h.st.State, h.st.KillSwitch = "unavailable", false
			h.problem("the kill switch could not be set: " + err.Error())
			if h.cur != nil {
				h.dropCurrent("")
			}
			return
		}
		h.st.KillSwitch = true
	}
	if len(list) == 0 {
		if h.cur != nil {
			h.dropCurrent("")
		}
		h.st.State = "waiting"
		h.problem("no profile is enabled: import an .ovpn file")
		return
	}
	primary := list[0]

	if t := h.cur; t != nil {
		up, since, ip, dns, problem := t.state()
		idx := find(list, t.id)
		switch {
		case idx < 0:
			h.event("%s was removed or disabled: closing its tunnel", t.name)
			h.dropCurrent("")
		case t.exited() || (!up && now.Sub(t.started) > 75*time.Second):
			if problem == "" {
				problem = "the connection was lost"
			}
			h.event("%s failed: %s", t.name, problem)
			h.failed(t, list, idx, now)
		case up:
			if h.st.State != "up" || h.st.Active != t.id {
				h.st.Generation++
				h.event("%s is up, address in the tunnel %s", t.name, ip)
			}
			h.st.State, h.st.Active, h.st.Since, h.st.TunIP, h.st.DNS = "up", t.id, since, ip, dns
			h.failsInRow = 0
			h.problem("")
			if t.id == primary.ID && h.penalty > 0 && now.Sub(since) > 6*time.Hour {
				h.penalty = 0
			}
			h.health(t, set, list, idx, now)
			if h.cur != nil && t.id != primary.ID {
				h.failback(t, set, primary, since, now)
			}
		default:
			h.st.State, h.st.Active = "connecting", t.id
		}
	}
	if h.cur == nil {
		if h.st.State == "up" {
			h.st.State = "connecting"
		}
		if now.Before(h.nextStart) {
			h.st.State = "waiting"
			return
		}
		i := find(list, h.want)
		if i < 0 {
			i = 0
		}
		p := list[i]
		t, err := h.start(p, mainDev, false)
		if err != nil {
			h.event("%s cannot be started: %v", p.Name, err)
			h.failed(&tunnel{id: p.ID, name: p.Name}, list, i, now)
			return
		}
		h.event("connecting %s", p.Name)
		h.cur, h.st.State, h.st.Active = t, "connecting", p.ID
		h.okSince, h.probeAt = time.Time{}, now.Add(2*time.Minute)
		if h.cfg.ProbeEvery < time.Minute {
			h.probeAt = now.Add(h.cfg.ProbeEvery)
		}
	}
}

// failed moves on to the next profile. After a full round without success
// it waits, a little longer each time.
func (h *helper) failed(t *tunnel, list []Profile, idx int, now time.Time) {
	if t.id == list[0].ID && !h.lastReturn.IsZero() && now.Sub(h.lastReturn) < time.Hour && h.penalty < 5 {
		h.penalty++ // the return to the preferred profile did not last: ask for more proof next time
	}
	next := list[(idx+1)%len(list)].ID
	if h.cur != nil {
		h.dropCurrent(next)
	} else {
		h.want = next
	}
	h.failsInRow++
	if h.failsInRow >= len(list) {
		wait := min(30*time.Second<<min(h.failsInRow/len(list)-1, 4), 5*time.Minute)
		h.nextStart = now.Add(wait)
		h.problem(fmt.Sprintf("no profile connects; trying again in %s", wait))
	}
}

func (h *helper) health(t *tunnel, set Settings, list []Profile, idx int, now time.Time) {
	select {
	case ok := <-h.healthRes:
		h.healthBusy = false
		if ok {
			h.healthFails = 0
		} else if h.cur == t {
			h.healthFails++
			if h.healthFails >= 3 {
				h.event("%s is connected but carries no traffic", t.name)
				h.failed(t, list, idx, now)
				return
			}
		}
	default:
	}
	if !h.healthBusy && now.After(h.healthAt) {
		h.healthBusy, h.healthAt = true, now.Add(h.cfg.HealthEvery)
		targets := set.CheckTargets
		go func() { h.healthRes <- reaches(mainDev, targets) }()
	}
}

// failback decides when to go back to the preferred profile. It is tested
// beside the tunnel in use; the return happens only after it answered every
// test for the chosen time, and never before the minimum stay on the
// current one. A return that does not last doubles the time asked.
func (h *helper) failback(t *tunnel, set Settings, primary Profile, since, now time.Time) {
	if set.ReturnNow > h.returnSeen {
		h.returnSeen = set.ReturnNow
		h.event("return to %s asked by hand", primary.Name)
		h.lastReturn = now
		h.dropCurrent(primary.ID)
		return
	}
	select {
	case ok := <-h.probeRes:
		h.probeBusy = false
		if ok && h.okSince.IsZero() {
			h.okSince = now
			h.event("%s answers again; it is being watched before the return", primary.Name)
		} else if !ok && !h.okSince.IsZero() {
			h.okSince = time.Time{}
			h.event("%s stopped answering; the watch starts over", primary.Name)
		}
	default:
	}
	need := time.Duration(set.StableMinutes) * time.Minute << h.penalty
	stay := time.Duration(set.MinStayMinutes) * time.Minute
	if h.okSince.IsZero() {
		h.st.ReturnInfo = "primary_down"
	} else {
		at := h.okSince.Add(need)
		if s := since.Add(stay); s.After(at) {
			at = s
		}
		h.st.ReturnInfo, h.st.ReturnAt = "watching", at
		if !now.Before(at) && !h.probeBusy {
			h.event("%s has answered for %s: returning to it", primary.Name, now.Sub(h.okSince).Round(time.Second))
			h.lastReturn = now
			h.dropCurrent(primary.ID)
			return
		}
	}
	if !h.probeBusy && now.After(h.probeAt) {
		h.probeBusy, h.probeAt = true, now.Add(h.cfg.ProbeEvery)
		targets := set.CheckTargets
		go func() { h.probeRes <- h.probe(primary, targets) }()
	}
}
