<?php
namespace GuzzleHttp {
    final class Client {
        public static $requests = [];
        public static $responses = [];
        public static $origins = [];
        private $origin;
        public function __construct($options) {
            $this->origin = $options['base_uri'];
            if ($options['verify'] !== true || $options['allow_redirects'] !== false) {
                throw new \RuntimeException('transport must verify certificates and refuse redirects');
            }
        }
        public function request($method, $path, $options) {
            self::$origins[] = $this->origin;
            self::$requests[] = [$method, $path, $options];
            if (empty(self::$responses)) {
                throw new \LogicException('unexpected request');
            }
            $data = array_shift(self::$responses);
            return new class($data) {
                private $data;
                public function __construct($data) { $this->data = $data; }
                public function getBody() { return json_encode($this->data); }
                public function getStatusCode() { return $this->data['code']; }
            };
        }
    }
}

namespace think {
    final class Db {
        public static $lastRead = [];
        public static $hostRows = [];
        public static $updates = 0;
        public static function name($table) {
            return new class($table) {
                private $table;
                private $filters = [];
                private $excluded = [];
                public function __construct($table) { $this->table = $table; }
                public function where($field, $op = null, $value = null) {
                    if (is_callable($field)) {
                        return $this;
                    }
                    if ($op === '<>') {
                        $this->excluded[$field] = $value;
                        return $this;
                    }
                    $this->filters[$field] = func_num_args() === 3 ? $value : $op;
                    return $this;
                }
                public function whereNull($field) {
                    $this->filters[$field] = null;
                    return $this;
                }
                public function field($fields) { return $this; }
                public function find() {
                    if ($this->table !== 'host') { return null; }
                    foreach (Db::$hostRows as $id => $row) {
                        $fields = ['id' => $id] + $row;
                        foreach ($this->filters as $field => $value) {
                            $actual = $fields[$field] ?? null;
                            if (is_array($value) ? !in_array($actual, $value, true) : $actual !== $value) {
                                continue 2;
                            }
                        }
                        foreach ($this->excluded as $field => $value) {
                            if (($fields[$field] ?? null) === $value) {
                                continue 2;
                            }
                        }
                        return $row;
                    }
                    return null;
                }
                public function update($fields) {
                    $id = $this->filters['id'];
                    $row = $this->find();
                    if (!$row || (isset($fields['notes']) && !empty($row['dcimid']) && $row['domainstatus'] !== 'Pending')) {
                        return 0;
                    }
                    Db::$hostRows[$id] = array_replace($row, $fields);
                    Db::$updates++;
                    return 1;
                }
                public function value($field) {
                    Db::$lastRead = [$this->table, $this->filters, $field];
                    if ($this->table === 'host') {
                        return $this->find()[$field] ?? null;
                    }
                    throw new \LogicException('unexpected server credential query');
                }
            };
        }
    }
}

namespace {
    use GuzzleHttp\Client;
    require dirname(__DIR__) . '/oneclickvirt/oneclickvirt.php';

    function cmf_encrypt($s) { return 'test-cipher:' . base64_encode($s); }
    function cmf_decrypt($s) { return base64_decode(substr($s, strlen('test-cipher:'))); }

    function input($key, $default = null) { return $GLOBALS['test_fields'][$key] ?? $default; }

    function check($condition, $msg) {
        if (!$condition) { throw new RuntimeException($msg); }
    }
    $params = [
        'serverid' => 3, 'hostid' => 841, 'domain' => 'ignore-input-domain',
        'server_ip' => 'panel.example.test', 'secure' => 0,
        'server_username' => 'billing-user', 'server_password' => 'synthetic-login-password',
        'configoptions' => ['provider_id' => 2, 'image' => 'debian:12', 'traffic' => '100'],
    ];
    check(array_keys(oneclickvirt_ConfigOptions()) === [
        'provider_id', 'image', 'cpus', 'memory', 'disk', 'bandwidth', 'instance_type', 'network_type',
        'nat_limit', 'udp_enabled', 'traffic',
    ], 'configuration slots moved');
    $jwt = 'synthetic.account.signature'; // synthetic session, never a real credential
    $login = ['code' => 200, 'data' => ['token' => $jwt]];
    \think\Db::$hostRows[841] = ['serverid' => 3, 'domain' => 'test-841', 'domainstatus' => 'Pending'];
    Client::$responses = [$login, ['code' => 404], ['code' => 200, 'data' => ['status' => 'queued', 'taskId' => 4]]];
    check(oneclickvirt_CreateAccount($params)['status'] === 'success', 'async HTTP acceptance');
    check(count(Client::$requests) === 3 && Client::$origins === array_fill(0, 3, 'http://panel.example.test:80'),
        'login, lookup and create must work over plain HTTP');
    $loginReq = Client::$requests[0];
    check($loginReq[0] === 'POST' && $loginReq[1] === '/api/v1/auth/login' &&
        $loginReq[2]['json']['username'] === $params['server_username'] &&
        $loginReq[2]['json']['password'] === $params['server_password'] &&
        !isset($loginReq[2]['headers']['Authorization']),
        'wrong login method or credentials');
    $req = Client::$requests[2];
    check(($req[2]['headers']['Authorization'] ?? '') === 'Bearer ' . $jwt &&
        !isset($req[2]['json']['password']), 'session omitted or password sent to wrong route');
    check($req[1] === '/api/v1/provisions' && preg_match('/^[a-z0-9]{64}$/D', $req[2]['headers']['Idempotency-Key']), 'wrong admission route or key');
    check(!isset($req[2]['json']['externalRef']) && $req[2]['json']['name'] === 'test-841' && $req[2]['json']['trafficLimitMB'] === 102400, 'wrong quota/reference');

