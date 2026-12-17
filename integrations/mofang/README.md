# 魔方财务 OneClickVirt 模块

完整的 PHP 入口是仓库根目录的 [`oneclickvirt.php`](../../oneclickvirt.php)，
配套模板和测试保存在本目录。使用新主机订单测试，模块不会认领按旧 API
创建的同名机器。后端接口见 [Provision API](../../docs/provision-api.md)。

1. 部署同一版本的 OneClickVirt 后端和 Web 前端。在魔方的服务器模块目录
   下创建或更新 `oneclickvirt/`，把仓库根目录的 `oneclickvirt.php` 和
   本目录下的 [`oneclickvirt/templates/`](oneclickvirt/templates/) 一起复制进去：

   ```text
   oneclickvirt/
   ├── oneclickvirt.php
   └── templates/
       └── info.html
   ```

   沿用魔方自带的 ThinkPHP、Guzzle 和加密函数。测试文件不用复制。
2. 在魔方的服务器配置中填写浏览器也能打开的 **OneClickVirt HTTPS 域名和端口**，
   在同一表单的 **Hash** 字段填入专用 Token，然后点「测试连接」。
   TLS 校验不可关闭。HTTPS 反代需保留公开 Host/scheme 并支持 WebSocket Upgrade。
3. 商品按原有顺序配置节点、镜像、规格、网络和流量。设置非零流量前先确认
   节点开启流量控制，pmacct 正常采集。想沿用旧“自然月双向原始流量”口径，
   节点设为双向、倍率 1、每月 1 日重置；需要超额停机时设为 `stop`。
4. 用新订单开通。定时任务通过 `oneclickvirt_FiveMinuteCron()` 收尾；
   部署仍需把该函数接到魔方现有的 cron 钩子。也可以点「同步状态」。
   用「VNC」操作跳转到 OneClickVirt。管理员用自己的 OneClickVirt 账号登录后，
   在已有控制台里选择 VNC 或节点提供的容器/串口终端。这不是客户免登录入口。

## 设置服务端 Token

1. 用操作员自己的管理员登录会话调用 `POST /api/v1/provision-tokens`，
   例如 JSON `{"name":"mofang","providerId":12,"expireDays":30}`。
   每枚 Token 只绑定一个 OneClickVirt 节点。多节点则创建不同的魔方服务器记录，
   每条记录配对应的 Token。只在创建时显示完整值。
2. 在对应魔方服务器记录的 **Hash**（`servers.hash`）字段填写签发时返回的
   **完整 64 字符原始 Token**，不是 OneClickVirt 数据库里的 SHA-256 哈希。
   密码字段留空；模块不使用账号密码登录，也不需要环境变量或额外配置文件。
   定时任务同样读取该服务器记录的 Hash。不要把 Token 粘贴到控制台链接或日志。
3. 用「测试连接」校验。换钥时用同一 OneClickVirt 管理员、同一节点签发新 Token，
   更新魔方 Hash 并验证连通后再撤销旧 Token。

## 管理边界

- 魔方管理账务、提交开通和订单暂停；OneClickVirt 负责统计、超额处理和恢复。
  PHP 不再轮询实例列表、不按名称认领实例，也不维护另一套超额处理。
  旧 `oneclickvirt_trafficSweep` 不应再从魔方 cron 单独调用。
- 保留原来 11 个商品配置槽位。这个精简模块提供开通、查询、同步、开关机、
  暂停、解封、续费、删除、套餐更新、重置密码和控制台。NAT、IPv6、反代和重装见下节。
  客户机密码由实例生成，只从受此订单和节点限制的独立 `/access` 接口取回，
  写入魔方原有的客户机密码字段；开通状态、控制台链接和日志不会带密码。
- 财务模块的 API 鉴权只用于 PHP 到 OneClickVirt 的 HTTPS 请求。VNC 链接
  只带实例编号，不带管理员令牌、临时票据或密码，实例编号不能授权连接。
- 未收到响应就用同一订单重试；任务失败时先用后台任务编号排查。
  定时任务只对明确失败或取消的开通任务写一条核对备注，不自动补单，也不会把排队、404 或网络异常当作失败。
- 流量修改与规格更新是两次请求。遇到部分成功，按模块返回提示核对，
  同一配置可重试。重新挂接节点账号时应保留提交订单使用的 OneClickVirt
  管理员身份（可以换密码，但不是换管理员 ID）。

## 本地检查

```sh
php -l oneclickvirt.php
php integrations/mofang/tests/module_test.php
```

## 重置实例密码

- 魔方调标准服务器模块入口 `oneclickvirt_CrackPassword($params, $new_pass)`，
  不在 `AllowFunction` 里另注册。参数是实例的新登录密码，不是服务器配置里的 Hash。
  用已经同步到订单、正在运行的实例试。是否能改密取决于节点已有的改密能力。
- 新增 `POST /api/v1/provisions/{provisionId}/password-reset`（JSON 字段 `password`）
  和 `GET /api/v1/provisions/{provisionId}/password-reset/{taskId}`。只接受对应
  操作员和节点签发的 Provision Token。排队返回 HTTP 202；状态响应不含密码。
- 不重装、不换实例 ID。魔方短暂查状态，确认成功且仍是当前密码后才加密写入。
  等待超时不代表失败，也不会写入密码。稍后点「同步状态」，或用同一密码重试。
  密码支持 8–64 个 ASCII 字符：英文字母、数字和 `!@#%^*_.+=?~-`。

## 原版魔方功能兼容

- NAT/IPv6 页保留端口规则列表、逐条新增和删除。IPv6 映射需要实例和节点均为双栈 NAT；纯 IPv6 实例直接使用 IPv6 地址。自动端口不可删除。
  同一实例共用商品的手动端口上限（0 不限）和 UDP 开关。Provision 仅能操作此订单实例上的端口，不允许指定宿主机端口或自定义目标地址。
- 重装仍用魔方原生 `Reinstall`。这会清除实例数据；完成后用「同步状态」更新实例编号、连接信息和新密码。订单的 Provision ID 不变。
- 实例信息和自助改密仍走魔方当前客户会话。只有激活订单的客户页面能取回自己的实例密码。财务侧的服务 Token 不进入浏览器。
- 反向代理保留原有动作；与原版一样，默认不显示客户页签。节点须启用域名绑定并使用 Agent；只支持 HTTP/HTTPS，绑定须先通过 DNS TXT 验证。
  目标地址取自订单实例，不能提交任意目标 IP。不恢复旧版的管理员代登录、任意节点命令或第二套流量停机逻辑。
