<?php
/** 魔方财务服务器模块。按订单保存的 domain 和商品节点精确查找实例。 */
use GuzzleHttp\Client;
use think\Db;

function oneclickvirt_MetaData()
{
    return ['DisplayName' => 'OneClickVirt 实例开通', 'APIVersion' => 'v1.0.0'];
}

function oneclickvirt_ConfigOptions()
{
    // 魔方以 config_optionN 存储，不能移动槽位，包括保留的 9、10。
    $fields = [
        'provider_id' => ['节点 ID', '1'], 'image' => ['镜像', ''],
        'cpus' => ['CPU 核数', '1'], 'memory' => ['内存 (MiB)', '512'],
        'disk' => ['硬盘 (GiB)', '10'], 'bandwidth' => ['带宽 (Mbps)', '100'],
        'instance_type' => ['实例类型', 'container', ['container' => '容器', 'vm' => '虚拟机']],
        'network_type' => ['网络类型', 'nat_ipv4', [
            'nat_ipv4' => 'NAT IPv4', 'nat_ipv4_ipv6' => 'NAT IPv4（IPv6 按需申请）',
            'dedicated_ipv4' => '独立 IPv4', 'dedicated_ipv4_ipv6' => '独立 IPv4（IPv6 按需申请）',
            'ipv6_only' => '仅 IPv6', 'no_port_mapping' => '无端口映射',
        ]],
        'nat_limit' => ['端口规则上限', '5'],
        'udp_enabled' => ['UDP 转发', 'false', ['false' => '禁用', 'true' => '启用']],
        'traffic' => ['每周期流量 (GiB)，0 为不限', '100'],
    ];
    $options = [];
    foreach ($fields as $key => $field) {
        $options[$key] = ['name' => $field[0], 'default' => $field[1], 'key' => $key,
            'type' => isset($field[2]) ? 'dropdown' : 'text'];
        if (isset($field[2])) {
            $options[$key]['options'] = $field[2];
        }
    }
    return $options;
}

function oneclickvirt_origin($params)
{
    $host = trim((string) ($params['server_ip'] ?? ''), '[]');
    $ipv6 = filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6);
    if (!$ipv6 && !preg_match('/^[a-z0-9][a-z0-9.-]*$/iD', $host)) {
        throw new InvalidArgumentException('请填写 OneClickVirt 面板的域名或 IP，不含路径。');
    }
    $secure = in_array($params['secure'] ?? false, [true, 1, '1', 'on', 'yes', 'true'], true);
    $port = (int) ($params['port'] ?? 0) ?: ($secure ? 443 : 80);
    if ($port < 1 || $port > 65535) {
        throw new InvalidArgumentException('无效的面板端口。');
    }
    return ($secure ? 'https://' : 'http://') . ($ipv6 ? '[' . $host . ']' : $host) . ':' . $port;
}

function oneclickvirt_serverId($params)
{
    $host = (int) ($params['hostid'] ?? 0);
    $server = (int) ($params['serverid'] ?? 0);
    if ($server < 1 && $host > 0) {
        $server = (int) Db::name('host')->where('id', $host)->value('serverid');
    }
    return $server > 0 ? $server : ($host === 0 ? (int) ($params['id'] ?? 0) : 0);
}

function oneclickvirt_login($client, $params, $origin)
{
    // Keep admin sessions only in this PHP execution, not in files, shared cache or URLs.
    static $sessions = [];
    $name = trim((string) ($params['server_username'] ?? ''));
    $password = (string) ($params['server_password'] ?? '');
    if ($name === '' || $password === '') {
        return ['code' => 401, 'msg' => '请填写魔方服务器配置里的 OneClickVirt 用户名和密码。'];
    }
    $key = hash('sha256', serialize([$origin, (int) ($params['serverid'] ?? $params['id'] ?? 0), $name, $password]));
    if (($sessions[$key]['until'] ?? 0) > time()) {
        return ['code' => 200, 'data' => ['token' => $sessions[$key]['token']]];
    }
    $response = $client->request('POST', '/api/v1/auth/login', [
        'headers' => ['Accept' => 'application/json'],
        'json' => ['username' => $name, 'password' => $password,
            'loginType' => 'username', 'userType' => 'admin'],
    ]);
    $body = json_decode((string) $response->getBody(), true);
    $token = $body['data']['token'] ?? null;
    if ((int) $response->getStatusCode() !== 200 || !oneclickvirt_ok($body ?? []) ||
        !is_string($token) || !preg_match('/^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/D', $token)) {
        return ['code' => 401, 'msg' => 'OneClickVirt 登录失败，请检查账号密码及面板是否要求验证码。'];
    }
    $sessions[$key] = ['token' => $token, 'until' => time() + 60];
    return ['code' => 200, 'data' => ['token' => $token]];
}

function oneclickvirt_request($params, $method, $path, $options = [])
{
    $instanceRead = $method === 'GET' && (
        preg_match('~^/api/v1/admin/instances/[1-9][0-9]*$~D', $path) ||
        $path === '/api/v1/admin/instances' ||
        $path === '/api/v1/admin/traffic/instances'
    );
    if (!$instanceRead && !preg_match('~^/api/v1/provisions(?:/[a-zA-Z0-9-]+)*$~D', $path)) {
        return ['code' => 403, 'msg' => '魔方模块不允许调用此接口。'];
    }
    try {
        $origin = oneclickvirt_origin($params);
        $client = new Client(['base_uri' => $origin, 'timeout' => 15, 'connect_timeout' => 5,
            'verify' => true, 'allow_redirects' => false, 'http_errors' => false]);
        $login = oneclickvirt_login($client, $params, $origin);
        if (!oneclickvirt_ok($login)) {
            return $login;
        }
        $options['headers']['Accept'] = 'application/json';
        $options['headers']['Authorization'] = 'Bearer ' . $login['data']['token'];
        $response = $client->request($method, $path, $options);
        $data = json_decode((string) $response->getBody(), true);
        return is_array($data) ? $data : ['code' => 502, 'msg' => 'OneClickVirt 返回了无效响应。'];
    } catch (InvalidArgumentException $e) {
        return ['code' => 400, 'msg' => 'OneClickVirt 地址或端口无效。'];
    } catch (\Exception $e) {
        // 不输出 Guzzle 请求、应答、凭证或密码。
        return ['code' => 503, 'msg' => '无法连接 OneClickVirt，请检查地址和网络；如选用 HTTPS，也请检查证书。'];
    }
}

function oneclickvirt_ok($res)
{
    return (int) ($res['code'] ?? 0) === 200;
}

function oneclickvirt_reply($success, $msg)
{
    return ['status' => $success ? 'success' : 'error', 'msg' => $msg];
}

// Translate at the module boundary. Keep machine-readable status and error
// codes unchanged so Magic Finance and Provision can still reconcile orders.
function oneclickvirt_statusText($status)
{
    $labels = [
        'active'=>'已激活', 'pending'=>'待开通', 'suspended'=>'已暂停', 'terminated'=>'已终止',
        'cancelled'=>'已取消', 'canceled'=>'已取消', 'fraud'=>'风控拦截', 'completed'=>'已完成',
        'running'=>'运行中', 'stopped'=>'已关机', 'starting'=>'启动中', 'stopping'=>'关机中',
        'restarting'=>'重启中', 'rebuilding'=>'重装中', 'creating'=>'创建中', 'resetting'=>'重置中',
        'deleting'=>'删除中', 'deleted'=>'已删除', 'failed'=>'失败', 'error'=>'异常',
        'queued'=>'排队中', 'processing'=>'处理中', 'succeeded'=>'已完成', 'unknown'=>'状态待确认',
    ];
    $key = strtolower(trim((string) $status));
    return $key === '' ? '暂无状态' : ($labels[$key] ?? '状态待确认');
}

function oneclickvirt_networkText($network)
{
    $labels = [
        'nat_ipv4'=>'NAT IPv4', 'nat_ipv4_ipv6'=>'NAT IPv4 + IPv6',
        'dedicated_ipv4'=>'独立 IPv4', 'dedicated_ipv4_ipv6'=>'独立 IPv4 + IPv6',
        'ipv6_only'=>'仅 IPv6', 'no_port_mapping'=>'无端口映射',
    ];
    return $labels[strtolower(trim((string) $network))] ?? '网络类型待确认';
}

