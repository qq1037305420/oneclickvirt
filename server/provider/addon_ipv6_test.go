package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestIndependentIPv6RoutedHotplug(t *testing.T) {
	const address = "2a01:4f8:12::10"
	for _, cli := range []string{"lxc", "incus"} {
		t.Run(cli, func(t *testing.T) {
			adds := 0
			run := func(_ context.Context, cmd string) (string, error) {
				switch cmd {
				case cli + " query /1.0/instances/guest":
					devices := `"eth0":{"type":"nic","network":"default"},"eth1":{"type":"nic","network":"legacy-v6"},"proxy-tcp-10012":{"type":"proxy","listen":"tcp:[2a01:4f8:12::1]:10012","connect":"tcp:[fd00::2]:22"}`
					if adds > 0 {
						devices += `,"ocv-ipv6":{"type":"nic","nictype":"routed","parent":"ens3","name":"ocv6","ipv6.address":"` + address + `"}`
					}
					return fmt.Sprintf(`{"name":"guest","type":"container","status":"Running","expanded_devices":{%s}}`, devices), nil
				case "ip -j -6 route show default":
					return `[{"dst":"default","dev":"ens3"}]`, nil
				case "ip -j -6 addr show scope global", "LC_ALL=C NO_COLOR=1 ip -j -6 addr show":
					return `[{"ifname":"ens3","addr_info":[{"family":"inet6","local":"2a01:4f8:12::1","prefixlen":64,"scope":"global"}]}]`, nil
				case "LC_ALL=C NO_COLOR=1 ip -j -6 route show table all":
					return `[{"dst":"default","gateway":"fe80::1","dev":"ens3"}]`, nil
				case "cat /proc/sys/net/ipv6/conf/all/forwarding", "cat /proc/sys/net/ipv6/conf/ens3/forwarding", "cat /proc/sys/net/ipv6/conf/ens3/proxy_ndp":
					return "1", nil
				case cli + " config device add guest ocv-ipv6 nic nictype=routed name=ocv6 parent=ens3 ipv6.address=" + address + " ipv6.gateway=auto":
					adds++
					return "", nil
				case cli + " exec guest -- ip -j -6 addr show dev ocv6 scope global":
					return `[{"addr_info":[{"local":"` + address + `"}]}]`, nil
				case cli + " exec guest -- ip -6 route get 2606:4700:4700::1111 from " + address + " oif ocv6":
					return "via fe80::1 dev ocv6", nil
				default:
					t.Fatalf("unexpected command, including any stop/start or edits to existing NICs: %s", cmd)
					return "", errors.New("unexpected")
				}
			}
			for range 2 {
				if err := AttachLXCIndependentIPv6(context.Background(), cli, "guest", address, run); err != nil {
					t.Fatal(err)
				}
			}
			if adds != 1 {
				t.Fatalf("added %d times", adds)
			}
		})
	}
}

func TestIndependentIPv6RefusesConflictOrPrivateAddress(t *testing.T) {
	var commands []string
	run := func(_ context.Context, cmd string) (string, error) {
		commands = append(commands, cmd)
		return `{"name":"guest","type":"container","status":"Running","expanded_devices":{"ocv-ipv6":{"type":"nic","nictype":"bridged","parent":"ens3","name":"eth1"}}}`, nil
	}
	if err := AttachLXCIndependentIPv6(context.Background(), "incus", "guest", "fd00::12", run); err == nil || len(commands) != 0 {
		t.Fatal("private address was submitted to a node")
	}
	err := AttachLXCIndependentIPv6(context.Background(), "incus", "guest", "2a01:4f8:12::10", run)
	if err == nil || len(commands) != 1 || !strings.Contains(err.Error(), "冲突") {
		t.Fatalf("conflict was not rejected before writes: %v, %v", err, commands)
	}
}
