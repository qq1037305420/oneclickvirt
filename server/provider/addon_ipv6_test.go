package provider

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndependentIPv6RoutedHotplug(t *testing.T) {
	const address = "2a01:4f8:12::10"
	for _, cli := range []string{"lxc", "incus"} {
		t.Run(cli, func(t *testing.T) {
			adds, reconciles := 0, 0
			run := func(_ context.Context, cmd string) (string, error) {
				if strings.HasPrefix(cmd, cli+" exec -T guest -- sh -c ") {
					if !strings.Contains(cmd, "oneclickvirt-independent-ipv6") || !strings.Contains(cmd, address) {
						t.Fatalf("missing guest install arguments: %s", cmd)
					}
					reconciles++
					return "", nil
				}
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
				case cli + " config device add guest ocv-ipv6 nic nictype=routed name=ocv6 parent=ens3 ipv6.address=" + address + " ipv4.gateway=none ipv6.gateway=none":
					adds++
					return "", nil
				case cli + " exec guest -- ip -j -6 addr show dev ocv6 scope global":
					if reconciles == 0 {
						t.Fatal("verified before configuring guest")
					}
					return `[{"ifname":"ocv6","addr_info":[{"local":"` + address + `","prefixlen":128}]}]`, nil
				case cli + " exec guest -- ip -j -6 route get 2606:4700:4700::1111 from " + address:
					return `[{"gateway":"fe80::1","dev":"ocv6"}]`, nil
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
			if adds != 1 || reconciles != 2 {
				t.Fatalf("added %d times, reconciled %d times", adds, reconciles)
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

func TestIndependentIPv6VerificationRejectsExistingNATRoute(t *testing.T) {
	addr := netip.MustParseAddr("2a01:4f8:12::10")
	gateway := netip.MustParseAddr("fe80::1")
	valid := `[{"ifname":"ocv6","addr_info":[{"local":"2a01:4f8:12::10","prefixlen":128}]}]`
	for _, tt := range []struct {
		name, guestAddr, route string
		want                   bool
	}{
		{"healthy", valid, `[{"gateway":"fe80::1","dev":"ocv6"}]`, true},
		{"old NAT route", valid, `[{"gateway":"fe80::1","dev":"eth0"}]`, false},
		{"wrong gateway", valid, `[{"gateway":"fe80::2","dev":"ocv6"}]`, false},
		{"DOWN and unconfigured", `[{"ifname":"ocv6","addr_info":[]}]`, "", false},
		{"DAD still in progress", strings.Replace(valid, `"prefixlen":128`, `"prefixlen":128,"tentative":true`, 1), "", false},
		{"duplicate", strings.Replace(valid, `"prefixlen":128`, `"prefixlen":128,"flags":["dadfailed"]`, 1), "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(_ context.Context, cmd string) (string, error) {
				if strings.Contains(cmd, "addr show") {
					return tt.guestAddr, nil
				}
				if strings.Contains(cmd, "route get") && !strings.Contains(cmd, " oif ") {
					return tt.route, nil
				}
				t.Fatalf("unexpected probe %s", cmd)
				return "", nil
			}
			if got := verifyIndependentIPv6(context.Background(), "lxc exec guest -- ", "ocv6", addr, gateway, run); got != tt.want {
				t.Fatalf("verified = %v", got)
			}
		})
	}
}

func TestIndependentIPv6GuestScriptColdBootRetryAndForeignRoute(t *testing.T) {
	dir := t.TempDir()
	fake := `#!/bin/sh
printf '%s\n' "$*" >> "$LOG"
case "$*" in
  '-N -6 route show table 26602')
    if [ "$MODE" = foreign ]; then echo 'default via fe80::9 dev eth0';
    elif [ -f "$STATE/route" ]; then echo 'default via fe80::1 dev ocv6 metric 1024 onlink';
    else echo 'Error: ipv6: FIB table does not exist.' >&2; exit 2; fi ;;
  '-N -6 rule show')
    if [ -f "$STATE/rule" ]; then echo '10602: from 2a01:4f8:12::10 lookup 26602'; fi ;;
  '-6 route add default via fe80::1 dev ocv6 onlink table 26602') touch "$STATE/route" ;;
  '-6 rule add pref 10602 from 2a01:4f8:12::10/128 lookup 26602') touch "$STATE/rule" ;;
  'link set dev ocv6 up'|'-6 addr replace 2a01:4f8:12::10/128 dev ocv6'|'-6 route show table main default dev ocv6') ;;
  *) exit 22 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(fake), 0755); err != nil {
		t.Fatal(err)
	}
	script := strings.NewReplacer("@NIC@", "ocv6", "@ADDRESS@", "2a01:4f8:12::10", "@GATEWAY@", "fe80::1").Replace(independentIPv6GuestScript)
	run := func(mode string) ([]byte, error) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "STATE="+dir, "LOG="+filepath.Join(dir, "log"), "MODE="+mode)
		return cmd.CombinedOutput()
	}
	for _, name := range []string{"first", "retry", "after restart"} {
		if name == "after restart" {
			for _, item := range []string{"route", "rule"} {
				if err := os.Remove(filepath.Join(dir, item)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if out, err := run(""); err != nil {
			t.Fatalf("%s: %s: %v", name, out, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "rule add") != 2 || strings.Count(string(b), "route add") != 2 {
		t.Fatalf("script failed to restore without duplicating rules: %s", b)
	}
	if out, err := run("foreign"); err == nil || !strings.Contains(string(out), "already used") {
		t.Fatalf("foreign table was not rejected: %s %v", out, err)
	}
}

func TestIndependentIPv6GuestInstallerPersistsWithoutOverwritingForeignFile(t *testing.T) {
	tmp := t.TempDir()
	path := func(p string) string { return filepath.Join(tmp, p) }
	for _, p := range []string{"/run/systemd/system", "/etc/systemd/system", "/bin"} {
		if err := os.MkdirAll(path(p), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ip", "systemctl"} {
		if err := os.WriteFile(path("/bin/"+name), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	sandboxed := strings.NewReplacer(
		"/run/systemd/system", path("/run/systemd/system"),
		"/etc/systemd/system", path("/etc/systemd/system"),
		"/usr/local/sbin", path("/usr/local/sbin"),
	).Replace(independentIPv6InstallScript)
	run := func() ([]byte, error) {
		cmd := exec.Command("sh", "-c", sandboxed, "oneclickvirt", "#!/bin/sh\nexit 0", independentIPv6Systemd, independentIPv6OpenRC)
		cmd.Env = append(os.Environ(), "PATH="+path("/bin")+":"+os.Getenv("PATH"))
		return cmd.CombinedOutput()
	}
	for range 2 {
		if out, err := run(); err != nil {
			t.Fatalf("install/retry: %s %v", out, err)
		}
	}
	unit := path("/etc/systemd/system/oneclickvirt-independent-ipv6.service")
	if b, err := os.ReadFile(unit); err != nil || string(b) != independentIPv6Systemd+"\n" {
		t.Fatalf("unit = %q, %v", b, err)
	}
	if err := os.WriteFile(unit, []byte("foreign"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil {
		t.Fatal("overwrote a foreign unit")
	}
	if b, err := os.ReadFile(unit); err != nil || string(b) != "foreign" {
		t.Fatalf("foreign unit changed: %q %v", b, err)
	}
}
