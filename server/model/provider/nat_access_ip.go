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

func natPublicIPv4(value string) string {
	ip := ipv4Host(value)
	if ip != nil && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!(ip[0] == 100 && ip[1] >= 64 && ip[1] < 128) {
		return ip.String()
	}
	return ""
}

// NATCustomerIPv4 only changes the displayed IP, never the listening address.
// When a NAT node binds a private NIC, use its public SSH address.
func NATCustomerIPv4(instance Instance, node Provider) string {
	kind := instance.NetworkType
	if kind == "" {
		kind = node.NetworkType
	}
	if kind == "nat_ipv4" || kind == "nat_ipv4_ipv6" {
		// The instance SSH address is an existing explicit access override.
		if ip := natPublicIPv4(instance.SSHHost); ip != "" {
			return ip
		}
		if bind := ipv4Host(node.PortIP); bind != nil && bind.IsPrivate() {
			if ip := natPublicIPv4(node.Endpoint); ip != "" {
				return ip
			}
		}
	}
	return instance.PublicIP
}