function oneclickvirt_message($response, $fallback)
{
    $failure = $response['data']['error'] ?? [];
    $code = (string) ($response['errorCode'] ?? $failure['code'] ?? '');
    $labels = [
        'INVALID_PROVISION'=>'开通或操作参数无效，请核对设置。',
        'PROVISION_CONFLICT'=>'已有开通请求或同节点存在重名实例，请核对后再操作。',
        'PROVISION_NOT_FOUND'=>'在指定节点找不到与订单 domain 对应的开通记录。',
        'TRAFFIC_LOCKED'=>'实例或节点已受流量限制，暂不能启动或重启。',
        'PASSWORD_RESET_BUSY'=>'实例须处于运行状态，且没有其他待处理操作，才能重置密码。',
        'PORT_QUOTA'=>'手动端口规则已达套餐上限。',
        'PORT_OPERATION'=>'节点暂未接受端口操作，请稍后刷新规则确认。',
        'INSTANCE_NOT_READY'=>'实例尚未就绪，请稍后重试。',
        'METERING_DISABLED'=>'节点未启用流量计量。请先在节点启用计量，或在确实不设限时把商品流量填 0 再重试。',
        'PROVIDER_REJECTED'=>'节点不支持当前实例配置，请检查镜像、规格和网络。',
        'PROVISION_UNAVAILABLE'=>'请求未确认，请用同一订单重试，不要重复开通。',
        'PROVISION_ERROR'=>'主控暂时无法处理请求，请在 OneClickVirt 后台查看任务。',
        'TASK_UNAVAILABLE'=>'找不到开通任务，请在后台核对后再操作。',
        'RESULT_UNAVAILABLE'=>'任务未返回实例编号，请先在后台核对。',
        'PROVISION_FAILED'=>'开通失败，请先在后台查看任务详情。',
        'PROVISION_CANCELLED'=>'开通已取消。',
        'PROVISION_TIMEOUT'=>'开通超时，请先核对任务状态，不要重复开通。',
        'STATUS_UNAVAILABLE'=>'开通状态无法确认，请在后台核对任务。',
    ];
    if (isset($labels[$code])) {
        return $labels[$code];
    }
    foreach ([$failure['message'] ?? null, $response['msg'] ?? null, $response['message'] ?? null] as $message) {
        // Keep existing Chinese business messages, but do not echo untranslated
        // failures or an HTML error page into the module's UI.
        if (is_string($message) && preg_match('/\p{Han}/u', $message) && $message === strip_tags($message)) {
            return $message;
        }
    }
    $auth = [401=>'鉴权失败，请检查魔方服务器配置里的账号和密码。', 403=>'当前账号没有执行此操作的权限。'];
    return $auth[(int) ($response['code'] ?? 0)] ?? $fallback;
}

function oneclickvirt_target($params, $checkDuplicateDomain = true)
{
    $host = (int) ($params['hostid'] ?? 0);
    $server = oneclickvirt_serverId($params);
    $provider = (int) ($params['configoptions']['provider_id'] ?? $params['product_provider_id'] ?? 0);
    if ($host < 1 || $server < 1 || $provider < 1) {
        return ['code' => 400, 'msg' => '缺少魔方订单、服务器或商品节点 ID。'];
    }
    $row = Db::name('host')->where('id', $host)->where('serverid', $server)
        ->field('domain,domainstatus,dcimid')->find();
    $domain = (string) ($row['domain'] ?? '');
    if (!preg_match('/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/D', $domain)) {
        return ['code' => 400, 'msg' => '订单没有有效的 domain，无法查找实例。'];
    }
    if ($checkDuplicateDomain && Db::name('host')->where('serverid', $server)->where('domain', $domain)
        ->where('id', '<>', $host)->field('id')->find()) {
        return ['code' => 409, 'errorCode' => 'DOMAIN_AMBIGUOUS', 'msg' => '同一魔方服务器有多个订单使用此 domain。'];
    }
    return ['code' => 200, 'data' => ['domain' => $domain, 'providerId' => $provider,
        'hostId' => $host, 'serverId' => $server, 'row' => $row]];
}

function oneclickvirt_provision($params)
{
    $target = oneclickvirt_target($params);
    if (!oneclickvirt_ok($target)) {
        return $target;
    }
    $target = $target['data'];
    $result = oneclickvirt_request($params, 'GET', '/api/v1/provisions/by-domain', [
        'query' => ['providerId' => $target['providerId'], 'domain' => $target['domain']],
    ]);
    if ((int) ($result['code'] ?? 0) === 404 && ($result['msg'] ?? '') === 'API endpoint not found') {
        return ['code' => 503, 'errorCode' => 'PROVISION_ROUTE_MISSING',
            'msg' => '当前地址的 OneClickVirt 不支持 domain 查询，请确认新版主控已启动、反代指向正确端口。'];
    }
    if (oneclickvirt_ok($result)) {
        $data = $result['data'] ?? [];
        $instance = $data['instance'] ?? null;
        if (($data['domain'] ?? '') !== $target['domain'] || ($instance !== null
            && (($instance['name'] ?? '') !== $target['domain']
                || (int) ($instance['providerId'] ?? 0) !== $target['providerId']
                || (int) ($instance['id'] ?? 0) !== (int) ($data['instanceId'] ?? 0)))) {
            return oneclickvirt_boundFailure('查询返回的实例与订单 domain 或商品节点不匹配。');
        }
        oneclickvirt_rememberPendingInstance($target, $result);
    }
    return $result;
}

function oneclickvirt_rememberPendingInstance($target, $result)
{
    $data = $result['data'] ?? [];
    $id = (int) ($data['instanceId'] ?? 0);
    $state = $data['status'] ?? '';
    $usable = in_array($state, ['queued', 'running', 'succeeded'], true)
        || ($state === 'unknown' && ($data['error']['code'] ?? '') === 'TASK_UNAVAILABLE');
    if ($id < 1 || !oneclickvirt_ok($result) || !$usable) {
        return;
    }
    $host = $target['hostId'];
    $server = $target['serverId'];
    $row = $target['row'];
    if (($row['domainstatus'] ?? '') !== 'Pending' || (int) ($row['dcimid'] ?? 0) !== 0) {
        return;
    }
    $query = Db::name('host')->where('id', $host)->where('serverid', $server)
        ->where('domain', $target['domain'])->where('domainstatus', 'Pending');
    // Compare-and-set: never change a binding already established by another poll.
    if (($row['dcimid'] ?? null) === null) {
        $query->whereNull('dcimid');
    } else {
        $query->where('dcimid', 0);
    }
    $query->update(['dcimid' => $id]); // No status, credentials or connection-field writes.
}

// Find a unique exact legacy name on the configured provider. Verify its
// details again by ID before writing the current order.
function oneclickvirt_legacyDomainMatch($params, $row, $provider)
{
    $name = (string) ($row['domain'] ?? '');
    if (!preg_match('/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/D', $name)) {
        return oneclickvirt_boundFailure('此订单没有有效的 domain，无法查询旧实例。');
    }
    $matches = [];
    $pageSize = 100;
    for ($page = 1; ; $page++) {
        $result = oneclickvirt_request($params, 'GET', '/api/v1/admin/instances', [
            'query' => ['name' => $name, 'page' => $page, 'pageSize' => $pageSize],
        ]);
        if (!oneclickvirt_ok($result)) {
            return oneclickvirt_boundFailure(oneclickvirt_message($result, '无法按 domain 查询旧实例。'));
        }
        $data = $result['data'] ?? [];
        if (!is_array($data['list'] ?? null) || !isset($data['total']) || !is_numeric($data['total'])
            || (int) $data['total'] > 1000) {
            return oneclickvirt_boundFailure('搜索结果过多或不完整，无法确认唯一实例。');
        }
        foreach ($data['list'] as $instance) {
            $id = (int) ($instance['id'] ?? 0);
            if ($id > 0 && ($instance['name'] ?? '') === $name && (int) ($instance['providerId'] ?? 0) === $provider) {
                $matches[$id] = $id;
            }
        }
        if (count($matches) > 1) {
            return oneclickvirt_boundFailure('商品绑定节点有多个同名实例，未读取任何实例。');
        }
        if ($page * $pageSize >= (int) $data['total']) {
            break;
        }
        if (count($data['list']) !== $pageSize) {
            return oneclickvirt_boundFailure('搜索结果不完整，无法确认唯一实例。');
        }
    }
    if (!$matches) {
        return oneclickvirt_boundFailure('商品绑定节点没有与订单 domain 完全同名的实例。');
    }
    $id = reset($matches);
    return ['code' => 200, 'data' => ['id' => $id, 'name' => $name]];
}

