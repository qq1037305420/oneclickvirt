package provider

import "testing"

func TestNATCustomerIPv4(t *testing.T) {
	node := Provider{Endpoint: "198.51.100.42:2222", PortIP: "10.0.76.15", NetworkType: "nat_ipv4_ipv6"}
	for _, tc := range []struct {
		kind   string
		stored string
		want   string
	}{
		{"nat_ipv4", "10.0.76.15", "198.51.100.42"},
		{"nat_ipv4_ipv6", "10.0.76.15", "198.51.100.42"},
		{"", "10.0.76.15", "198.51.100.42"},
		{"nat_ipv4", "198.51.100.10", "198.51.100.42"},
		{"dedicated_ipv4", "203.0.113.5", "203.0.113.5"},
		{"dedicated_ipv4_ipv6", "203.0.113.5", "203.0.113.5"},
		{"ipv6_only", "", ""},
		{"no_port_mapping", "10.0.76.15", "10.0.76.15"},
	} {
		instance := Instance{NetworkType: tc.kind, PublicIP: tc.stored}
		if got := NATCustomerIPv4(instance, node); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.kind, got, tc.want)
		}
		if instance.PublicIP != tc.stored || node.PortIP != "10.0.76.15" {
			t.Fatal("address projection mutated forwarding configuration")
		}
	}
	instance := Instance{NetworkType: "nat_ipv4", PublicIP: "10.0.76.15"}
	for _, endpoint := range []string{"", "192.168.1.2", "100.64.1.2", "127.0.0.1", "ssh.example.test", "2001:db8::1"} {
		node.Endpoint = endpoint
		if got := NATCustomerIPv4(instance, node); got != instance.PublicIP {
			t.Fatalf("nonpublic SSH endpoint %q must not replace stored address: %q", endpoint, got)
		}
	}
	node.Endpoint, node.PortIP = "198.51.100.42", "203.0.113.2"
	if got := NATCustomerIPv4(instance, node); got != node.PortIP {
		t.Fatalf("public listener must take precedence over node SSH endpoint: %q", got)
	}
	node.PortIP = node.Endpoint
	if got := NATCustomerIPv4(instance, node); got != node.Endpoint {
		t.Fatalf("same public SSH and listener must replace stale internal IP: %q", got)
	}
	for _, bind := range []string{"", "10.0.0.1", "100.64.0.1"} {
		node.PortIP = bind
		if got := NATCustomerIPv4(instance, node); got != node.Endpoint {
			t.Fatalf("nonpublic listener %q must use public SSH endpoint: %q", bind, got)
		}
	}
}

func TestNATCustomerIPv4UsesInstanceSSHHost(t *testing.T) {
	node := Provider{Endpoint: "10.0.76.15", PortIP: "10.0.76.15", NetworkType: "nat_ipv4"}
	vm := Instance{NetworkType: "nat_ipv4", PublicIP: "10.0.76.15", SSHHost: "198.51.100.43"}
	if got := NATCustomerIPv4(vm, node); got != vm.SSHHost {
		t.Fatalf("explicit SSH address ignored: %q", got)
	}
	vm.NetworkType = "dedicated_ipv4"
	if got := NATCustomerIPv4(vm, node); got != vm.PublicIP {
		t.Fatalf("dedicated address changed: %q", got)
	}
}