    foreach (['nat_ipv4_ipv6'=>'nat_ipv4', 'dedicated_ipv4_ipv6'=>'dedicated_ipv4', 'ipv6_only'=>'ipv6_only'] as $productNetwork => $initialNetwork) {
        \think\Db::$hostRows[843] = ['serverid'=>3,'domain'=>'new-v6-product','domainstatus'=>'Pending'];
        $product = array_replace_recursive($params, ['hostid'=>843,'configoptions'=>['network_type'=>$productNetwork]]);
        Client::$responses = [['code'=>404], ['code'=>200,'data'=>['status'=>'queued','taskId'=>17]]];
        check(oneclickvirt_CreateAccount($product)['status'] === 'success'
            && end(Client::$requests)[2]['json']['network_type'] === $initialNetwork,
            'IPv4 products must not get IPv6 at creation; intentional IPv6-only orders still work');
    }
    unset(\think\Db::$hostRows[843]);

    Client::$responses = [['code' => 200, 'data' => ['status' => 'running', 'domain' => 'test-841']]];
    check(oneclickvirt_Status($params)['data']['des'] === '正在开通', 'pending counted as failed');
    $last = end(Client::$requests);
    check($last[1] === '/api/v1/provisions/by-domain' && $last[2]['query'] === ['providerId'=>2,'domain'=>'test-841'], 'not exact lookup');

    $live = ['code' => 200, 'data' => [
        'status' => 'succeeded', 'provisionId' => 'billing-item', 'instanceId' => 42,
        'domain' => 'test-841', 'instance' => ['id' => 42, 'status' => 'running', 'name'=>'test-841', 'providerId'=>2],
    ]];
    Client::$responses = [$live];
    $before = count(Client::$requests);
    check(oneclickvirt_CreateAccount($params)['status'] === 'success' && count(Client::$requests) === $before + 1,
        'an existing matching order must not enqueue again');
    \think\Db::$hostRows[842] = ['serverid'=>3, 'domain'=>'test-841', 'domainstatus'=>'Active'];
    $before = count(Client::$requests);
    check(oneclickvirt_CreateAccount($params)['status'] === 'error' && count(Client::$requests) === $before,
        'duplicate matching Magic Finance orders must not reach the controller');
    unset(\think\Db::$hostRows[842]);
    \think\Db::$hostRows[841] = ['serverid'=>3, 'domain'=>'test-841', 'domainstatus'=>'Active', 'dcimid'=>42];
    $activeGuest = ['code'=>200, 'data'=>['id'=>42,'providerId'=>2,'name'=>'test-841','status'=>'running']];
    Client::$responses = [$activeGuest];
    $before = count(Client::$requests);
    $console = oneclickvirt_Vnc($params);
    check($console['url'] === 'http://panel.example.test:80/#/admin/instances?consoleInstanceId=42'
        && $console['pass'] === '' && count(Client::$requests) === $before + 1
        && end(Client::$requests)[1] === '/api/v1/admin/instances/42',
        'console must use stored instance ID and never request or return a ticket');
    Client::$responses = [['code'=>409,'errorCode'=>'TRAFFIC_LOCKED']];
    check(oneclickvirt_On($params)['status'] === 'error', 'start bypasses quota');
    Client::$responses = [['code'=>200]];
    check(oneclickvirt_SuspendAccount($params)['status'] === 'success', 'billing stop failed');
    $last = end(Client::$requests);
    check($last[1] === '/api/v1/provisions/instances/42/power' && $last[2]['json'] === ['action'=>'stop']
        && $last[2]['query'] === ['providerId'=>2,'domain'=>'test-841'],
        'billing stop must use the stored ID and suppress automatic restart');
    Client::$responses = [['code'=>200],['code'=>200]];
    $before = count(Client::$requests);
    check(oneclickvirt_ChangePackage(array_replace_recursive($params, ['dcimid'=>999,'configoptions'=>['cpus'=>2]]))['status'] === 'success' &&
        array_column(array_slice(Client::$requests, $before),1) === [
            '/api/v1/provisions/instances/42/traffic', '/api/v1/provisions/instances/42/resources'],
        'package and quota changes must use the stored ID');
    Client::$responses = [['code'=>200]];
    check(oneclickvirt_TerminateAccount($params + ['dcimid'=>999])['status'] === 'success'
        && end(Client::$requests)[1] === '/api/v1/provisions/instances/42',
        'termination must use the stored ID, never a caller ID');
    Client::$responses = [['code' => 200, 'data' => ['authenticated' => true]]];
    check(oneclickvirt_TestLink($params)['data']['server_status'] === 1, 'HTTP session ping failed');

    $https = array_replace($params, ['secure' => true]);
    Client::$responses = [$login, ['code' => 200, 'data' => ['authenticated' => true]]];
    check(oneclickvirt_TestLink($https)['data']['server_status'] === 1 &&
        array_slice(Client::$origins, -2) === ['https://panel.example.test:443', 'https://panel.example.test:443'],
        'HTTPS should still work without sharing HTTP sessions');
    check(oneclickvirt_origin(array_replace($params, ['server_ip' => '2001:db8::3', 'port' => 20562]))
        === 'http://[2001:db8::3]:20562', 'plain HTTP custom port or IPv6 regressed');

    $before = count(Client::$requests);
    check(oneclickvirt_TestLink(array_replace($params, ['server_password' => '', 'server_hash' => str_repeat('a', 64)]))
        ['data']['server_status'] === 0 && count(Client::$requests) === $before,
        'must not fall back to the Hash field');
    Client::$responses = [['code' => 401, 'msg' => 'synthetic-invalid-pass']];
    $result = oneclickvirt_TestLink(array_replace($params, ['server_password' => 'synthetic-invalid-pass']));
    check($result['data']['server_status'] === 0 &&
        strpos($result['data']['msg'], 'synthetic-invalid-pass') === false &&
        count(Client::$requests) === $before + 1, 'bad login used cached credentials or leaked a password');
    \think\Db::$updates = 0;