function oneclickvirt_boundFailure($message)
{
    return ['code' => 409, 'errorCode' => 'BOUND_INSTANCE_MISMATCH', 'msg' => $message];
}

// dcimid is the OneClickVirt instance primary key saved after initial sync.
// Use the server-side order row, never an ID supplied by the customer.
function oneclickvirt_boundInstance($params, $includeGuestPassword = false, $recoverMissing = false, $allowMismatchedNodeRead = false)
{
    $host = (int) ($params['hostid'] ?? 0);
    $server = oneclickvirt_serverId($params);
    $provider = (int) ($params['configoptions']['provider_id'] ?? 0);
    if ($host < 1 || $server < 1 || (!$allowMismatchedNodeRead && $provider < 1)) {
        return null;
    }
    $row = Db::name('host')->where('id', $host)->where('serverid', $server)
        ->field('dcimid,domainstatus,domain')->find();
    $state = $row['domainstatus'] ?? '';
    if (!$row || $state === 'Pending') {
        // An early dcimid says the row exists, not that provisioning succeeded.
        return null;
    }
    if (!in_array($state, ['Active', 'Suspended'], true)) {
        return oneclickvirt_boundFailure('当前主机服务不可读取实例信息。');
    }
    $id = (int) ($row['dcimid'] ?? 0);
    $result = $id > 0 ? oneclickvirt_request($params, 'GET', '/api/v1/admin/instances/' . $id) : null;
    $legacyName = null;
    if ($recoverMissing && $provider > 0 && ($result === null || (int) ($result['code'] ?? 0) === 404)) {
        // Only recovery uses a name. A valid dcimid never requires Provision.
        $target = oneclickvirt_target($params);
        if (!oneclickvirt_ok($target)) {
            return oneclickvirt_boundFailure($target['msg']);
        }
        if (($target['data']['domain'] ?? '') !== ($row['domain'] ?? '')) {
            return oneclickvirt_boundFailure('主机服务的 domain 已变化，请重新同步。');
        }
        $match = oneclickvirt_legacyDomainMatch($params, $row, $provider);
        if (!oneclickvirt_ok($match)) {
            return $match;
        }
        $newID = $match['data']['id'];
        if ($newID === $id) {
            return oneclickvirt_boundFailure('节点列表中找到该实例，但按实例 ID 无法读取详情，请核对主控地址和账号权限。');
        }
        $id = $newID;
        $legacyName = $match['data']['name'];
        $result = oneclickvirt_request($params, 'GET', '/api/v1/admin/instances/' . $id);
    }
    if ($result === null) {
        return null;
    }
    if (!oneclickvirt_ok($result)) {
        if ($recoverMissing || $legacyName !== null) {
            return oneclickvirt_boundFailure((int) ($result['code'] ?? 0) === 404
                ? '找到了实例编号，但主控未返回实例详情。实例可能已删除，或当前魔方账号看不到此实例。'
                : oneclickvirt_message($result, '未能按实例 ID 读取信息，请稍后重试。'));
        }
        return $result;
    }
    $instance = $result['data'] ?? [];
    $nodeMismatch = $provider < 1 || (int) ($instance['providerId'] ?? 0) !== $provider;
    if ((int) ($instance['id'] ?? 0) !== $id
        || ($nodeMismatch && (!$allowMismatchedNodeRead || $legacyName !== null))
        || ($legacyName !== null && ($instance['name'] ?? '') !== $legacyName)) {
        return ['code' => 409, 'errorCode' => 'BOUND_INSTANCE_MISMATCH', 'msg' => '已绑定实例和商品节点不匹配，请核对订单配置。'];
    }
    $bindingSynced = $legacyName !== null;
    if ($bindingSynced) {
        $previousID = $row['dcimid'] ?? null;
        $domain = (string) ($row['domain'] ?? '');
        $query = Db::name('host')->where('id', $host)->where('serverid', $server)
            ->where('domain', $domain)->where('domainstatus', $state);
        if ($previousID === null) {
            $query->whereNull('dcimid');
        } else {
            $query->where('dcimid', (int) $previousID);
        }
        if (!$query->update(['dcimid' => $id])) {
            // If the order changed meanwhile, never overwrite its new binding.
            $current = Db::name('host')->where('id', $host)->where('serverid', $server)
                ->where('domain', $domain)->where('domainstatus', $state)->field('dcimid')->find();
            if ((int) ($current['dcimid'] ?? 0) !== $id) {
                return oneclickvirt_boundFailure('订单绑定已变化，请重新拉取实例信息。');
            }
        }
    }
    // Never send administrator or node credentials back to Magic Finance clients.
    // A configured node mismatch is allowed solely for display of an
    // already-bound ID. Only show its guest password if the saved name also
    // matches; the mismatch never authorizes updates or a new binding.
    $sameDomain = !empty($row['domain']) && ($instance['name'] ?? '') === $row['domain'];
    $instance = array_intersect_key($instance, array_fill_keys([
        'id', 'name', 'providerId', 'status', 'publicIP', 'privateIP', 'publicIPv6', 'ipv6Address',
        'networkType', 'sshHost', 'sshPort', 'username', 'maxTraffic',
    ], true)) + ['guestPassword' => $legacyName === null && (!$nodeMismatch || $sameDomain) && $includeGuestPassword && $state === 'Active'
        && ($params['domainstatus'] ?? '') === 'Active' ? (string) ($result['data']['password'] ?? '') : ''];
    return ['code' => 200, 'data' => $instance, 'bindingSynced' => $bindingSynced, 'nodeMismatch' => $nodeMismatch];
}

function oneclickvirt_boundTraffic($params, $instance, $nodeMismatch = false)
{
    if ($nodeMismatch) {
        // The detail endpoint already authenticated this exact saved ID. The
        // actual provider/name may be used for this GET only, not operations.
        $params['configoptions']['provider_id'] = (int) ($instance['providerId'] ?? 0);
    }
    $target = oneclickvirt_instanceTarget($params, true);
    if (!oneclickvirt_ok($target) || (int) ($instance['id'] ?? 0) !== $target['data']['instanceId']) {
        return ['limitMB' => $instance['maxTraffic'] ?? null];
    }
    $scope = $target['data'];
    if ($nodeMismatch) {
        $name = (string) ($instance['name'] ?? '');
        if (!preg_match('/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/D', $name)) {
            return ['limitMB' => $instance['maxTraffic'] ?? null];
        }
        $scope['domain'] = $name;
    }
    $res = oneclickvirt_directRequest($params, $scope, 'GET', '/traffic');
    return oneclickvirt_ok($res) ? ($res['data'] ?? []) : ['limitMB' => $instance['maxTraffic'] ?? null];
}

function oneclickvirt_quota($params)
{
    $gb = $params['configoptions']['traffic'] ?? 100;
    if (!is_numeric($gb) || !is_finite((float) $gb) || $gb < 0 || $gb > 1073741824) {
        throw new InvalidArgumentException('流量必须是有效的非负 GiB 数。');
    }
    return $gb == 0 ? 0 : (int) ceil($gb * 1024);
}

