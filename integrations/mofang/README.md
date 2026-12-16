# 魔方财务 OneClickVirt 模块

PHP 源码、模板和 [Provision API](../../docs/provision-api.md) 随同 OneClickVirt
存放。使用新主机订单测试，模块不会认领按旧 API 创建的同名机器。

1. 部署同一版本的 OneClickVirt 后端和 Web 前端。复制这里的整个
   `oneclickvirt/` 目录到魔方当前版本的服务器模块目录（与已有的魔方
   `oneclickvirt` 模块同路径）。沿用魔方自带的 ThinkPHP、Guzzle、加解密函数。
2. 在魔方中填入浏览器也能打开的 **OneClickVirt HTTPS 域名和端口**，
   建议使用专用的节点管理员账户。TLS 校验默认打开，不关闭验证。
   HTTPS 反代需保留公开 Host/scheme 并支持 WebSocket Upgrade。
3. 商品按原有顺序配置节点、镜像、规格、网络和流量。设置非零流量前先确认
   节点开启流量控制，pmacct 正常采集。想沿用旧“自然月双向原始流量”口径，
   节点设为双向、倍率 1、每月 1 日重置；需要超额停机时设为 `stop`。
4. 用新订单开通。定时任务通过 `oneclickvirt_FiveMinuteCron()` 收尾；
   部署仍需把该函数接到魔方现有的 cron 钩子。也可以点「同步状态」。
   用「VNC」操作跳转到 OneClickVirt。管理员用自己的 OneClickVirt 账号登录后，
   在已有控制台里选择 VNC 或节点提供的容器/串口终端。这不是客户免登录入口。

## 管理边界

- 魔方管理账务、提交开通和订单暂停；OneClickVirt 负责统计、超额处理和恢复。
  PHP 不再轮询实例列表、不按名称认领实例，也不维护另一套超额处理。
  旧 `oneclickvirt_trafficSweep` 不应再从魔方 cron 单独调用。
- 保留原来 11 个商品配置槽位。这个精简模块提供开通、查询、同步、开关机、
  暂停、解封、续费、删除、套餐更新和控制台。不迁移旧的 NAT/反代自助页、
  节点命令改密或会换实例 ID 的重装流程，相关操作留在 OneClickVirt 管理面板。
  密码由实例生成，使用既有受保护的实例详情接口同步到魔方加密字段；
  不在 Provision 响应、控制台链接或日志中附带密码。
- 财务模块的 API 鉴权只用于 PHP 到 OneClickVirt 的 HTTPS 请求。VNC 链接
  只带实例编号，不带管理员令牌、临时票据或密码，实例编号不能授权连接。
- 未收到响应就用同一订单重试；任务失败时先用后台任务编号排查。
  本模块不会自动重新开通失败任务，也不会因短暂找不到记录就判定开通失败。
- 流量修改与旧后台规格更新是两次请求。遇到部分成功，按模块返回提示核对，
  同一配置可重试。重新挂接节点账号时应保留提交订单使用的 OneClickVirt
  管理员身份（可以换密码，但不是换管理员 ID）。

## 本地检查

```sh
php -l integrations/mofang/oneclickvirt/oneclickvirt.php
php integrations/mofang/tests/module_test.php
```
