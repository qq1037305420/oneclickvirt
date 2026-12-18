package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"oneclickvirt/utils"
)

// IndependentIPv6Provider attaches a durable /128 without modifying existing
// guest devices, port mappings, or the guest's power state.
type IndependentIPv6Provider interface {
	AttachIndependentIPv6(context.Context, string, string) error
}

const addonDevice = "ocv-ipv6"

// LXCIndependentIPv6NIC is reported by the add-on API, not by the old NAT address selectors.
const LXCIndependentIPv6NIC = "ocv6"

var addonGuestName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)
var addonParentName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

type ipv6Command func(context.Context, string) (string, error)

func AttachLXCIndependentIPv6(ctx context.Context, cli, guest, raw string, run ipv6Command) error {
	if (cli != "lxc" && cli != "incus") || !addonGuestName.MatchString(guest) || !utils.IsPublicIPv6(raw) {
		return errors.New("独立 IPv6 实例名称或地址无效")
	}
	address, err := netip.ParseAddr(raw)
	if err != nil || address.Zone() != "" {
		return errors.New("独立 IPv6 地址无效")
	}
	inspect := func() (map[string]map[string]string, error) {
		out, err := run(ctx, cli+" query /1.0/instances/"+guest)
		var target struct {
			Name            string
			Type            string
			Status          string
			ExpandedDevices map[string]map[string]string `json:"expanded_devices"`
		}
		if err != nil || json.Unmarshal([]byte(out), &target) != nil || target.Name != guest ||
			target.Type != "container" || target.Status != "Running" || target.ExpandedDevices == nil {
			return nil, errors.New("节点未确认运行中的目标容器")
		}
		return target.ExpandedDevices, nil
	}
	devices, err := inspect()
	if err != nil {
		return err
	}
	cur, exists := devices[addonDevice]
	nic := LXCIndependentIPv6NIC
	// The first release used eth1. Reconcile that device in place, and give
	// new addons a dedicated name so legacy dual-stack eth1 remains untouched.
	if exists && cur["name"] == "eth1" {
		nic = "eth1"
	}
	var parent string
	if exists {
		parent = cur["parent"]
	} else {
		routes, err := run(ctx, "ip -j -6 route show default")
		if err != nil {
			return errors.New("无法确认节点 IPv6 默认路由")
		}
		addresses, err := run(ctx, "ip -j -6 addr show scope global")
		if err != nil {
			return errors.New("无法读取节点公网 IPv6 前缀")
		}
		selected, err := utils.SelectPublicIPv6InterfaceNetworkJSON(addresses, routes, true)
		if err != nil {
			return errors.New("节点没有可用的 IPv6 上联网卡")
		}
		parent = selected.Interface
		prefix, err := netip.ParsePrefix(selected.Network.CIDR())
		if err != nil || !prefix.Contains(address) || address == prefix.Masked().Addr() {
			return errors.New("地址池地址不在节点的 IPv6 上联前缀内")
		}
	}
	if !addonParentName.MatchString(parent) {
		return errors.New("节点 IPv6 上联网卡无效")
	}
	matches := func(d map[string]string) bool {
		parsed, err := netip.ParseAddr(d["ipv6.address"])
		return err == nil && parsed == address && d["type"] == "nic" && d["nictype"] == "routed" &&
			d["parent"] == parent && d["name"] == nic && d["ipv4.address"] == ""
	}
	if exists && !matches(cur) {
		return errors.New("容器已有冲突的 IPv6 网卡，未覆盖现有配置")
	}
	if !exists {
		for name, d := range devices {
			if name == nic || d["name"] == nic {
				return errors.New("容器已有同名网卡，未覆盖现有配置")
			}
		}
		addrs, addrErr := run(ctx, "LC_ALL=C NO_COLOR=1 ip -j -6 addr show")
		routes, routeErr := run(ctx, "LC_ALL=C NO_COLOR=1 ip -j -6 route show table all")
		reserved, err := utils.ParseHostIPv6Reservations(addrs, routes)
		if addrErr != nil || routeErr != nil {
			return errors.New("无法读取节点占用地址")
		}
		if err != nil || utils.HostIPv6AddressReserved(address.String(), reserved) {
			return errors.New("无法确认该地址未被节点占用")
		}
		// The daemon expects these on the configured parent. Do not modify
		// host-wide settings as a side effect of an individual application.
		for _, knob := range []string{"all/forwarding", parent + "/forwarding", parent + "/proxy_ndp"} {
			out, err := run(ctx, "cat /proc/sys/net/ipv6/conf/"+knob)
			if err != nil || strings.TrimSpace(out) != "1" {
				return errors.New("节点尚未配置 IPv6 转发及 NDP 代理")
			}
		}
		if _, err := run(ctx, cli+" config device add "+guest+" "+addonDevice+
			" nic nictype=routed name="+nic+" parent="+parent+
			" ipv6.address="+address.String()+" ipv4.gateway=none ipv6.gateway=none"); err != nil {
			return errors.New("节点未确认 IPv6 网卡挂载，地址已保留")
		}
		now, err := inspect()
		if err != nil || !matches(now[addonDevice]) {
			return errors.New("节点未确认 IPv6 网卡配置，地址已保留")
		}
		cur = now[addonDevice]
	}
	gateway := netip.MustParseAddr("fe80::1")
	if rawGateway := cur["ipv6.host_address"]; rawGateway != "" {
		var err error
		gateway, err = netip.ParseAddr(rawGateway)
		if err != nil || !gateway.IsLinkLocalUnicast() || gateway.Zone() != "" {
			return errors.New("节点独立 IPv6 网关无效，地址已保留")
		}
	}
	execGuest := cli + " exec " + guest + " -- "
	// LXD's live NIC attach moves the interface, but does not apply liblxc's
	// cold-boot address or gateway configuration. Apply and persist our own.
	if err := installIndependentIPv6(ctx, cli+" exec -T "+guest+" -- ", nic, address, gateway, run); err != nil {
		return err
	}
	for n := 0; n < 5; n++ {
		if verifyIndependentIPv6(ctx, execGuest, nic, address, gateway, run) {
			return nil
		}
		if n < 4 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	return errors.New("容器未确认独立 IPv6 地址和路由，地址已保留")
}

func verifyIndependentIPv6(ctx context.Context, execGuest, nic string, addr, gateway netip.Addr, run ipv6Command) bool {
	out, err := run(ctx, execGuest+"ip -j -6 addr show dev "+nic+" scope global")
	var links []struct {
		IfName   string `json:"ifname"`
		AddrInfo []struct {
			Local     string   `json:"local"`
			PrefixLen int      `json:"prefixlen"`
			Tentative bool     `json:"tentative"`
			DADFailed bool     `json:"dadfailed"`
			Flags     []string `json:"flags"`
		} `json:"addr_info"`
	}
	if err != nil || json.Unmarshal([]byte(out), &links) != nil {
		return false
	}
	for _, link := range links {
		if link.IfName != nic {
			continue
		}
		for _, info := range link.AddrInfo {
			actual, err := netip.ParseAddr(info.Local)
			if err != nil || actual != addr || info.PrefixLen != 128 || info.Tentative || info.DADFailed ||
				containsIPv6Flag(info.Flags, "tentative") || containsIPv6Flag(info.Flags, "dadfailed") {
				continue
			}
			// Do not force oif: that could hide a wrong normal route on eth0.
			out, err := run(ctx, execGuest+"ip -j -6 route get 2606:4700:4700::1111 from "+addr.String())
			var routes []struct {
				Dev     string `json:"dev"`
				Gateway string `json:"gateway"`
			}
			if err != nil || json.Unmarshal([]byte(out), &routes) != nil || len(routes) != 1 {
				return false
			}
			actualGateway, err := netip.ParseAddr(routes[0].Gateway)
			return err == nil && routes[0].Dev == nic && actualGateway == gateway
		}
	}
	return false
}

func containsIPv6Flag(flags []string, flag string) bool {
	for _, s := range flags {
		if s == flag {
			return true
		}
	}
	return false
}