function oneclickvirt_CreateAccount($params)
{
    $context = oneclickvirt_target($params);
    if (!oneclickvirt_ok($context)) {
        return oneclickvirt_reply(false, $context['msg']);
    }
    $target = $context['data'];
    $cfg = $params['configoptions'] ?? [];
    if (empty($cfg['image'])) {
        return oneclickvirt_reply(false, '缺少有效的镜像。');
    }
    // Reuse orders created by earlier module versions; 409 and network
    // failures must not lead to a fresh create attempt.
    $existing = oneclickvirt_provision($params);
    if (oneclickvirt_ok($existing)) {
        $accepted = in_array($existing['data']['status'] ?? '', ['queued', 'running', 'succeeded'], true);
        return oneclickvirt_reply($accepted, $accepted ? '已有开通请求，完成后会同步实例。'
            : oneclickvirt_message($existing, '已有开通记录，请先核对原任务。'));
    }
    if ((int) ($existing['code'] ?? 0) !== 404) {
        return oneclickvirt_reply(false, oneclickvirt_message($existing, '暂无法确认是否已经开通。'));
    }
    try {
        $quota = oneclickvirt_quota($params);
    } catch (InvalidArgumentException $e) {
        return oneclickvirt_reply(false, $e->getMessage());
    }
    $network = $cfg['network_type'] ?? 'nat_ipv4';
    // For IPv4-capable products IPv6 is an add-on, not part of creation.
    // An explicitly IPv6-only product still needs IPv6 to function.
    $ipv4AtCreation = ['nat_ipv4_ipv6' => 'nat_ipv4', 'dedicated_ipv4_ipv6' => 'dedicated_ipv4'];
    $network = $ipv4AtCreation[$network] ?? $network;
    $res = oneclickvirt_request($params, 'POST', '/api/v1/provisions', [
        'headers' => ['Idempotency-Key' => hash('sha256', json_encode([$target['serverId'], $target['hostId']]))],
        'json' => [
            'name' => $target['domain'], 'provider_id' => $target['providerId'],
            'image' => (string) $cfg['image'], 'cpu' => (int) ($cfg['cpus'] ?? 1),
            'memory' => (int) ($cfg['memory'] ?? 512), 'disk' => (int) ($cfg['disk'] ?? 10),
            'bandwidth' => (int) ($cfg['bandwidth'] ?? 100),
            'instance_type' => $cfg['instance_type'] ?? 'container',
            'network_type' => $network, 'trafficLimitMB' => $quota,
        ],
    ]);
    if (!oneclickvirt_ok($res)) {
        return oneclickvirt_reply(false, oneclickvirt_message($res, '开通请求未确认，请用同一订单重试。'));
    }
    oneclickvirt_rememberPendingInstance($target, $res);
    $status = $res['data']['status'] ?? '';
    $accepted = in_array($status, ['queued', 'running', 'succeeded'], true);
    return oneclickvirt_reply($accepted, $accepted ? '开通请求已受理，完成后会同步实例。'
        : oneclickvirt_message($res, '开通状态待后台核对。'));
}

function oneclickvirt_live($result)
{
    return oneclickvirt_ok($result) && ($result['data']['status'] ?? '') === 'succeeded' &&
        (int) ($result['data']['instanceId'] ?? 0) > 0 && !empty($result['data']['instance']);
}

function oneclickvirt_activationIssue($issue)
{
    $messages = [
        'not-running' => '实例已创建，但尚未运行，订单暂未激活。',
        'access-denied' => '实例已创建，但魔方无权读取实例凭据，请检查服务器账号权限。',
        'access-unavailable' => '实例已创建，但暂时无法读取实例凭据，稍后会重试。',
        'credentials-missing' => '实例已创建，但未返回有效的登录密码，订单暂未激活。',
        'order-changed' => '魔方订单或服务器绑定已变化，未写入实例资料。',
        'save-failed' => '实例已创建，但魔方暂时无法保存实例资料，稍后会重试。',
    ];
    return oneclickvirt_reply(false, $messages[$issue]) + ['activationIssue' => $issue];
}

function oneclickvirt_syncResult($params, $res)
{
    if (!oneclickvirt_live($res)) {
        $state = $res['data']['status'] ?? '';
        return oneclickvirt_reply(false, in_array($state, ['queued','running'], true)
            ? '实例仍在开通中。' : oneclickvirt_message($res, '暂无可同步实例。'));
    }
    $instance = $res['data']['instance'];
    $id = (int) $res['data']['instanceId'];
    $context = oneclickvirt_target($params);
    $target = $context['data'] ?? [];
    if (!oneclickvirt_ok($context) || ($res['data']['domain'] ?? '') !== ($target['domain'] ?? '')
        || ($instance['name'] ?? '') !== $target['domain']
        || (int) ($instance['providerId'] ?? 0) !== $target['providerId']
        || (int) ($instance['id'] ?? 0) !== $id) {
        return oneclickvirt_activationIssue('order-changed');
    }
    $hostId = $target['hostId'];
    $serverId = $target['serverId'];
    try {
        $row = Db::name('host')->where('id', $hostId)->where('serverid', $serverId)
            ->where('domain', $target['domain'])->field('domainstatus')->find();
        $state = $row['domainstatus'] ?? '';
        if (!in_array($state, ['Pending', 'Active', 'Suspended'], true)) {
            return oneclickvirt_activationIssue('order-changed');
        }
        if ($state === 'Pending' && ($instance['status'] ?? '') !== 'running') {
            return oneclickvirt_activationIssue('not-running');
        }

        $detail = oneclickvirt_request($params, 'GET', '/api/v1/provisions/' . $res['data']['provisionId'] . '/access');
        if (!oneclickvirt_ok($detail)) {
            return oneclickvirt_activationIssue(in_array((int) ($detail['code'] ?? 0), [401, 403], true)
                ? 'access-denied' : 'access-unavailable');
        }
        $password = $detail['data']['password'] ?? null;
        if (!is_string($password) || $password === '') {
            return oneclickvirt_activationIssue('credentials-missing');
        }
        $fields = [
            'dcimid' => $id, 'username' => (string) ($instance['username'] ?? ''),
            'dedicatedip' => oneclickvirt_customerIPv4($instance),
            'assignedips' => (string) ($instance['publicIPv6'] ?? ''), 'port' => (int) ($instance['sshPort'] ?? 0),
            'password' => cmf_encrypt($password),
        ];
        if (!is_string($fields['password']) || $fields['password'] === '') {
            return oneclickvirt_activationIssue('save-failed');
        }
        if ($state === 'Pending') {
            // Write the encrypted credential and activation in a single guarded update.
            $fields['domainstatus'] = 'Active';
        }
        $updated = Db::name('host')->where('id', $hostId)->where('serverid', $serverId)
            ->where('domain', $target['domain'])->where('domainstatus', $state)->update($fields);
        if ($updated === false) {
            return oneclickvirt_activationIssue('save-failed');
        }
        if ($state === 'Pending' && !$updated) {
            return oneclickvirt_activationIssue('order-changed');
        }
    } catch (\Exception $e) {
        return oneclickvirt_activationIssue('save-failed');
    }
    return oneclickvirt_reply(true, '实例信息已同步。');
}

// Use the existing instance SSH address when it overrides NAT access.
function oneclickvirt_customerIPv4($instance)
{
    $ssh = $instance['sshHost'] ?? '';
    if (in_array($instance['networkType'] ?? '', ['nat_ipv4', 'nat_ipv4_ipv6'], true)
        && is_string($ssh) && filter_var($ssh, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4 | FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE) !== false) {
        return $ssh;
    }
    return ($instance['publicIP'] ?? '') ?: ($instance['privateIP'] ?? '');
}

function oneclickvirt_saveNATAddress($params, $bound)
{
    $instance = $bound['data'];
    $address = oneclickvirt_customerIPv4($instance);
    if (!in_array($instance['networkType'] ?? '', ['nat_ipv4', 'nat_ipv4_ipv6'], true)
        || !is_string($address)
        || filter_var($address, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4 | FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE) === false) {
        return true;
    }
    try {
        $query = function () use ($params, $instance) {
            return Db::name('host')->where('id', (int) ($params['hostid'] ?? 0))
                ->where('serverid', oneclickvirt_serverId($params))
                ->where('dcimid', (int) $instance['id'])
                ->where('domainstatus', 'in', ['Active', 'Suspended']);
        };
        $row = $query()->field('dedicatedip')->find();
        return $row && (($row['dedicatedip'] ?? '') === $address || $query()->update(['dedicatedip' => $address]));
    } catch (\Exception $e) {
        return false;
    }
}

