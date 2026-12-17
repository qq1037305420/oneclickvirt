# 魔方财务 OneClickVirt 模块

可部署的 [`oneclickvirt/`](oneclickvirt/) 目录包含 PHP 入口和模板，测试单独保存在本目录。可以使用新主机服务测试；旧订单只有在商品节点内找到唯一同名实例时才会补写实例 ID。后端接口见 [Provision API](../../docs/provision-api.md)。

1. 部署同一版本的 OneClickVirt 后端和 Web 前端。在魔方的服务器模块目录
   下复制或覆盖整个 [`oneclickvirt/`](oneclickvirt/) 目录：

   ```text
   oneclickvirt/
   ├── oneclickvirt.php
   └── templates/
       ├── info.html
       ├── nat.html
       ├── ipv6.html
       └── proxy.html
   ```

   沿用魔方自带的 ThinkPHP、Guzzle 和加密函数。测试文件不用复制。
2. 在魔方的服务器配置中填写浏览器也能打开的 **OneClickVirt 域名/IP 和端口**，
   在 **Username** 和 **Password** 中填入 OneClickVirt 管理员账号和密码，**Hash 留空**，
   然后点「测试连接」。不勾选 HTTPS 时直接走 HTTP（默认 80），无需证书；
   启用 HTTPS 时默认 443，并正常校验证书。反代控制台需支持 WebSocket Upgrade。
3. 商品按原有顺序配置节点、镜像、规格、网络和流量。设置非零流量前先确认
   节点开启流量控制，pmacct 正常采集。想沿用旧“自然月双向原始流量”口径，
   节点设为双向、倍率 1、每月 1 日重置；需要超额停机时设为 `stop`。
4. 用新订单开通。定时任务通过 `oneclickvirt_FiveMinuteCron()` 收尾；
   部署仍需把该函数接到魔方现有的 cron 钩子。也可以点「同步状态」。
   开通及初次交付用 `host.domain` 和商品节点查询状态，不发送或拼接 `externalRef`。
   已开通服务按 `host.dcimid` 查询状态、信息和流量，并执行电源、删除、重装、改密、套餐、
   NAT/IPv6、反代等操作，不需要开通记录。若 ID 为空或已失效，「同步信息」可按保存的
   `host.domain` 在同节点找唯一同名实例，核对详情后补写 `host.dcimid`。允许多个服务共用 ID；
   重名则报错。按名称补写的响应不带密码，也不通过名称执行删除或改动实例。
   用「VNC」操作跳转到 OneClickVirt。管理员用自己的 OneClickVirt 账号登录后，
   在已有控制台里选择 VNC 或节点提供的容器/串口终端。这不是客户免登录入口。

## 账号密码登录

- 建议给魔方用一个专门管理目标节点的普通管理员账号。模块走现有
  `POST /api/v1/auth/login` 签发登录 JWT，只在当前 PHP 请求/定时任务执行中保留，
  不读环境变量，不写入 URL、共享缓存或日志。无需手工创建服务 Token。
- 登录沿用面板原有校验和限流。如果面板要求交互验证码，无人值守登录会失败；
  模块不会绕过验证码。HTTP 会明文传输管理员密码和会话，仅用于可信内网或加密隧道。
- 已创建的订单按原管理员 ID 查询。已有对接应使用原签发 Token 的管理员账号，
  改密码不影响订单归属，但换管理员身份会查不到旧订单。

## 管理边界

- 魔方管理账务、提交开通和订单暂停；OneClickVirt 负责统计、超额处理和恢复。
  PHP 不再定时扫描实例列表，也不维护另一套超额处理。已保存的 ID 无法使用时才检查同名实例。
  旧 `oneclickvirt_trafficSweep` 不应再从魔方 cron 单独调用。
- 保留原来 11 个商品配置槽位。这个精简模块提供开通、查询、同步、开关机、
  暂停、解封、续费、删除、套餐更新、重置密码和控制台。NAT、IPv6、反代和重装见下节。
  改密后只从按实例 ID 和节点鉴权的 `/access` 核对当前客户机密码，再写入魔方原有密码字段。
  开通状态、控制台链接和日志不会带密码。
- 财务模块的 API 鉴权只用于 PHP 到 OneClickVirt 的服务端请求。VNC 链接
  只带实例编号，不带管理员令牌、临时票据或密码，实例编号不能授权连接。
- 未收到响应就用同一订单重试；任务失败时先用后台任务编号排查。
  定时任务记录明确的开通失败、取消或交付受阻原因，不自动补单，也不会把排队、404 或网络异常当作开通失败。
- 流量修改与规格更新是两次请求。遇到部分成功，按模块返回提示核对，
  同一配置可重试。重新挂接节点账号时应保留提交订单使用的 OneClickVirt
  管理员身份（可以换密码，但不是换管理员 ID）。

## 本地检查

```sh
php -l integrations/mofang/oneclickvirt/oneclickvirt.php
php integrations/mofang/tests/module_test.php
node integrations/mofang/tests/templates_test.cjs
```

## 重置实例密码

- 魔方调标准服务器模块入口 `oneclickvirt_CrackPassword($params, $new_pass)`，
  不在 `AllowFunction` 里另注册。参数是实例的新登录密码，不是服务器配置里的 Hash。
  用已经同步到订单、正在运行的实例试。是否能改密取决于节点已有的改密能力。
- 魔方改密走 `POST /api/v1/provisions/instances/{instanceId}/password-reset`（JSON 字段 `password`）
  和 `GET /api/v1/provisions/instances/{instanceId}/password-reset/{taskId}`。服务端校验节点权限；
  只有提交该任务的账号可以读它的状态。排队返回 HTTP 202；状态响应不含密码。
- 不重装、不换实例 ID。魔方短暂查状态，确认成功且仍是当前密码后才加密写入。
  等待超时不代表失败，也不会写入密码。稍后点「同步状态」，或用同一密码重试。
  密码支持 8–64 个 ASCII 字符：英文字母、数字和 `!@#%^*_.+=?~-`。

## 原版魔方功能兼容

- NAT/IPv6 页保留端口规则列表、逐条新增和删除。IPv6 映射需要实例和节点均为双栈 NAT；纯 IPv6 实例直接使用 IPv6 地址。自动端口不可删除。
  同一实例共用商品的手动端口上限（0 不限）和 UDP 开关。Provision 仅能操作此订单实例上的端口，不允许指定宿主机端口或自定义目标地址。
- 重装仍用魔方原生 `Reinstall`。这会清除实例数据；完成后用「同步状态」更新实例 ID，再打开实例信息查看连接信息。若原来有关联的 Provision 记录，重装也会保留其关联。
- 实例信息和自助改密仍走魔方当前客户会话。只有激活订单的客户页面能取回自己的实例密码。财务侧的登录 JWT 不会返回给浏览器。
- 反向代理保留原有动作；与原版一样，默认不显示客户页签。节点须启用域名绑定并使用 Agent；只支持 HTTP/HTTPS，绑定须先通过 DNS TXT 验证。
  目标地址取自订单实例，不能提交任意目标 IP。不恢复旧版的管理员代登录、任意节点命令或第二套流量停机逻辑。
