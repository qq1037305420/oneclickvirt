package incus

import (
	"context"
	"errors"
	"oneclickvirt/provider"
)

func (i *IncusProvider) AttachIndependentIPv6(ctx context.Context, instance, address string) error {
	if i.sshClient == nil {
		return errors.New("节点未建立 SSH 连接")
	}
	return provider.AttachLXCIndependentIPv6(ctx, "incus", instance, address, i.sshClient.ExecuteContext)
}
