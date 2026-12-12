package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

type ipv4Settings struct {
	Mode    string       `json:"mode"`
	Address netip.Prefix `json:"address,omitzero"`
	Gateway netip.Addr   `json:"gateway,omitzero"`
	DNS     []netip.Addr `json:"dns,omitempty"`
}

func (s ipv4Settings) validate() error {
	switch s.Mode {
	case "dhcp":
		if s.Address.IsValid() || s.Gateway.IsValid() || len(s.DNS) > 0 {
			return errors.New("DHCP mode does not accept an address, gateway, or DNS servers")
		}
	case "static":
		if !usableIPv4(s.Address.Addr()) || s.Address.Bits() < 1 || s.Address.Bits() > 30 ||
			s.Address.Addr() == s.Address.Masked().Addr() || isBroadcast(s.Address, s.Address.Addr()) {
			return errors.New("address must be a usable IPv4 host address with a /1 through /30 prefix")
		}
		if s.Gateway.IsValid() && (!usableIPv4(s.Gateway) || !s.Address.Contains(s.Gateway) ||
			s.Gateway == s.Address.Addr() || s.Gateway == s.Address.Masked().Addr() || isBroadcast(s.Address, s.Gateway)) {
			return errors.New("gateway must be a different usable IPv4 address in the same subnet")
		}
		for _, server := range s.DNS {
			if !usableIPv4(server) {
				return errors.New("DNS servers must be usable IPv4 addresses")
			}
		}
		if len(s.DNS) > 4 {
			return errors.New("at most four DNS servers are allowed")
		}
	default:
		return errors.New("mode must be dhcp or static")
	}
	return nil
}

func usableIPv4(address netip.Addr) bool {
	return address.Is4() && address.IsGlobalUnicast()
}

func isBroadcast(prefix netip.Prefix, address netip.Addr) bool {
	octets := address.As4()
	bits := uint32(octets[0])<<24 | uint32(octets[1])<<16 | uint32(octets[2])<<8 | uint32(octets[3])
	hostMask := uint32(1)<<(32-prefix.Bits()) - 1
	return bits&hostMask == hostMask
}

type networkDriver interface {
	addresses() ([]netip.Prefix, error)
	try(context.Context, ipv4Settings, time.Duration) (networkTrial, error)
}

type networkTrial interface {
	confirm(context.Context) error
	cancel(context.Context) error
}

func interfaceAddresses(name string) ([]netip.Prefix, error) {
	link, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	addresses, err := link.Addrs()
	if err != nil {
		return nil, err
	}
	prefixes := make([]netip.Prefix, 0, len(addresses))
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() {
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes, nil
}

type mockNetwork struct {
	mu     sync.Mutex
	active netip.Prefix
}

func (n *mockNetwork) addresses() ([]netip.Prefix, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return []netip.Prefix{n.active}, nil
}

func (n *mockNetwork) try(_ context.Context, settings ipv4Settings, _ time.Duration) (networkTrial, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	trial := mockTrial{network: n, previous: n.active}
	n.active = settings.Address
	if settings.Mode == "dhcp" {
		n.active = netip.MustParsePrefix("192.0.2.20/24")
	}
	return trial, nil
}

type mockTrial struct {
	network  *mockNetwork
	previous netip.Prefix
}

func (mockTrial) confirm(context.Context) error { return nil }

func (t mockTrial) cancel(context.Context) error {
	t.network.mu.Lock()
	t.network.active = t.previous
	t.network.mu.Unlock()
	return nil
}