function oneclickvirt_Sync($params)
{
    $bound = oneclickvirt_boundInstance($params, false, true, true);
    if ($bound !== null) {
        if (!oneclickvirt_ok($bound)) {
            return oneclickvirt_reply(false, oneclickvirt_message($bound, '无法读取实例。'));
        }
        if (!oneclickvirt_saveNATAddress($params, $bound)) {
            return oneclickvirt_reply(false, '无法保存公网IP，请重新同步。');
        }
        return oneclickvirt_reply(true, !empty($bound['bindingSynced']) ? '已同步实例 ID。' : '实例信息已同步。')
            + ['data' => oneclickvirt_instanceInfo($bound['data'], [], '')['data']];
    }
    return oneclickvirt_syncResult($params, oneclickvirt_provision($params));
}

function oneclickvirt_noteTerminalFailure($row, $res)
{
    $status = $res['data']['status'] ?? '';
    $task = (int) ($res['data']['taskId'] ?? 0);
    if (!oneclickvirt_ok($res) || $task < 1 || !in_array($status, ['failed', 'cancelled'], true)) {
        return;
    }
    $prior = $row['notes'] ?? null;
    $marker = '[OneClickVirt #' . $task . ']';
    if (strpos((string) $prior, $marker) !== false) {
        return;
    }
    $next = rtrim((string) $prior);
    if ($next !== '') {
        $next .= "\n";
    }
    $next .= $marker . ($status === 'failed' ? ' 开通失败' : ' 开通已取消') . '，请在 OneClickVirt 后台核对任务。';
    $host = Db::name('host')->where('id', (int) $row['hostid'])
        ->where('serverid', (int) $row['serverid'])
        ->where('domainstatus', 'in', ['Pending', 'Active'])
        ->where(function ($q) {
            $q->where('domainstatus', 'Pending')->whereOr('dcimid', 0)->whereOr('dcimid', 'null');
        });
    // Compare the original note as well, so concurrent cron runs cannot
    // append the same failure twice or overwrite an operator's new note.
    if ($prior === null) {
        $host->whereNull('notes');
    } else {
        $host->where('notes', '=', $prior);
    }
    $host->update(['domainstatus' => 'Pending', 'notes' => $next]);
}

function oneclickvirt_noteActivationIssue($row, $result)
{
    if (!isset($result['activationIssue']) || $result['activationIssue'] === 'order-changed') {
        return;
    }
    // Use fixed local text only, never raw API bodies, URLs, or credentials.
    $marker = '[OneClickVirt 交付] ';
    $message = $marker . oneclickvirt_activationIssue($result['activationIssue'])['msg'];
    $prior = $row['notes'] ?? null;
    $lines = explode("\n", (string) $prior);
    $lines = array_filter($lines, function ($line) use ($marker) {
        return strpos($line, $marker) !== 0;
    });
    $next = rtrim(implode("\n", $lines));
    $next = ($next === '' ? '' : $next . "\n") . $message;
    if ($next === $prior) {
        return;
    }
    $host = Db::name('host')->where('id', (int) $row['hostid'])
        ->where('serverid', (int) $row['serverid'])->where('domainstatus', 'Pending');
    if ($prior === null) {
        $host->whereNull('notes');
    } else {
        $host->where('notes', '=', $prior);
    }
    $host->update(['notes' => $next]);
}

function oneclickvirt_FiveMinuteCron()
{
    // This cron is only for initial delivery. Magic Finance can mark a newly
    // accepted service Active before its connection details have been saved.
    // Daily operations on an existing binding never enter the opening lookup.
    $cursor = 0;
    do {
        $rows = Db::name('host')->alias('a')->join('servers c', 'a.serverid = c.id')->join('products b', 'a.productid = b.id')
            ->field('a.id hostid, a.serverid, a.notes, b.config_option1 product_provider_id, c.ip_address server_ip, c.port, c.secure, c.username server_username, c.password server_password')
            ->where('c.type', 'oneclickvirt')->where('a.domainstatus', 'in', ['Pending', 'Active', 'Suspended'])
            ->where('a.id', '>', $cursor)
            ->where(function ($q) {
                $q->where('a.domainstatus', 'Pending')->whereOr('a.dcimid', 0)->whereOr('a.dcimid', 'null')
                    ->whereOr('a.password', '')->whereOr('a.username', '')->whereOr('a.port', 0);
            })
            ->order('a.id', 'asc')->limit(50)->select()->toArray();
        foreach ($rows as $row) {
            $cursor = (int) $row['hostid'];
            try {
                $row['server_password'] = aesPasswordDecode($row['server_password']);
                $res = oneclickvirt_provision($row);
                if (oneclickvirt_live($res)) {
                    oneclickvirt_noteActivationIssue($row, oneclickvirt_syncResult($row, $res));
                } else {
                    oneclickvirt_noteTerminalFailure($row, $res);
                }
            } catch (\Exception $e) {
                // Retry on the next cron; never stop, start or replace an instance here.
                continue;
            }
        }
    } while (count($rows) === 50);
}

function oneclickvirt_TestLink($params)
{
    $res = oneclickvirt_request($params, 'GET', '/api/v1/provisions/ping');
    $ok = oneclickvirt_ok($res);
    return ['status' => 200, 'data' => ['server_status' => $ok ? 1 : 0,
        'msg' => $ok ? '连接成功' : oneclickvirt_message($res, '连接失败，请检查 OneClickVirt 主控地址和端口。')]];
}

function oneclickvirt_power($params, $action)
{
    $res = oneclickvirt_instanceRequest($params, 'POST', '/power', ['json' => ['action' => $action]], true);
    $labels = ['start' => '开机请求已受理。', 'stop' => '关机请求已受理。', 'restart' => '重启请求已受理。'];
    return oneclickvirt_reply(oneclickvirt_ok($res), oneclickvirt_ok($res)
        ? $labels[$action] : oneclickvirt_message($res, '电源操作未确认。'));
}

function oneclickvirt_On($params) { return oneclickvirt_power($params, 'start'); }
function oneclickvirt_Off($params) { return oneclickvirt_power($params, 'stop'); }
function oneclickvirt_Reboot($params) { return oneclickvirt_power($params, 'restart'); }
function oneclickvirt_SuspendAccount($params) { return oneclickvirt_Off($params); }
function oneclickvirt_UnsuspendAccount($params) { return oneclickvirt_On($params); }
function oneclickvirt_Renew($params) { return oneclickvirt_reply(true, '计费续费已处理。'); }

