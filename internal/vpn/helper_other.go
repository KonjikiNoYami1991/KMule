//go:build !linux

package vpn

import (
	"context"
	"errors"
	"time"
)

// Supported says whether this system can run tunnels and a kill switch.
const Supported = false

type HelperConfig struct {
	DataDir     string
	UID         int
	WebPort     int
	RunDir      string
	Logf        func(format string, args ...any)
	ProbeEvery  time.Duration
	HealthEvery time.Duration
}

// RunHelper needs Linux: it drives OpenVPN and nftables.
func RunHelper(ctx context.Context, cfg HelperConfig) error {
	return errors.New("the VPN helper runs on Linux only")
}
