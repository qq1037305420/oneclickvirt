package provider

import (
	"net"
	"net/netip"
	"strings"
)

// publicIPv4 parses an IP literal or a host:port SSH endpoint. Do not resolve
// hostnames or use a private management network as a public customer address.
func publicIPv4(value string) (netip.Addr, bool) {
	value = strings.TrimSpace(value)
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	ip, err := netip.ParseAddr(value)
	if err != nil || !ip.Is4() {
		return netip.Addr{}, false
	}
	return ip, ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

// NATCustomerIPv4 changes only the address advertised to billing customers.
// PortIP remains the actual local listener. A publicly addressed NAT binding,
// a dedicated guest address or an IPv6-only instance must remain unchanged.
func NATCustomerIPv4(instance Instance, node Provider) string {
	kind := strings.TrimSpace(instance.NetworkType)
	if kind == "" {
		kind = strings.TrimSpace(node.NetworkType)
	}
	if kind != "nat_ipv4" && kind != "nat_ipv4_ipv6" {
		return instance.PublicIP
	}
	// Only substitute when the existing configured listener is a non-public
	// IPv4 address and the instance's stored public address is also private
	// (or empty). SSH address is already an existing Provider setting.
	bind, bindPublic := publicIPv4(node.PortIP)
	stored, storedPublic := publicIPv4(instance.PublicIP)
	if !bind.IsValid() || bindPublic || storedPublic ||
		(!stored.IsValid() && strings.TrimSpace(instance.PublicIP) != "") {
		return instance.PublicIP
	}
	if endpoint, ok := publicIPv4(node.Endpoint); ok {
		return endpoint.String()
	}
	return instance.PublicIP
}