// Standard Magic Finance server-module callback; the requested guest password
// comes as a second argument, not from the server's Hash or Password fields.
function oneclickvirt_CrackPassword($params, $new_pass = null)
{
    if ($new_pass === null) {
        try {
            $new_pass = 'A7!' . bin2hex(random_bytes(12));
        } catch (\Exception $e) {
            return oneclickvirt_reply(false, '无法生成新密码。');
        }
    }
    if (!is_string($new_pass) || !preg_match('/^[A-Za-z0-9!@#%^*_.+=?~\x2d]{8,64}$/D', $new_pass)) {
        return oneclickvirt_reply(false, '密码须为 8–64 位，可用英数字及 !@#%^*_.+=?~-。');
    }
    $target = oneclickvirt_instanceTarget($params);
    if (!oneclickvirt_ok($target)) {
        return oneclickvirt_reply(false, oneclickvirt_message($target, '请先同步主机服务的实例信息。'));
    }
    $target = $target['data'];
    $row = static function () use ($target) {
        return Db::name('host')->where('id', $target['hostId'])->where('serverid', $target['serverId'])
            ->where('domain', $target['domain'])->where('domainstatus', 'Active')->where('dcimid', $target['instanceId']);
    };
    try {
        $host = $row()->field('id,password')->find();
        if (!$host) {
            return oneclickvirt_reply(false, '请先同步魔方订单的实例信息。');
        }
        $path = '/password-reset';
        $result = oneclickvirt_directRequest($params, $target, 'POST', $path, ['json' => ['password' => $new_pass]]);
        if (!oneclickvirt_ok($result)) {
            $messages = [
                'PASSWORD_RESET_BUSY' => '实例须处于运行状态，且没有其他操作正在执行。',
                'INSTANCE_NOT_READY' => '实例尚未就绪。',
                'INVALID_PROVISION' => '新密码不符合要求。',
            ];
            return oneclickvirt_reply(false, $messages[$result['errorCode'] ?? ''] ??
                '重置密码未确认，请检查任务状态，或稍后用同一密码重试。');
        }
        $job = (int) ($result['data']['taskId'] ?? 0);
        $state = $result['data']['status'] ?? 'unknown';
        // The platform callback expects success/error, not HTTP 202. Poll
        // briefly; an unconfirmed operation must not overwrite host.password.
        $deadline = microtime(true) + 18;
        while ($job > 0 && in_array($state, ['queued', 'running'], true) && microtime(true) < $deadline) {
            $result = oneclickvirt_directRequest($params, $target, 'GET', $path . '/' . $job, ['timeout' => 3, 'connect_timeout' => 2]);
            $state = oneclickvirt_ok($result) ? ($result['data']['status'] ?? 'unknown') : 'unknown';
            if (in_array($state, ['queued', 'running'], true)) {
                usleep(750000);
            }
        }
        if ($state !== 'succeeded') {
            if (in_array($state, ['failed', 'cancelled'], true)) {
                return oneclickvirt_reply(false, '重置密码任务未成功，请在 OneClickVirt 后台核对任务 #' . $job . '。');
            }
            return oneclickvirt_reply(false, '重置密码尚未确认。请稍后同步，或用同一密码重试。');
        }

        // A newer operation could have finished while PHP was polling. Only
        // copy the currently effective credential, and avoid racing a
        // concurrent Mofang update to this same order.
        $detail = oneclickvirt_directRequest($params, $target, 'GET', '/access', ['timeout' => 4, 'connect_timeout' => 2]);
        $current = $detail['data']['password'] ?? null;
        if (!oneclickvirt_ok($detail) || !is_string($current) || !hash_equals($new_pass, $current)) {
            return oneclickvirt_reply(false, '当前密码无法确认，请同步实例信息。');
        }
        $old = $host['password'] ?? null;
        if (is_string($old) && $old !== '' && hash_equals($new_pass, (string) cmf_decrypt($old))) {
            return oneclickvirt_reply(true, '密码已重置。');
        }
        $update = $row();
        if ($old === null) {
            $update->whereNull('password');
        } else {
            $update->where('password', '=', $old);
        }
        if ($update->update(['password' => cmf_encrypt($new_pass)]) !== 1) {
            $saved = $row()->value('password');
            if (!is_string($saved) || !hash_equals($new_pass, (string) cmf_decrypt($saved))) {
                return oneclickvirt_reply(false, '节点已改密，但魔方保存未确认，请同步实例信息。');
            }
        }
        return oneclickvirt_reply(true, '密码已重置。');
    } catch (\Exception $e) {
        return oneclickvirt_reply(false, '重置或同步未确认，请在 OneClickVirt 后台核对。');
    }
}

function oneclickvirt_TerminateAccount($params)
{
    $done = oneclickvirt_instanceRequest($params, 'DELETE', '', [], true);
    return oneclickvirt_reply(oneclickvirt_ok($done), oneclickvirt_ok($done) ? '删除请求已处理。'
        : oneclickvirt_message($done, '未确认目标实例；若仍在开通，请先在后台处理开通任务。'));
}

function oneclickvirt_Status($params)
{
    $bound = oneclickvirt_boundInstance($params, false, true, true);
    if ($bound !== null && oneclickvirt_ok($bound)) {
        $power = $bound['data']['status'] ?? '';
        $status = $power === 'running' ? 'on' : ($power === 'stopped' ? 'off' : 'unknown');
        return ['status' => 'success', 'data' => ['status' => $status, 'des' => oneclickvirt_statusText($power)]];
    }
    if (($bound['errorCode'] ?? '') === 'BOUND_INSTANCE_MISMATCH') {
        return oneclickvirt_reply(false, $bound['msg']);
    }
    $res = oneclickvirt_provision($params);
    if (!oneclickvirt_ok($res)) {
        return oneclickvirt_reply(false, oneclickvirt_message($res, '无法查询开通状态。'));
    }
    $stage = $res['data']['status'] ?? 'unknown';
    $power = $res['data']['instance']['status'] ?? '';
    $status = $power === 'running' ? 'on' : ($power === 'stopped' ? 'off' : 'unknown');
    $labels = ['queued' => '开通排队中', 'running' => '正在开通', 'failed' => '开通失败',
        'cancelled' => '开通已取消', 'unknown' => '开通状态待核对'];
    $desc = $labels[$stage] ?? ($power !== '' ? oneclickvirt_statusText($power) : '实例已删除');
    return ['status' => 'success', 'data' => ['status' => $status, 'des' => $desc]];
}

function oneclickvirt_ChangePackage($params)
{
    $target = oneclickvirt_instanceTarget($params, true);
    if (!oneclickvirt_ok($target)) {
        return oneclickvirt_reply(false, oneclickvirt_message($target, '实例尚未就绪。'));
    }
    $target = $target['data'];
    try {
        $quota = oneclickvirt_quota($params);
    } catch (InvalidArgumentException $e) {
        return oneclickvirt_reply(false, $e->getMessage());
    }
    $traffic = oneclickvirt_directRequest($params, $target, 'PUT', '/traffic', [
        'json' => ['trafficLimitMB' => $quota],
    ]);
    if (!oneclickvirt_ok($traffic)) {
        return oneclickvirt_reply(false, oneclickvirt_message($traffic, '流量套餐更新失败。'));
    }
    $cfg = $params['configoptions'] ?? [];
    $sizes = [];
    foreach (['cpus' => 'cpu', 'memory' => 'memory', 'disk' => 'disk'] as $key => $field) {
        if (!empty($cfg[$key])) {
            $sizes[$field] = (int) $cfg[$key] * ($key === 'disk' ? 1024 : 1);
        }
    }
    if (!$sizes) {
        return oneclickvirt_reply(true, '流量套餐已更新。');
    }
    $update = oneclickvirt_directRequest($params, $target, 'PUT', '/resources', ['json' => $sizes]);
    return oneclickvirt_reply(oneclickvirt_ok($update), oneclickvirt_ok($update)
        ? '流量和规格记录已更新；计算资源以平台实际应用结果为准。'
        : '流量已更新，但计算规格更新失败，请重试或在后台核对。');
}

function oneclickvirt_Vnc($params)
{
    $bound = oneclickvirt_boundInstance($params, false, true);
    if ($bound === null || !oneclickvirt_ok($bound)) {
        return oneclickvirt_reply(false, oneclickvirt_message($bound ?? [], '未找到实例，请先同步信息。'));
    }
    $id = (int) $bound['data']['id'];
    // This is a navigation hint only. The API identity never becomes a
    // browser session, and the panel still checks the operator's own account.
    return ['status' => 'success', 'msg' => '请使用自己的 OneClickVirt 管理员账号打开控制台',
        'url' => oneclickvirt_origin($params) . '/#/admin/instances?consoleInstanceId=' . $id, 'pass' => ''];
}

function oneclickvirt_AdminButton($params) { return ['Sync' => '同步状态']; }
function oneclickvirt_Reinstall($params)
{
    $image = $params['reinstall_os'] ?? '';
    if (!is_string($image) || !preg_match('~^[a-zA-Z0-9][a-zA-Z0-9._:/@+\x2d]{0,254}$~D', $image)) {
        return oneclickvirt_reply(false, '操作系统参数错误。');
    }
    $result = oneclickvirt_instanceRequest($params, 'POST', '/reinstall', ['json' => ['image' => $image]]);
    if (!oneclickvirt_ok($result)) {
        return oneclickvirt_reply(false, oneclickvirt_message($result, '重装未确认。'));
    }
    return oneclickvirt_reply(true, '重装任务 #' . (int) ($result['data']['taskId'] ?? 0) . ' 已提交，完成后请同步状态。');
}

function oneclickvirt_CreateTicket($params) { return oneclickvirt_Sync($params); }

function oneclickvirt_AllowFunction()
{
    return ['client' => ['natlist', 'natadd', 'natdel', 'ipv6info', 'ipv6apply',
        'proxylist', 'proxyverification', 'proxyadd', 'proxydel', 'getinfo', 'modifypass'], 'admin' => []];
}