    $pendingRow = ['hostid' => 841, 'serverid' => 3, 'domain'=>'test-841', 'dcimid' => 0, 'domainstatus' => 'Active', 'notes' => 'operator note'];
    \think\Db::$hostRows[841] = $pendingRow;
    $before = count(Client::$requests);
    foreach ([
        ['code' => 200, 'data' => ['status' => 'queued', 'taskId' => 4]],
        ['code' => 200, 'data' => ['status' => 'running', 'taskId' => 4]],
        ['code' => 404],
        ['code' => 503],
        ['code' => 200, 'data' => ['status' => 'unknown', 'taskId' => 4]],
    ] as $response) {
        oneclickvirt_noteTerminalFailure($pendingRow, $response);
        oneclickvirt_noteTerminalFailure($pendingRow, $response);
    }
    check(\think\Db::$updates === 0, 'ambiguous or pending order was marked failed');
    $failed = ['code' => 200, 'data' => ['status' => 'failed', 'taskId' => 4]];
    oneclickvirt_noteTerminalFailure($pendingRow, $failed);
    oneclickvirt_noteTerminalFailure($pendingRow, $failed); // stale concurrent scan
    oneclickvirt_noteTerminalFailure(\think\Db::$hostRows[841], $failed); // next fresh scan
    $row = \think\Db::$hostRows[841];
    check(\think\Db::$updates === 1 && $row['domainstatus'] === 'Pending' &&
        substr_count($row['notes'], '[OneClickVirt #4]') === 1 &&
        strpos($row['notes'], 'operator note') === 0, 'must record exactly one failure without losing the order note');
    $cancelled = ['code' => 200, 'data' => ['status' => 'cancelled', 'taskId' => 5]];
    oneclickvirt_noteTerminalFailure($row, $cancelled);
    check(\think\Db::$updates === 2 && strpos(\think\Db::$hostRows[841]['notes'], '开通已取消') !== false &&
        count(Client::$requests) === $before, 'cancellation should become a note, not a replacement request');
    $new = 'UnitTest!9';
    $host = ['hostid' => 841, 'serverid' => 3, 'domain'=>'test-841', 'dcimid' => 42, 'domainstatus'=>'Active', 'password' => cmf_encrypt('OldTest!7')];
    \think\Db::$hostRows[841] = $host;
    $before = count(Client::$requests);
    check(oneclickvirt_CrackPassword($params, "line\nbreak")['status'] === 'error' &&
        count(Client::$requests) === $before, 'unsupported password must not reach the API');
    $queuedReset = ['code' => 200, 'data' => ['status' => 'queued', 'taskId' => 80]];
    $doneReset = ['code' => 200, 'data' => ['status' => 'succeeded', 'taskId' => 80]];
    $access = ['code' => 200, 'data' => ['password' => $new]];
    foreach (['failed', 'cancelled', 'unknown'] as $state) {
        Client::$responses = [$queuedReset, ['code' => 200, 'data' => ['status' => $state, 'taskId' => 80]]];
        check(oneclickvirt_CrackPassword($params, $new)['status'] === 'error' &&
            \think\Db::$hostRows[841]['password'] === $host['password'], 'must not save on ' . $state);
    }
    Client::$responses = [$queuedReset, $doneReset, ['code' => 200, 'data' => ['password' => 'NewerTest!9']]];
    check(oneclickvirt_CrackPassword($params, $new)['status'] === 'error' &&
        \think\Db::$hostRows[841]['password'] === $host['password'], 'must not overwrite a newer reset');
    Client::$responses = [$queuedReset, $doneReset, $access];
    $before = count(Client::$requests);
    $reply = oneclickvirt_CrackPassword($params, $new);
    check($reply['status'] === 'success' && strpos(json_encode($reply), $new) === false &&
        \think\Db::$hostRows[841]['password'] === cmf_encrypt($new), 'must save confirmed password encrypted');
    $reset = array_slice(Client::$requests, $before);
    check($reset[0][0] === 'POST' && $reset[0][1] === '/api/v1/provisions/instances/42/password-reset' &&
        $reset[0][2]['json'] === ['password' => $new] && $reset[0][2]['headers']['Authorization'] === 'Bearer ' . $jwt &&
        $reset[1][0] === 'GET' && $reset[1][1] === '/api/v1/provisions/instances/42/password-reset/80' &&
        $reset[2][1] === '/api/v1/provisions/instances/42/access', 'wrong password-reset HTTP contract');
    $before = \think\Db::$updates;
    Client::$responses = [['code' => 200, 'data' => ['status' => 'succeeded']], $access];
    check(oneclickvirt_CrackPassword($params, $new)['status'] === 'success' &&
        \think\Db::$updates === $before, 'confirmed retry should not rewrite the Mofang record');
    \think\Db::$hostRows[841]['dcimid'] = 99;
    $before = count(Client::$requests);
    Client::$responses = [['code'=>404,'errorCode'=>'PROVISION_NOT_FOUND']];
    check(oneclickvirt_CrackPassword($params, $new)['status'] === 'error' &&
        count(Client::$requests) === $before + 1 && \think\Db::$hostRows[841]['password'] === cmf_encrypt($new),
        'must not save credential when the direct lookup was rejected');

