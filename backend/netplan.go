package main

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"go.yaml.in/yaml/v3"
)

const netplanService = "io.netplan.Netplan"
const netplanRoot = "/io/netplan/Netplan"

var errWifiDefinition = errors.New("Wi-Fi definition was not found in Netplan")

type netplanNetwork struct {
	interfaceName string
	wifiID        string
}

func (n netplanNetwork) addresses() ([]netip.Prefix, error) {
	return interfaceAddresses(n.interfaceName)
}

func (n netplanNetwork) try(ctx context.Context, settings ipv4Settings, timeout time.Duration) (networkTrial, error) {
	if _, err := n.addresses(); err != nil {
		return nil, err
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	defer bus.Close()
	var path dbus.ObjectPath
	if err := bus.Object(netplanService, netplanRoot).CallWithContext(ctx, netplanService+".Config", 0).Store(&path); err != nil {
		return nil, err
	}
	trial := netplanTrial{path: path}
	started := false
	defer func() {
		if !started {
			cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = trial.cancel(cleanup)
		}
	}()

	object := bus.Object(netplanService, path)
	var config string
	if err := object.CallWithContext(ctx, netplanService+".Config.Get", 0).Store(&config); err != nil {
		return nil, err
	}
	reset, update, err := wifiPatches(config, n.wifiID, settings)
	if err != nil {
		return nil, err
	}
	key := "network.wifis." + strings.ReplaceAll(n.wifiID, ".", `\.`) + "="
	for _, patch := range []map[string]any{reset, update} {
		value, err := yaml.Marshal(patch)
		if err != nil {
			return nil, err
		}
		if err := netplanCall(ctx, object, "Set", key+string(value), ""); err != nil {
			return nil, err
		}
	}
	if err := netplanCall(ctx, object, "Try", uint32(timeout/time.Second)); err != nil {
		return nil, err
	}
	started = true
	return trial, nil
}

type netplanTrial struct {
	path dbus.ObjectPath
}

func (t netplanTrial) confirm(ctx context.Context) error { return t.finish(ctx, "Apply") }
func (t netplanTrial) cancel(ctx context.Context) error  { return t.finish(ctx, "Cancel") }

func (t netplanTrial) finish(ctx context.Context, method string) error {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer bus.Close()
	return netplanCall(ctx, bus.Object(netplanService, t.path), method)
}

func netplanCall(ctx context.Context, object dbus.BusObject, method string, args ...any) error {
	var ok bool
	if err := object.CallWithContext(ctx, netplanService+".Config."+method, 0, args...).Store(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("Netplan rejected " + method)
	}
	return nil
}

func wifiPatches(config, wifiID string, settings ipv4Settings) (map[string]any, map[string]any, error) {
	var document struct {
		Network struct {
			WiFis map[string]struct {
				Addresses []yaml.Node      `yaml:"addresses"`
				Routes    []map[string]any `yaml:"routes"`
				Gateway4  string           `yaml:"gateway4"`
				DNS       struct {
					Addresses []string `yaml:"addresses"`
				} `yaml:"nameservers"`
			} `yaml:"wifis"`
		} `yaml:"network"`
	}
	if err := yaml.Unmarshal([]byte(config), &document); err != nil {
		return nil, nil, err
	}
	current, ok := document.Network.WiFis[wifiID]
	if !ok {
		return nil, nil, errWifiDefinition
	}

	// Netplan appends sequences when merging. Delete changed sequences in the
	// staged configuration before writing their replacements.
	reset := map[string]any{"dhcp4": settings.Mode == "dhcp"}
	update := map[string]any{"dhcp4": settings.Mode == "dhcp"}

	var addresses []*yaml.Node
	for i := range current.Addresses {
		node := &current.Addresses[i]
		address := node.Value
		if node.Kind == yaml.MappingNode && len(node.Content) == 2 {
			address = node.Content[0].Value
		}
		prefix, err := netip.ParsePrefix(address)
		if err != nil || !prefix.Addr().Is4() {
			addresses = append(addresses, node)
		}
	}
	if settings.Mode == "static" {
		addresses = append(addresses, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: settings.Address.String()})
	}
	if len(current.Addresses) > 0 {
		reset["addresses"] = nil
	}
	if len(addresses) > 0 {
		update["addresses"] = addresses
	}

	var routes []map[string]any
	for _, route := range current.Routes {
		if !isIPv4DefaultRoute(route) {
			routes = append(routes, route)
		}
	}
	if settings.Gateway.IsValid() {
		routes = append(routes, map[string]any{"to": "default", "via": settings.Gateway.String()})
	}
	if current.Gateway4 != "" {
		reset["gateway4"] = nil
	}
	if len(routes) != len(current.Routes) || settings.Gateway.IsValid() {
		if len(current.Routes) > 0 {
			reset["routes"] = nil
		}
		if len(routes) > 0 {
			update["routes"] = routes
		}
	}

	var dns []string
	for _, address := range current.DNS.Addresses {
		ip, err := netip.ParseAddr(address)
		if err != nil || !ip.Is4() {
			dns = append(dns, address)
		}
	}
	for _, address := range settings.DNS {
		dns = append(dns, address.String())
	}
	if len(current.DNS.Addresses) > 0 {
		reset["nameservers"] = map[string]any{"addresses": nil}
	}
	if len(dns) > 0 {
		update["nameservers"] = map[string]any{"addresses": dns}
	}
	return reset, update, nil
}

func isIPv4DefaultRoute(route map[string]any) bool {
	to, _ := route["to"].(string)
	via, _ := route["via"].(string)
	address, _ := netip.ParseAddr(via)
	return to == "0.0.0.0/0" || (to == "default" && address.Is4())
}