// Reads the persisted binding on the server, never an ID from a browser field.
function oneclickvirt_instanceTarget($params, $allowSuspended = false)
{
    $target = oneclickvirt_target($params, false);
    if (!oneclickvirt_ok($target)) {
        return $target;
    }
    $row = $target['data']['row'];
    $state = $row['domainstatus'] ?? '';
    if ($state !== 'Active' && !($allowSuspended && $state === 'Suspended')) {
        return ['code' => 409, 'msg' => '当前主机服务状态不允许此实例操作。'];
    }
    $id = (int) ($row['dcimid'] ?? 0);
    if ($id < 1) {
        return ['code' => 409, 'msg' => '主机服务还没有实例 ID，请先点「同步信息」。'];
    }
    $target['data']['instanceId'] = $id;
    return $target;
}

function oneclickvirt_directRequest($params, $target, $method, $suffix, $options = [])
{
    $options['query'] = array_replace($options['query'] ?? [], [
        'providerId' => $target['providerId'], 'domain' => $target['domain'],
    ]);
    $path = '/api/v1/provisions/instances/' . $target['instanceId'] . $suffix;
    $result = oneclickvirt_request($params, $method, $path, $options);
    if ((int) ($result['code'] ?? 0) === 404 && ($result['msg'] ?? '') === 'API endpoint not found') {
        return ['code' => 503, 'msg' => '当前主控不支持按实例 ID 操作，请先更新 OneClickVirt 主控。'];
    }
    if (($result['errorCode'] ?? '') === 'PROVISION_NOT_FOUND') {
        // Read-only lists may use the verified actual node for the same name.
        if ($method === 'GET' && in_array($suffix, ['/domains', '/ipv6'], true)) {
            $bound = oneclickvirt_boundInstance($params, false, false, true);
            $instance = $bound['data'] ?? [];
            $actualNode = (int) ($instance['providerId'] ?? 0);
            if (oneclickvirt_ok($bound) && (int) ($instance['id'] ?? 0) === $target['instanceId']
                && ($instance['name'] ?? '') === $target['domain']
                && $actualNode > 0 && $actualNode !== $target['providerId']) {
                $options['query']['providerId'] = $actualNode;
                $result = oneclickvirt_request($params, $method, $path, $options);
            }
        }
        if (($result['errorCode'] ?? '') === 'PROVISION_NOT_FOUND') {
            return ['code' => 404, 'msg' => '找不到已绑定实例或操作目标，请核对已同步的实例 ID。'];
        }
    }
    return $result;
}

function oneclickvirt_instanceRequest($params, $method, $suffix, $options = [], $allowSuspended = false)
{
    $target = oneclickvirt_instanceTarget($params, $allowSuspended || $method === 'GET');
    if (!oneclickvirt_ok($target)) {
        return $target;
    }
    return oneclickvirt_directRequest($params, $target['data'], $method, $suffix, $options);
}

function oneclickvirt_instanceList($params, $suffix)
{
    return oneclickvirt_instanceRequest($params, 'GET', $suffix, [], true);
}

function oneclickvirt_clientResult($res, $default, $failure)
{
    if (!oneclickvirt_ok($res)) {
        return oneclickvirt_reply(false, oneclickvirt_message($res, $failure));
    }
    return oneclickvirt_reply(true, $default) + ['data' => $res['data'] ?? []];
}

// NAT always uses the server-side host binding. The controller resolves
// the actual provider from the primary key and enforces admin ownership.
function oneclickvirt_natRequest($params, $method, $suffix = '', $options = [])
{
    $host = (int) ($params['hostid'] ?? 0);
    $server = oneclickvirt_serverId($params);
    if ($host < 1 || $server < 1) {
        return ['code' => 400, 'msg' => '缺少主机服务绑定。'];
    }
    $row = Db::name('host')->where('id', $host)->where('serverid', $server)
        ->field('dcimid,domainstatus')->find();
    $id = (int) ($row['dcimid'] ?? 0);
    $state = $row['domainstatus'] ?? '';
    if ($id < 1) {
        return ['code' => 409, 'msg' => '主机服务尚未绑定实例 ID。'];
    }
    if ($state !== 'Active' && !($method === 'GET' && $state === 'Suspended')) {
        return ['code' => 409, 'msg' => '当前主机服务状态不允许 NAT 操作。'];
    }
    $result = oneclickvirt_request($params, $method, '/api/v1/provisions/instances/' . $id . '/ports' . $suffix, $options);
    if (($result['errorCode'] ?? '') === 'PROVISION_NOT_FOUND') {
        return ['code' => 404, 'msg' => '主控找不到实例 ID ' . $id . ' 或对应端口规则，或当前账号没有权限。'];
    }
    return $result;
}

function oneclickvirt_natlist($params)
{
    return oneclickvirt_clientResult(oneclickvirt_natRequest($params, 'GET'), '端口规则已读取。', '暂时无法读取端口规则。');
}

function oneclickvirt_natadd($params)
{
    if ((int) input('post.portCount', 1) !== 1) {
        return oneclickvirt_reply(false, '请逐个添加端口。');
    }
    $protocol = input('post.protocol', 'tcp');
    $udp = (string) ($params['configoptions']['udp_enabled'] ?? 'false') === 'true';
    $port = filter_var(input('post.guestPort'), FILTER_VALIDATE_INT, ['options' => ['min_range'=>1,'max_range'=>65535]]);
    if (!$port || !in_array($protocol, $udp ? ['tcp','udp','both'] : ['tcp'], true)) {
        return oneclickvirt_reply(false, '端口或协议无效，或产品未开通 UDP 转发。');
    }
    $description = trim((string) input('post.description', ''));
    $description = function_exists('mb_substr') ? mb_substr($description, 0, 100, 'UTF-8') : $description;
    $res = oneclickvirt_natRequest($params, 'POST', '', ['json' => [
        'guestPort' => $port, 'protocol' => $protocol, 'description' => $description, 'ipv6Enabled' => false,
        'manualPortLimit' => max(0, (int) ($params['configoptions']['nat_limit'] ?? 5)), 'udpEnabled' => $udp,
    ]]);
    return oneclickvirt_clientResult($res, '端口映射任务已提交。', '端口映射未确认。');
}

function oneclickvirt_natdel($params)
{
    $id = (int) input('post.portId', input('post.id', 0));
    if ($id < 1) { return oneclickvirt_reply(false, '规则 ID 无效。'); }
    return oneclickvirt_clientResult(oneclickvirt_natRequest($params, 'DELETE', '/' . $id), '端口删除任务已提交。', '端口删除未确认。');
}
function oneclickvirt_ipv6info($params)
{
    $result = oneclickvirt_instanceList($params, '/ipv6');
    if (oneclickvirt_ok($result)) {
        $target = oneclickvirt_instanceTarget($params, true);
        if (oneclickvirt_ok($target) && ($target['data']['row']['domainstatus'] ?? '') !== 'Active') {
            $result['data']['canApply'] = false;
        }
    }
    return oneclickvirt_clientResult($result, 'IPv6 信息已读取。', '无法读取 IPv6 地址。');
}

function oneclickvirt_ipv6apply($params)
{
    // No address is accepted from the browser. The authorized node decides
    // whether it can assign a dedicated IPv6 and chooses it from its pool.
    $result = oneclickvirt_instanceRequest($params, 'POST', '/ipv6');
    return oneclickvirt_clientResult($result, 'IPv6 申请已受理。', '暂时无法申请 IPv6。');
}

function oneclickvirt_savedIPv6($value)
{
    if (!is_string($value)) {
        return '';
    }
    $addresses = [];
    foreach (preg_split('/[\s,;]+/', trim($value), -1, PREG_SPLIT_NO_EMPTY) as $entry) {
        $parts = explode('/', $entry, 2);
        if (!filter_var($parts[0], FILTER_VALIDATE_IP, FILTER_FLAG_IPV6)
            || (isset($parts[1]) && (!preg_match('/^[0-9]{1,3}$/D', $parts[1]) || (int) $parts[1] > 128))) {
            continue;
        }
        $addresses[$entry] = $entry;
    }
    return implode(', ', $addresses);
}

