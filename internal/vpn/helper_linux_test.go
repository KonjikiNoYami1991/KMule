package vpn

import (
	"strings"
	"testing"
)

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
