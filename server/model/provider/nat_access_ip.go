package provider

import (
	"net"
	"strings"
)

func ipv4Host(value string) net.IP {
	value = strings.TrimSpace(value)
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	return net.ParseIP(value).To4()
}

// NATCustomerIPv4 only changes the displayed IP, never the listening address.
// When a NAT node binds a private NIC, use its public SSH address.
func NATCustomerIPv4(instance Instance, node Provider) string {
	kind := instance.NetworkType
	if kind == "" {
		kind = node.NetworkType
	}
	bind := ipv4Host(node.PortIP)
	if (kind == "nat_ipv4" || kind == "nat_ipv4_ipv6") && bind != nil && bind.IsPrivate() {
		if ip := ipv4Host(node.Endpoint); ip != nil && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
			!(ip[0] == 100 && ip[1] >= 64 && ip[1] < 128) {
			return ip.String()
		}
	}
	return instance.PublicIP
}
