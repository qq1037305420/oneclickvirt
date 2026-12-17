package lxd

import (
	"context"
	"errors"
	"oneclickvirt/provider"
)

func (l *LXDProvider) AttachIndependentIPv6(ctx context.Context, instance, address string) error {
	if l.sshClient == nil {
		return errors.New("节点未建立 SSH 连接")
	}
	return provider.AttachLXCIndependentIPv6(ctx, "lxc", instance, address, l.sshClient.ExecuteContext)
}
