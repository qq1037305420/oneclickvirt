package provider

import (
	"context"
	_ "embed"
	"errors"
	"net/netip"
	"strings"
)

//go:embed addon_ipv6_guest.sh
var independentIPv6GuestScript string

//go:embed addon_ipv6_install.sh
var independentIPv6InstallScript string

const independentIPv6Systemd = `[Unit]
Description=OneClickVirt independent IPv6
After=network.target

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/oneclickvirt-independent-ipv6
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target`

const independentIPv6OpenRC = `#!/sbin/openrc-run
description="OneClickVirt independent IPv6"
depend() {
  after networking
}
start() {
  /usr/local/sbin/oneclickvirt-independent-ipv6
}`

func installIndependentIPv6(ctx context.Context, execGuest, nic string, address, gateway netip.Addr, run ipv6Command) error {
	// The only names accepted are our owned current and legacy routed NICs.
	if (nic != LXCIndependentIPv6NIC && nic != "eth1") || !address.Is6() || !gateway.IsLinkLocalUnicast() || gateway.Zone() != "" {
		return errors.New("独立 IPv6 网卡或网关不受支持")
	}
	script := strings.NewReplacer("@NIC@", nic, "@ADDRESS@", address.String(), "@GATEWAY@", gateway.String()).
		Replace(strings.TrimSuffix(independentIPv6GuestScript, "\n"))
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	out, err := run(ctx, execGuest+"sh -c "+quote(independentIPv6InstallScript)+" oneclickvirt "+
		quote(script)+" "+quote(independentIPv6Systemd)+" "+quote(independentIPv6OpenRC))
	if err != nil {
		if strings.Contains(out, "unsupported guest init") {
			return errors.New("容器未运行受支持的 systemd 或 OpenRC，无法持久配置独立 IPv6；地址已保留")
		}
		return errors.New("容器独立 IPv6 地址、路由或启动配置写入失败；地址已保留，请检查容器 iproute2 和已有路由规则")
	}
	return nil
}