function oneclickvirt_proxylist($params)
{
    return oneclickvirt_clientResult(oneclickvirt_instanceList($params, '/domains'), '域名绑定已读取。', '暂时无法读取域名绑定。');
}
function oneclickvirt_proxyverification($params)
{
    return oneclickvirt_clientResult(oneclickvirt_instanceRequest($params, 'GET', '/domains/verification',
        ['query' => ['domainName' => (string) input('post.domainName', '')]]), '请添加对应的 DNS TXT 记录。', '暂时无法获取 DNS 验证记录。');
}
function oneclickvirt_proxyadd($params)
{
    return oneclickvirt_clientResult(oneclickvirt_instanceRequest($params, 'POST', '/domains', ['json' => [
        'domainName' => (string) input('post.domainName', ''), 'internalPort' => (int) input('post.internalPort', 0),
        'protocol' => (string) input('post.protocol', 'http'),
    ]]), '反向代理已创建。', '域名绑定未确认，请检查域名、DNS 验证和节点设置。');
}
function oneclickvirt_proxydel($params)
{
    $id = (int) input('post.domainId', input('post.id', 0));
    if ($id < 1) { return oneclickvirt_reply(false, '域名规则 ID 无效。'); }
    return oneclickvirt_clientResult(oneclickvirt_instanceRequest($params, 'DELETE', '/domains/' . $id), '反向代理已删除。', '域名解绑未确认，请检查当前绑定状态。');
}

function oneclickvirt_modifypass($params)
{
    if (($params['domainstatus'] ?? '') !== 'Active') {
        return oneclickvirt_reply(false, '产品未激活。');
    }
    $password = input('post.password', '');
    if (!is_string($password) || $password !== input('post.password2', '')) {
        return oneclickvirt_reply(false, '两次输入的密码不一致。');
    }
    return oneclickvirt_CrackPassword($params, $password);
}

function oneclickvirt_getinfo($params)
{
    $bound = oneclickvirt_boundInstance($params, true, true, true);
    if ($bound !== null && oneclickvirt_ok($bound)) {
        if (!oneclickvirt_saveNATAddress($params, $bound)) {
            return oneclickvirt_reply(false, '无法保存公网IP，请重新同步。');
        }
        $vm = $bound['data'];
        return oneclickvirt_instanceInfo($vm, oneclickvirt_boundTraffic($params, $vm, $bound['nodeMismatch']), $vm['guestPassword']);
    }
    if (($bound['errorCode'] ?? '') === 'BOUND_INSTANCE_MISMATCH') {
        return oneclickvirt_reply(false, $bound['msg']);
    }
    return oneclickvirt_reply(false, '实例尚未就绪，请先同步主机服务的实例 ID。');
}

function oneclickvirt_instanceInfo($vm, $traffic, $password)
{
    $used = $traffic['usedMB'] ?? null;
    $limit = $traffic['limitMB'] ?? null;
    $trafficText = $used === null ? '暂无流量计量数据' : sprintf('已用 %.2f GiB', $used / 1024);
    if ($limit !== null) {
        if ($limit == 0) {
            $trafficText .= ' / 不限';
        } elseif (isset($traffic['remainingMB'])) {
            $trafficText .= sprintf(' / %.2f GiB，剩余 %.2f GiB', $limit / 1024, $traffic['remainingMB'] / 1024);
        } else {
            $trafficText .= sprintf(' / 配额 %.2f GiB', $limit / 1024);
        }
    }
    return oneclickvirt_reply(true, '实例信息已读取。') + ['data' => [
        'instance_name' => (string) ($vm['name'] ?? ''), 'status_text' => oneclickvirt_statusText($vm['status'] ?? ''),
        'ip_address' => (string) oneclickvirt_customerIPv4($vm),
        'public_ipv6' => (string) ($vm['publicIPv6'] ?? ''), 'ipv6_address' => (string) ($vm['ipv6Address'] ?? ''),
        'network_type' => (string) ($vm['networkType'] ?? ''),
        'network_type_text' => oneclickvirt_networkText($vm['networkType'] ?? ''),
        'ssh_port' => (int) ($vm['sshPort'] ?? 0),
        'username' => (string) ($vm['username'] ?? ''), 'password' => $password, 'traffic_text' => $trafficText,
    ]];
}

// A pure IPv4 instance can live on an IPv6-capable node. Only the
// controller can confirm that distinction for this saved instance binding.
function oneclickvirt_ipv6Panel($params)
{
    $response = oneclickvirt_instanceList($params, '/ipv6');
    $data = $response['data'] ?? null;
    return oneclickvirt_ok($response) && is_array($data) && ($data['showPanel'] ?? null) === true ? $data : null;
}

function oneclickvirt_ClientArea($params)
{
    $network = $params['configoptions']['network_type'] ?? 'nat_ipv4';
    $pages = ['info' => ['name' => '实例信息']];
    if (!in_array($network, ['no_port_mapping', 'ipv6_only'], true)) { $pages['nat_acl'] = ['name' => 'NAT 转发']; }
    if (oneclickvirt_ipv6Panel($params) !== null) { $pages['ipv6_acl'] = ['name' => 'IPv6']; }
    // Like the original module, reverse-proxy callbacks are available but
    // there is no default customer tab (node capability/configuration varies).
    return $pages;
}

function oneclickvirt_ClientAreaOutput($params, $key)
{
    $service = (int) ($params['hostid'] ?? 0);
    $vars = ['service_id' => $service];
    if ($key === 'info') {
        // Render verified instance information on the first page response.
        // Saved host information is only a fallback; never embed credentials.
        $saved = $service > 0 ? Db::name('host')->where('id', $service)
            ->field('dcimid,domain,domainstatus,dedicatedip,assignedips,port,username')->find() : null;
        $domain = $saved['domain'] ?? $params['domain'] ?? '';
        $values = [
            'instance_name' => is_array($domain) ? reset($domain) : $domain,
            'status_text' => oneclickvirt_statusText($saved['domainstatus'] ?? $params['domainstatus'] ?? ''),
            'ip_address' => $saved['dedicatedip'] ?? $params['dedicatedip'] ?? '',
            'public_ipv6' => oneclickvirt_savedIPv6($saved['assignedips'] ?? $params['assignedips'] ?? ''),
            'network_type' => oneclickvirt_networkText($params['configoptions']['network_type'] ?? ''),
            'ssh_port' => (int) ($saved['port'] ?? 0) ?: '',
            'username' => $saved['username'] ?? $params['username'] ?? '',
            'traffic_text' => '暂无流量计量数据',
        ];
        if ((int) ($saved['dcimid'] ?? 0) > 0) {
            $bound = oneclickvirt_boundInstance($params, false, false, true);
            if (oneclickvirt_ok($bound)) {
                $vm = $bound['data'];
                oneclickvirt_saveNATAddress($params, $bound);
                $info = oneclickvirt_instanceInfo($vm, oneclickvirt_boundTraffic($params, $vm, $bound['nodeMismatch']), '');
                $values = array_replace($values, array_intersect_key($info['data'], $values));
            }
        }
        foreach ($values as $name => $value) {
            // These strings are used as HTML text, never as script or supplied markup.
            $vars['initial_' . $name] = htmlspecialchars((string) ($value ?: '—'), ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
        }
        return ['template' => 'templates/info.html', 'vars' => $vars];
    }
    if ($key === 'proxy_acl') {
        return ['template' => 'templates/proxy.html', 'vars' => $vars];
    }
    if ($key === 'nat_acl') {
        $limit = (int) ($params['configoptions']['nat_limit'] ?? 5);
        $udp = (string) ($params['configoptions']['udp_enabled'] ?? 'false') === 'true';
        $vars += [
            'nat_limit_text' => $limit > 0 ? (string) $limit : '不限',
            'udp_text' => $udp ? '已开通' : '未开通',
            'protocol_options' => '<option value="tcp">TCP</option>' . ($udp
                ? '<option value="udp">UDP</option><option value="both">TCP+UDP</option>' : ''),
        ];
        return ['template' => 'templates/nat.html', 'vars' => $vars];
    }
    if ($key === 'ipv6_acl') {
        // Recheck on direct navigation; a stale tab URL is not capability.
        $panel = oneclickvirt_ipv6Panel($params);
        if ($panel === null) { return ''; }
        $vars['initial_public_ipv6'] = htmlspecialchars(oneclickvirt_savedIPv6($panel['address'] ?? '') ?: '—',
            ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
        return ['template' => 'templates/ipv6.html', 'vars' => $vars];
    }
    return '';
}