    check(in_array('natadd', oneclickvirt_AllowFunction()['client'], true)
        && in_array('modifypass', oneclickvirt_AllowFunction()['client'], true), 'standard client callbacks missing');
    $dual = $params;
    $dual['configoptions'] += ['network_type'=>'nat_ipv4_ipv6','nat_limit'=>3,'udp_enabled'=>'true'];
    $onlyIPv6 = array_replace_recursive($dual, ['configoptions'=>['network_type'=>'ipv6_only']]);
    check(in_array('ipv6apply', oneclickvirt_AllowFunction()['client'], true)
        && !in_array('ipv6add', oneclickvirt_AllowFunction()['client'], true)
        && !in_array('ipv6del', oneclickvirt_AllowFunction()['client'], true),
        'the IPv6 applicant must not call IPv6 port mapping functions');
    check(oneclickvirt_savedIPv6('192.0.2.41, 2001:db8::41/64, invalid, 2001:db8::42/129') === '2001:db8::41/64',
        'saved IPv6 display must not accept IPv4, invalid text, or an invalid prefix');
    // Magic Finance can render the fragment before it executes any scripts.
    \think\Db::$hostRows[841] = ['serverid'=>3,'domain'=>'<billing-item>', 'domainstatus'=>'Active',
        'dedicatedip'=>'192.0.2.41', 'port'=>22022, 'username'=>'test-login', 'password'=>'never-render-this'];
    $before = count(Client::$requests);
    $fragment = oneclickvirt_ClientAreaOutput($params, 'info');
    check($fragment['template'] === 'templates/info.html' && $fragment['vars']['initial_instance_name'] === '&lt;billing-item&gt;'
        && $fragment['vars']['initial_ssh_port'] === '22022' && $fragment['vars']['initial_ip_address'] === '192.0.2.41'
        && strpos(json_encode($fragment), 'never-render-this') === false && count(Client::$requests) === $before,
        'initial render must safely use saved order data without a network request or password');
    Client::$responses = [];
    $missing = oneclickvirt_getinfo($params);
    check($missing['status'] === 'error' && strpos($missing['msg'], 'domain') !== false,
        'invalid saved names must not trigger searches');
    $boundGuest = ['code'=>200,'data'=>[
        'id'=>42,'providerId'=>2,'name'=>'test-841','status'=>'running','publicIP'=>'192.0.2.42','sshPort'=>2222,
        'password'=>'never-send-this-to-suspended',
    ]];
    \think\Db::$hostRows[841] = ['serverid'=>3,'domain'=>'test-841','dcimid'=>42,'domainstatus'=>'Active',
        'dedicatedip'=>'192.0.2.41','password'=>'existing-encrypted-guest'];
    $before = count(Client::$requests);
    Client::$responses = [$boundGuest, ['code'=>200,'data'=>['usedMB'=>1]]];
    check(oneclickvirt_getinfo($params)['status'] === 'success'
        && array_column(array_slice(Client::$requests, $before), 1) === [
            '/api/v1/admin/instances/42','/api/v1/provisions/instances/42/traffic'],
        'information and traffic must read directly by stored ID');
    $actualNode = $boundGuest;
    $actualNode['data']['providerId'] = 9;
    $actualNode['data']['password'] = 'known-guest-password';
    $actualNode['data']['serverToken'] = 'never-render-admin-auth';
    $before = \think\Db::$updates;
    Client::$responses = [$actualNode, ['code'=>200,'data'=>['usedMB'=>1024,'limitMB'=>2048,'remainingMB'=>1024]]];
    $shown = oneclickvirt_getinfo($params + ['domainstatus'=>'Active']);
    check($shown['status'] === 'success' && $shown['data']['ip_address'] === '192.0.2.42'
        && $shown['data']['password'] === 'known-guest-password' && strpos($shown['data']['traffic_text'], '1.00 GiB') !== false
        && strpos(json_encode($shown), 'never-render-admin-auth') === false && \think\Db::$updates === $before
        && end(Client::$requests)[2]['query'] === ['providerId'=>9,'domain'=>'test-841'],
        'actual node must be used only for display, including confirmed guest password and traffic');
    foreach (['running'=>'on', 'stopped'=>'off'] as $state => $expected) {
        $statusGuest = $actualNode;
        $statusGuest['data']['status'] = $state;
        Client::$responses = [$statusGuest];
        $calls = count(Client::$requests);
        $status = oneclickvirt_Status($params);
        check($status['status'] === 'success' && $status['data']['status'] === $expected
            && count(Client::$requests) === $calls + 1 && end(Client::$requests)[1] === '/api/v1/admin/instances/42'
            && strpos(json_encode($status), 'known-guest-password') === false
            && \think\Db::$updates === $before,
            'product status must show the actual bound instance state despite stale product node config');
    }
    foreach (['natlist'=>'/ports', 'proxylist'=>'/domains'] as $operation => $suffix) {
        $calls = count(Client::$requests);
        Client::$responses = [['code'=>404,'errorCode'=>'PROVISION_NOT_FOUND'], $actualNode, ['code'=>200,'data'=>[['id'=>5]]]];
        $list = ('oneclickvirt_' . $operation)($params);
        $requests = array_slice(Client::$requests, $calls);
        check($list['status'] === 'success' && $list['data'][0]['id'] === 5
            && array_column($requests, 1) === ['/api/v1/provisions/instances/42' . $suffix,
                '/api/v1/admin/instances/42', '/api/v1/provisions/instances/42' . $suffix]
            && $requests[0][2]['query']['providerId'] === 2 && $requests[2][2]['query']['providerId'] === 9,
            'read-only lists should verify the saved ID and show the actual node when product settings are stale');
    }
    $GLOBALS['test_fields'] = ['post.guestPort'=>443,'post.protocol'=>'tcp'];
    $calls = count(Client::$requests);
    Client::$responses = [['code'=>404,'errorCode'=>'PROVISION_NOT_FOUND'], $actualNode, ['code'=>200,'data'=>['portId'=>8]]];
    check(oneclickvirt_natadd($params)['status'] === 'success'
        && count(Client::$requests) === $calls + 3 && end(Client::$requests)[2]['query']['providerId'] === 9
        && end(Client::$requests)[1] === '/api/v1/provisions/instances/42/ports',
        'NAT writes must retry only on the verified actual node of the same saved ID and domain');
    $unmatched = $actualNode;
    $unmatched['data']['name'] = 'other-host';
    $calls = count(Client::$requests);
    Client::$responses = [['code'=>404,'errorCode'=>'PROVISION_NOT_FOUND'], $unmatched];
    check(oneclickvirt_natadd($params)['status'] === 'error' && count(Client::$requests) === $calls + 2
        && Client::$responses === [], 'NAT writes must not retry against an unrelated instance name');
    $calls = count(Client::$requests);
    Client::$responses = [['code'=>404,'errorCode'=>'PROVISION_NOT_FOUND'], $unmatched];
    check(oneclickvirt_natlist($params)['status'] === 'error' && count(Client::$requests) === $calls + 2
        && Client::$responses === [], 'read-only fallback must not authorize a different host name');
    $otherName = $actualNode;
    $otherName['data']['name'] = 'another-host';
    Client::$responses = [$otherName, ['code'=>200,'data'=>[]]];
    $shown = oneclickvirt_getinfo($params + ['domainstatus'=>'Active']);
    check($shown['status'] === 'success' && $shown['data']['password'] === ''
        && \think\Db::$updates === $before, 'unconfirmed domain must not disclose guest credentials');
    $wrongId = $actualNode;
    $wrongId['data']['id'] = 99;
    Client::$responses = [$wrongId];
    check(oneclickvirt_getinfo($params + ['domainstatus'=>'Active'])['status'] === 'error'
        && \think\Db::$updates === $before && Client::$responses === [],
        'a different returned ID must never be shown or saved');
    \think\Db::$hostRows[841]['domainstatus'] = 'Suspended';
    Client::$responses = [$boundGuest, ['code'=>200,'data'=>[]]];
    $info = oneclickvirt_getinfo($params + ['domainstatus'=>'Active']);
    check($info['status'] === 'success' && $info['data']['password'] === '',
        'a suspended host must not disclose guest credentials');
    \think\Db::$hostRows[841]['domainstatus'] = 'Active';
    \think\Db::$hostRows[841]['dcimid'] = 0;
    $legacy = ['id'=>42, 'providerId'=>2, 'name'=>'test-841'];
    $guest = $boundGuest;
    $guest['data']['name'] = 'test-841';
    $list = ['code'=>200, 'data'=>['total'=>3, 'list'=>[
        ['id'=>10, 'providerId'=>1, 'name'=>'test-841'],
        ['id'=>11, 'providerId'=>2, 'name'=>'test-841-backup'],
        $legacy,
    ]]];
    \think\Db::$hostRows[900] = ['serverid'=>3, 'domain'=>'different-order', 'domainstatus'=>'Active', 'dcimid'=>42];
    $beforeOrder = \think\Db::$hostRows[841];
    $before = count(Client::$requests);
    Client::$responses = [$list, $guest, ['code'=>200,'data'=>[]]];
    $info = oneclickvirt_getinfo($params + ['domainstatus'=>'Active']);
    $paths = array_column(array_slice(Client::$requests, $before), 1);
    check($info['status'] === 'success' && $info['data']['password'] === ''
        && \think\Db::$hostRows[841] === array_replace($beforeOrder, ['dcimid'=>42])
        && \think\Db::$hostRows[900]['dcimid'] === 42
        && $paths === ['/api/v1/admin/instances','/api/v1/admin/instances/42','/api/v1/provisions/instances/42/traffic'],
        'a unique legacy match may share an ID, must write only current dcimid and must not expose credentials');
    \think\Db::$hostRows[841]['dcimid'] = null;
    Client::$responses = [$list, $guest];
    $read = oneclickvirt_Sync($params);
    check($read['status'] === 'success' && $read['data']['ip_address'] === '192.0.2.42'
        && $read['data']['password'] === '' && \think\Db::$hostRows[841]['dcimid'] === 42,
        'manual legacy sync should fill null dcimid without creating an order');
    // A corrected NAT public address is persisted for an existing order.
    $natGuest = $guest;
    $natGuest['data']['networkType'] = 'nat_ipv4';
    $natGuest['data']['privateIP'] = '10.54.82.135';
    $natGuest['data']['publicIP'] = '198.51.100.42';
    \think\Db::$hostRows[841]['dedicatedip'] = '10.0.76.15';
    Client::$responses = [$natGuest];
    $publicSync = oneclickvirt_Sync($params);
    check($publicSync['status'] === 'success'
        && $publicSync['data']['ip_address'] === '198.51.100.42'
        && \think\Db::$hostRows[841]['dedicatedip'] === '198.51.100.42'
        && \think\Db::$hostRows[841]['dcimid'] === 42,
        'existing NAT order must sync the public frontend, not its bind or guest IP');
    // An explicit public SSH address wins over a private port listener, on both sync paths.
    $natGuest['data']['publicIP'] = '10.0.76.15';
    $natGuest['data']['sshHost'] = '198.51.100.43';
    foreach (['oneclickvirt_Sync', 'oneclickvirt_getinfo'] as $callback) {
        \think\Db::$hostRows[841]['dedicatedip'] = '10.0.76.15';
        Client::$responses = [$natGuest];
        if ($callback === 'oneclickvirt_getinfo') {
            Client::$responses[] = ['code'=>200,'data'=>[]];
        }
        $result = $callback($params);
        check($result['status'] === 'success' && $result['data']['ip_address'] === '198.51.100.43'
            && \think\Db::$hostRows[841]['dedicatedip'] === '198.51.100.43',
            'both sync and info must use and save the explicit SSH IP');
    }
    // The first server-rendered page must show the live public IP without JavaScript.
    \think\Db::$hostRows[841]['dedicatedip'] = '10.0.76.15';
    Client::$responses = [$natGuest, ['code'=>200,'data'=>['usedMB'=>1024]]];
    $fragment = oneclickvirt_ClientAreaOutput($params, 'info');
    check($fragment['vars']['initial_ip_address'] === '198.51.100.43'
        && strpos($fragment['vars']['initial_traffic_text'], '1.00 GiB') !== false
        && \think\Db::$hostRows[841]['dedicatedip'] === '198.51.100.43'
        && strpos(json_encode($fragment), 'never-send-this-to-suspended') === false,
        'initial render must use live public IP and traffic without rendering secrets');
    // A stale product node is not a reason to skip syncing an exact bound instance.
    $natGuest['data']['providerId'] = 9;
    \think\Db::$hostRows[841]['dedicatedip'] = '10.0.76.15';
    Client::$responses = [$natGuest];
    $read = oneclickvirt_Sync($params);
    check($read['status'] === 'success' && \think\Db::$hostRows[841]['dedicatedip'] === '198.51.100.43',
        'same saved ID and exact domain on actual node must sync the public IP');
    // A saved stale ID should be replaced only after a unique exact match.
    \think\Db::$hostRows[841]['dcimid'] = 90;
    Client::$responses = [['code'=>404,'msg'=>'资源不存在'], $list, $guest];
    $read = oneclickvirt_Sync($params);
    check($read['status'] === 'success' && $read['data']['ip_address'] === '192.0.2.42'
        && \think\Db::$hostRows[841]['dcimid'] === 42 && $read['data']['password'] === ''
        && Client::$responses === [], 'stale dcimid was not repaired from the exact legacy match');
    \think\Db::$hostRows[841]['dcimid'] = 0;
    $before = count(Client::$requests);
    Client::$responses = [['code'=>404,'msg'=>'API endpoint not found','path'=>'/api/v1/provisions/by-domain']];
    $reply = oneclickvirt_CreateAccount($params);
    check($reply['status'] === 'error' && strpos($reply['msg'], '不支持 domain 查询') !== false
        && count(Client::$requests) === $before + 1, 'uninstalled domain route must not trigger a new create');
    $list['data']['list'][0]['providerId'] = 2;
    Client::$responses = [$list];
    $response = oneclickvirt_getinfo($params);
    check($response['status'] === 'error' && strpos($response['msg'], '同名') !== false && Client::$responses === []
        && \think\Db::$hostRows[841]['dcimid'] === 0,
        'multiple exact instances on the same node must not fetch details or change the order');
    unset(\think\Db::$hostRows[900]);
    \think\Db::$hostRows[841] = ['serverid'=>3,'domain'=>'test-841','domainstatus'=>'Active','dcimid'=>42];
    $ipv4Only = array_replace_recursive($params, ['configoptions'=>['network_type'=>'nat_ipv4']]);
    $before = count(Client::$requests);
    Client::$responses = [['code'=>200,'data'=>['showPanel'=>false,'canApply'=>false,'status'=>'unsupported']]];
    $tabs = oneclickvirt_ClientArea($ipv4Only + ['dcimid'=>999]);
    check(isset($tabs['info'],$tabs['nat_acl']) && !isset($tabs['ipv6_acl'],$tabs['proxy_acl'])
        && count(Client::$requests) === $before + 1
        && end(Client::$requests)[0] === 'GET'
        && end(Client::$requests)[1] === '/api/v1/provisions/instances/42/ipv6'
        && end(Client::$requests)[2]['query'] === ['providerId'=>2,'domain'=>'test-841'],
        'an IPv4-only node must hide the IPv6 tab without changing NAT or bypassing persisted binding');
    Client::$responses = [['code'=>200,'data'=>['showPanel'=>true,'canApply'=>false,'status'=>'unavailable']]];
    check(isset(oneclickvirt_ClientArea($ipv4Only)['ipv6_acl']),
        'the IPv4-only instance must keep the tab if the node has an IPv6 pool but cannot currently allocate');
    Client::$responses = [['code'=>200,'data'=>['status'=>'available','canApply'=>true]]];
    check(!isset(oneclickvirt_ClientArea($dual)['ipv6_acl']),
        'legacy response missing showPanel must not assume the product configuration proves IPv6 capability');
    Client::$responses = [['code'=>500,'data'=>['showPanel'=>true]]];
    check(!isset(oneclickvirt_ClientArea($onlyIPv6)['ipv6_acl']),
        'even an IPv6-only product must not infer capability when the lookup fails');
    Client::$responses = [['code'=>200,'data'=>['showPanel'=>true,'address'=>'2001:db8::41']]];
    $tabs = oneclickvirt_ClientArea($onlyIPv6);
    check(isset($tabs['ipv6_acl']) && !isset($tabs['nat_acl']),
        'an IPv6-only product with a verified address still has no NAT tab');
    Client::$responses = []; // Simulate a transport exception.
    $tabs = oneclickvirt_ClientArea($dual);
    check(isset($tabs['info'],$tabs['nat_acl']) && !isset($tabs['ipv6_acl']),
        'transport errors must fail closed without removing the other tabs');
    Client::$responses = [['code'=>200,'data'=>['showPanel'=>'true']]];
    check(!isset(oneclickvirt_ClientArea($dual)['ipv6_acl']),
        'only a boolean controller capability should display the tab');
    \think\Db::$hostRows[841]['assignedips'] = '2001:db8::bad';
    Client::$responses = [['code'=>200,'data'=>['showPanel'=>true,'address'=>'2001:db8::41','secret'=>'never-render']]];
    $panel = oneclickvirt_ClientAreaOutput($dual, 'ipv6_acl');
    check(oneclickvirt_ClientAreaOutput($dual, 'nat_acl')['template'] === 'templates/nat.html'
        && $panel['template'] === 'templates/ipv6.html'
        && $panel['vars']['initial_public_ipv6'] === '2001:db8::41'
        && strpos(json_encode($panel), 'never-render') === false,
        'IPv6 panel must use the verified address rather than saved NAT IP or credentials');
    Client::$responses = [['code'=>200,'data'=>['showPanel'=>false]]];
    check(oneclickvirt_ClientAreaOutput($ipv4Only, 'ipv6_acl') === '',
        'direct navigation cannot render the tab when the controller says unsupported');
    Client::$responses = [];
    $before = count(Client::$requests);
    \think\Db::$hostRows[841]['dcimid'] = 0;
    check(!isset(oneclickvirt_ClientArea($ipv4Only)['ipv6_acl']) && count(Client::$requests) === $before,
        'no instance binding means no tab and no capability request');
    \think\Db::$hostRows[841]['dcimid'] = 42;
    Client::$responses = [['code'=>200,'data'=>[['id'=>8,'hostPort'=>12443]]]];
    $before = count(Client::$requests);
    $ports = oneclickvirt_natlist($params + ['dcimid'=>999]);
    check($ports['status'] === 'success' && ($ports['data'][0]['id'] ?? 0) === 8
        && count(Client::$requests) === $before + 1
        && end(Client::$requests)[1] === '/api/v1/provisions/instances/42/ports'
        && end(Client::$requests)[2]['query'] === ['providerId'=>2,'domain'=>'test-841'],
        'NAT list must use only saved dcimid with its configured node');
    $GLOBALS['test_fields'] = ['post.guestPort'=>443,'post.protocol'=>'udp'];
    $before = count(Client::$requests);
    check(oneclickvirt_natadd($params)['status'] === 'error' && count(Client::$requests) === $before,
        'UDP disabled but request went to controller');
    Client::$responses = [['code'=>200,'data'=>['portId'=>8,'taskId'=>77]]];
    check(oneclickvirt_natadd($dual)['status'] === 'success', 'IPv4 NAT add unexpectedly failed');
    $request = end(Client::$requests);
    check($request[1] === '/api/v1/provisions/instances/42/ports'
        && $request[2]['json']['manualPortLimit'] === 3 && $request[2]['json']['ipv6Enabled'] === false
        && $request[2]['json']['udpEnabled'] === true, 'IPv4 NAT family or product policy missing');
    Client::$responses = [['code'=>200, 'data'=>['address'=>'', 'canApply'=>true, 'status'=>'available']]];
    $ipv6 = oneclickvirt_ipv6info($params);
    check($ipv6['status'] === 'success' && $ipv6['data']['address'] === '' && $ipv6['data']['canApply']
        && end(Client::$requests)[0] === 'GET' && end(Client::$requests)[1] === '/api/v1/provisions/instances/42/ipv6',
        'opening the IPv6 tab must only read status, never request an address');
    $GLOBALS['test_fields'] = ['post.guestPort'=>443, 'post.address'=>'2001:db8::9999', 'post.id'=>999];
    Client::$responses = [['code'=>200, 'data'=>['status'=>'queued']]];
    check(oneclickvirt_ipv6apply($params)['status'] === 'success', 'independent IPv6 request failed');
    $request = end(Client::$requests);
    check($request[0] === 'POST' && $request[1] === '/api/v1/provisions/instances/42/ipv6'
        && $request[2]['query'] === ['providerId'=>2,'domain'=>'test-841'] && !isset($request[2]['json']),
        'independent IPv6 must use the saved scope and must not submit a browser-supplied address or port');
    $GLOBALS['test_fields'] = ['post.portId'=>8];
    Client::$responses = [['code'=>200,'data'=>['taskId'=>79]]];
    check(oneclickvirt_natdel($params)['status'] === 'success' && end(Client::$requests)[1] === '/api/v1/provisions/instances/42/ports/8',
        'wrong owned port deletion route');
    $GLOBALS['test_fields'] = ['post.domainName'=>'vm.example.test','post.internalPort'=>8080,'post.internalIP'=>'192.0.2.91'];
    Client::$responses = [['code'=>200,'data'=>['id'=>2]]];
    check(oneclickvirt_proxyadd($params)['status'] === 'success' &&
        !isset(end(Client::$requests)[2]['json']['internalIP']), 'proxy may not accept an arbitrary target');
    Client::$responses = [['code'=>200,'data'=>['taskId'=>9,'status'=>'queued']]];
    check(oneclickvirt_Reinstall($params + ['reinstall_os'=>'debian:12'])['status'] === 'success' &&
        end(Client::$requests)[1] === '/api/v1/provisions/instances/42/reinstall', 'reinstall bypassed provision');
    \think\Db::$hostRows[841]['domainstatus'] = 'Suspended';
    $before = count(Client::$requests);
    Client::$responses = [];
    check(oneclickvirt_natdel($params)['status'] === 'error' && count(Client::$requests) === $before,
        'suspended orders cannot mutate NAT rules');
    Client::$responses = [$boundGuest, ['code'=>200,'data'=>['usedMB'=>1024,'limitMB'=>2048,'remainingMB'=>1024]]];
    $info = oneclickvirt_getinfo($params + ['domainstatus'=>'Suspended']);
    check($info['status'] === 'success' && $info['data']['password'] === '' && Client::$responses === [],
        'suspended orders must not fetch the guest password');
    $GLOBALS['test_fields'] = ['post.password'=>'NewPass!9','post.password2'=>'OtherPass!9'];
    check(oneclickvirt_modifypass($params + ['domainstatus'=>'Active'])['status'] === 'error', 'accepted mismatched passwords');
    $pendingData = ['code'=>200, 'data'=>['status'=>'running','taskId'=>99,'domain'=>'test-841','instanceId'=>42]];
    \think\Db::$hostRows[841] = ['serverid'=>3,'domain'=>'test-841','dcimid'=>0,'domainstatus'=>'Pending','password'=>'','port'=>0];
    Client::$responses = [$pendingData];
    $status = oneclickvirt_Status($params);
    $savedOrder = \think\Db::$hostRows[841];
    check($status['data']['des'] === '正在开通' && $savedOrder['dcimid'] === 42 &&
        $savedOrder['domainstatus'] === 'Pending' && $savedOrder['password'] === '' && $savedOrder['port'] === 0,
        'early instance ID must not activate the order or populate connection fields');
    $before = count(Client::$requests);
    Client::$responses = [$pendingData];
    oneclickvirt_Status($params);
    check(count(Client::$requests) === $before + 1 && strpos(end(Client::$requests)[1], '/provisions/') !== false,
        'early dcimid must still display provisioning progress until activation');
    $changed = $pendingData;
    $changed['data']['instanceId'] = 88;
    Client::$responses = [$changed];
    oneclickvirt_Status($params);
    check(\think\Db::$hostRows[841]['dcimid'] === 42, 'early polling overwrote an existing binding');
    oneclickvirt_noteTerminalFailure($params + ['notes'=>null], ['code'=>200, 'data'=>['status'=>'failed','taskId'=>99]]);
    check(strpos(\think\Db::$hostRows[841]['notes'] ?? '', '开通失败') !== false
        && \think\Db::$hostRows[841]['domainstatus'] === 'Pending',
        'a failed task must still be noted even after early dcimid binding');
    $completed = $live;
    $completed['data']['domain'] = 'test-841';
    $stopped = $completed;
    $stopped['data']['instance']['status'] = 'stopped';
    Client::$responses = [];
    $problem = oneclickvirt_syncResult($params, $stopped);
    check($problem['activationIssue'] === 'not-running' && Client::$responses === [],
        'a stopped pending instance should not fetch credentials or activate');
    $noteRow = $params + ['notes' => \think\Db::$hostRows[841]['notes']];
    oneclickvirt_noteActivationIssue($noteRow, $problem);
    $notes = \think\Db::$hostRows[841]['notes'];
    check(strpos($notes, '尚未运行') !== false && strpos($notes, '开通失败') !== false,
        'delivery note erased earlier operator or task notes');
    $noteRow['notes'] = $notes;
    $before = \think\Db::$updates;
    oneclickvirt_noteActivationIssue($noteRow, $problem);
    check(\think\Db::$updates === $before, 'duplicate delivery note was written');
    Client::$responses = [['code'=>403, 'msg'=>'never-copy-this-upstream-body']];
    $problem = oneclickvirt_syncResult($params, $completed);
    check($problem['activationIssue'] === 'access-denied' && strpos($problem['msg'], 'never-copy') === false,
        'credential error lost its safe diagnosis or exposed the upstream body');
    oneclickvirt_noteActivationIssue($noteRow, $problem);
    $notes = \think\Db::$hostRows[841]['notes'];
    check(strpos($notes, '无权读取') !== false && strpos($notes, 'never-copy') === false &&
        substr_count($notes, '[OneClickVirt 交付]') === 1 && strpos($notes, '开通失败') !== false,
        'delivery note should replace only its own prior message and contain no upstream data');
    Client::$responses = [['code'=>200, 'data'=>['password'=>'']]];
    $problem = oneclickvirt_syncResult($params, $completed);
    check($problem['activationIssue'] === 'credentials-missing' &&
        \think\Db::$hostRows[841]['domainstatus'] === 'Pending' &&
        \think\Db::$hostRows[841]['password'] === '',
        'an empty credential must not activate the order');
    Client::$responses = [];
    $foreign = $completed;
    $foreign['data']['domain'] = 'test-999';
    check(oneclickvirt_syncResult($params, $foreign)['activationIssue'] === 'order-changed',
        'an unrelated result must not write credentials to this order');
    $before = \think\Db::$updates;
    Client::$responses = [$completed, ['code'=>200,'data'=>['password'=>'fixture-final-password']]];
    check(oneclickvirt_Sync($params)['status'] === 'success' &&
        \think\Db::$hostRows[841]['domainstatus'] === 'Active' &&
        \think\Db::$hostRows[841]['password'] === cmf_encrypt('fixture-final-password') &&
        \think\Db::$updates === $before + 1,
        'successful order must save encrypted credentials and activate in the same update');
    \think\Db::$hostRows[841] = ['serverid'=>3,'domain'=>'test-841','dcimid'=>null,'domainstatus'=>'Pending'];
    $pendingData['data']['domain'] = 'test-999';
    Client::$responses = [$pendingData];
    oneclickvirt_Status($params);
    check(\think\Db::$hostRows[841]['dcimid'] === null, 'a different order populated dcimid');
    foreach (glob(dirname(__DIR__) . '/oneclickvirt/templates/*.html') as $template) {
        $html = file_get_contents($template);
        check(strpos($html, 'location.search') === false && strpos($html, 'password=') === false &&
            strpos($html, 'Authorization') === false, 'a customer template must not read or construct credential URLs');
    }
    echo "Mofang module tests passed\n";
}
