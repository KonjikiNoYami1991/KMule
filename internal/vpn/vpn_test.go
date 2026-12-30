package vpn

import (
	"strings"
	"testing"
)

const good = `client
dev tun
proto udp
remote one.example.net 1194
remote 203.0.113.9 443 tcp
resolv-retry infinite
nobind
cipher AES-256-GCM
auth SHA512
remote-cert-tls server
auth-user-pass
some-new-option 1
verb 3
<ca>
-----BEGIN CERTIFICATE-----
abc
-----END CERTIFICATE-----
</ca>
`

func TestSanitize(t *testing.T) {
	c, err := Sanitize(good)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Remotes) != 2 || c.Remotes[0] != (Remote{"one.example.net", 1194, "udp"}) || c.Remotes[1] != (Remote{"203.0.113.9", 443, "tcp"}) {
		t.Fatalf("remotes: %+v", c.Remotes)
	}
	if !c.NeedsAuth || len(c.Dropped) != 1 || c.Dropped[0] != "some-new-option" {
		t.Fatalf("auth %v dropped %v", c.NeedsAuth, c.Dropped)
	}
	if strings.Contains(c.Text, "verb") || strings.Contains(c.Text, "dev tun") || !strings.Contains(c.Text, "cipher AES-256-GCM") || !strings.Contains(c.Text, "</ca>") {
		t.Fatalf("kept text:\n%s", c.Text)
	}
	run := RunConfig(c, "tunkm0", "/run/x.auth", false)
	for _, want := range []string{"remote one.example.net 1194 udp", "remote 203.0.113.9 443 tcp-client", "dev tunkm0", "auth-user-pass /run/x.auth", "script-security 1", "redirect-gateway def1", "ping-exit 60"} {
		if !strings.Contains(run, want) {
			t.Errorf("the run file lacks %q", want)
		}
	}
	if probe := RunConfig(c, "tunkm1", "", true); !strings.Contains(probe, "route-noexec") || strings.Contains(probe, "redirect-gateway") {
		t.Error("a probe must not touch the routes")
	}
}

func TestSanitizeRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"script":          good + "up /tmp/x.sh\n",
		"dashed script":   good + "--route-up \"/bin/sh -c id\"\n",
		"plugin":          good + "plugin /tmp/evil.so\n",
		"management":      good + "management 0.0.0.0 7505\n",
		"log file":        good + "log-append /etc/passwd\n",
		"outside file":    good + "ca /etc/ssl/ca.crt\n",
		"other config":    good + "config /etc/openvpn/other.conf\n",
		"no server":       "client\ndev tun\n",
		"bad block":       good + "<connection>\nremote a 1\n</connection>\n",
		"open block":      "client\nremote a 1\n<ca>\nabc\n",
		"script in block": "client\nremote a 1\n<ca>\n<up>\n</ca>\n",
		"bad host":        "client\nremote a;b 1\n",
		"quote":           "client\nremote a 1\ncipher \"x\"\n",
	} {
		if _, err := Sanitize(text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestKillSwitchRules(t *testing.T) {
	rules := KillSwitchRules(999, 4711, "")
	for _, want := range []string{"meta skuid != 999 accept", `oifname "tunkm0" accept`, "tcp sport 4711 accept", "counter drop", "delete table inet kmule_vpn"} {
		if !strings.Contains(rules, want) {
			t.Errorf("rules lack %q", want)
		}
	}
	if strings.Contains(rules, "dport 53") {
		t.Error("no DNS exception was asked for")
	}
	if with := KillSwitchRules(999, 4711, "192.168.1.2"); !strings.Contains(with, "ip daddr 192.168.1.2 udp dport 53 accept") {
		t.Error("the DNS exception is missing")
	}
}

func TestStore(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if set := s.Load(); set.Enabled || set.StableMinutes != 30 || set.MinStayMinutes != 30 || len(set.CheckTargets) == 0 {
		t.Fatalf("defaults: %+v", set)
	}
	if _, err := s.Import("x", good, "", ""); err == nil {
		t.Fatal("a profile that needs credentials was imported without them")
	}
	p, err := s.Import("Home", good, "user", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if set := s.Load(); len(set.Profiles) != 1 || set.Profiles[0].Name != "Home" || !set.Profiles[0].HasPass {
		t.Fatalf("%+v", set.Profiles)
	}
	if err := s.Remove(p.ID); err != nil || len(s.Load().Profiles) != 0 {
		t.Fatal("remove")
	}
}
