package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	errScanBusy  = errors.New("device discovery is already running")
	errNoSubnet  = errors.New("the Wi-Fi interface has no usable IPv4 subnet")
	errLargeScan = errors.New("the Wi-Fi network exceeds 4096 addresses")
)

type lanDevice struct {
	IP     netip.Addr `json:"ip"`
	MAC    string     `json:"mac,omitempty"`
	Vendor string     `json:"vendor,omitempty"`
	Alias  string     `json:"alias,omitempty"`
	Local  bool       `json:"local,omitempty"`
}

type discoveryResult struct {
	Devices   []lanDevice    `json:"devices"`
	Subnets   []netip.Prefix `json:"subnets"`
	ScannedAt time.Time      `json:"scannedAt"`
}

type deviceDiscovery struct {
	interfaceName string
	network       networkDriver
	mock          bool
	aliases       deviceAliases
	mu            sync.Mutex
}

func (d *deviceDiscovery) scan(ctx context.Context) (discoveryResult, error) {
	if !d.mu.TryLock() {
		return discoveryResult{}, errScanBusy
	}
	defer d.mu.Unlock()
	addresses, err := d.network.addresses()
	if err != nil {
		return discoveryResult{}, errNoSubnet
	}
	subnets, err := discoverySubnets(addresses)
	if err != nil {
		return discoveryResult{}, err
	}

	var devices []lanDevice
	var localMAC string
	if d.mock {
		first := subnets[0].Addr().Next()
		devices = []lanDevice{
			{IP: first, MAC: "02:00:00:00:00:01", Vendor: "Example Router"},
			{IP: first.Next(), MAC: "02:00:00:00:00:02", Vendor: "Example Device"},
		}
		localMAC = "02:00:00:00:00:10"
	} else {
		link, err := net.InterfaceByName(d.interfaceName)
		if err != nil {
			return discoveryResult{}, errNoSubnet
		}
		localMAC = link.HardwareAddr.String()
		args := []string{"--interface=" + d.interfaceName, "--plain", `--format=${ip}\t${mac}\t${vendor}`}
		for _, subnet := range subnets {
			args = append(args, subnet.String())
		}
		scanContext, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		output, err := exec.CommandContext(scanContext, "arp-scan", args...).Output()
		if scanContext.Err() != nil {
			return discoveryResult{}, errors.New("device discovery did not finish in time")
		}
		if err != nil {
			return discoveryResult{}, errors.New("could not discover devices on the Wi-Fi interface")
		}
		devices = parseARPResults(string(output), subnets)
	}

	for _, address := range addresses {
		if usableIPv4(address.Addr()) {
			devices = append(devices, lanDevice{IP: address.Addr(), MAC: localMAC, Local: true})
		}
	}
	slices.SortFunc(devices, func(a, b lanDevice) int {
		if order := a.IP.Compare(b.IP); order != 0 {
			return order
		}
		if a.Local != b.Local {
			if a.Local {
				return -1
			}
			return 1
		}
		return strings.Compare(a.MAC, b.MAC)
	})
	devices = slices.CompactFunc(devices, func(a, b lanDevice) bool {
		return a.IP == b.IP && a.MAC == b.MAC
	})
	d.aliases.apply(devices)
	return discoveryResult{Devices: devices, Subnets: subnets, ScannedAt: time.Now()}, nil
}

func (d *deviceDiscovery) addressForMAC(ctx context.Context, mac string) (netip.Addr, error) {
	result, err := d.scan(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	var address netip.Addr
	for _, device := range result.Devices {
		if device.MAC != mac {
			continue
		}
		if device.Local {
			return netip.Addr{}, errors.New("the target MAC belongs to the host")
		}
		if address.IsValid() && address != device.IP {
			return netip.Addr{}, errors.New("the target MAC has multiple IPv4 addresses")
		}
		address = device.IP
	}
	if !address.IsValid() {
		return netip.Addr{}, errors.New("the target MAC did not respond to the Wi-Fi scan")
	}
	if slices.ContainsFunc(result.Devices, func(device lanDevice) bool {
		return device.Local && device.IP == address
	}) {
		return netip.Addr{}, errors.New("target address is already assigned to the host")
	}
	return address, nil
}

func discoverySubnets(addresses []netip.Prefix) ([]netip.Prefix, error) {
	var subnets []netip.Prefix
	var total uint64
	for _, address := range addresses {
		if !address.IsValid() || !usableIPv4(address.Addr()) || address.Bits() == 32 {
			continue
		}
		subnet := address.Masked()
		if slices.Contains(subnets, subnet) {
			continue
		}
		total += 1 << (32 - subnet.Bits())
		if total > 4096 {
			return nil, errLargeScan
		}
		subnets = append(subnets, subnet)
	}
	if len(subnets) == 0 {
		return nil, errNoSubnet
	}
	return subnets, nil
}

func parseARPResults(output string, subnets []netip.Prefix) []lanDevice {
	var devices []lanDevice
	for line := range strings.Lines(output) {
		fields := strings.SplitN(strings.TrimSpace(line), "\t", 3)
		if len(fields) < 2 {
			continue
		}
		ip, ipErr := netip.ParseAddr(fields[0])
		mac, macErr := net.ParseMAC(fields[1])
		if ipErr != nil || macErr != nil || len(mac) != 6 || !slices.ContainsFunc(subnets, func(subnet netip.Prefix) bool {
			return subnet.Contains(ip)
		}) {
			continue
		}
		device := lanDevice{IP: ip, MAC: mac.String()}
		if len(fields) == 3 && !strings.HasPrefix(fields[2], "(Unknown") {
			device.Vendor = fields[2]
		}
		devices = append(devices, device)
	}
	return devices
}
