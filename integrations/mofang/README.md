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
2. 在魔方中填入浏览器也能打开的 **OneClickVirt HTTPS 域名和端口**，
   先保存服务器记录，再按下文为该记录设置专用 Token。TLS 校验不可关闭。
   HTTPS 反代需保留公开 Host/scheme 并支持 WebSocket Upgrade。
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
2. 在**魔方服务器**上创建 `/etc/oneclickvirt/mofang-credentials.json`，
   按魔方服务器记录 ID 配置。例如记录 ID 是 **3**：

   ```json
   {
     "3": {
       "origin": "https://panel.example.com",
       "token": "在这里填签发时返回的完整 Token"
     }
   }
   ```

   非 443 端口要写在 `origin` 中。文件必须在网站根目录外，只给 PHP-FPM
   和运行 cron 的服务账号读取权限（例如 `0600`，或 `0640` 加专用读组）。
   无法使用默认路径时，可以在魔方的**服务端 PHP 启动代码**里定义
   `ONECLICKVIRT_MOFANG_CREDENTIALS_FILE` 为另一个受保护文件的绝对路径。
   模块不读取环境变量，不使用魔方的密码字段，也不接受从前端传入的 Token。
   OneClickVirt 存的是 SHA-256 哈希，魔方发请求用原始 Token，不发送数据库哈希。
3. 用「测试连接」校验。如果魔方先测试后保存记录，先创建记录、取得 ID、配好文件
   后再测。换钥时用同一 OneClickVirt 管理员、同一节点签发新 Token，
   用同权限的新文件原子替换旧文件，验证连通后撤销旧 Token。不要将真实 Token
   提交到仓库或粘贴到控制台链接。

## 管理边界

- 魔方管理账务、提交开通和订单暂停；OneClickVirt 负责统计、超额处理和恢复。
  PHP 不再轮询实例列表、不按名称认领实例，也不维护另一套超额处理。
  旧 `oneclickvirt_trafficSweep` 不应再从魔方 cron 单独调用。
- 保留原来 11 个商品配置槽位。这个精简模块提供开通、查询、同步、开关机、
  暂停、解封、续费、删除、套餐更新和控制台。不迁移旧的 NAT/反代自助页、
  节点命令改密或会换实例 ID 的重装流程，相关操作留在 OneClickVirt 管理面板。
  客户机密码由实例生成，只从受此订单和节点限制的独立 `/access` 接口取回，
  写入魔方原有的客户机密码字段；开通状态、控制台链接和日志不会带密码。
- 财务模块的 API 鉴权只用于 PHP 到 OneClickVirt 的 HTTPS 请求。VNC 链接
  只带实例编号，不带管理员令牌、临时票据或密码，实例编号不能授权连接。
- 未收到响应就用同一订单重试；任务失败时先用后台任务编号排查。
  本模块不会自动重新开通失败任务，也不会因短暂找不到记录就判定开通失败。
- 流量修改与规格更新是两次请求。遇到部分成功，按模块返回提示核对，
  同一配置可重试。重新挂接节点账号时应保留提交订单使用的 OneClickVirt
  管理员身份（可以换密码，但不是换管理员 ID）。

## 本地检查

```sh
php -l oneclickvirt.php
php integrations/mofang/tests/module_test.php
```
