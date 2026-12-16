<?php
namespace GuzzleHttp {
    final class Client {
        public static $requests = [];
        public static $responses = [];
        public function __construct($options) {
            if ($options['verify'] !== true || $options['allow_redirects'] !== false) {
                throw new \RuntimeException('transport must verify certificates and refuse redirects');
            }
        }
        public function request($method, $path, $options) {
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

namespace {
    use GuzzleHttp\Client;
    require dirname(__DIR__, 3) . '/oneclickvirt.php';

    function check($condition, $msg) {
        if (!$condition) { throw new RuntimeException($msg); }
    }
    $params = [
        'serverid' => 3, 'hostid' => 841, 'domain' => 'test-841',
        'server_ip' => 'panel.example.test', 'secure' => 1,
        'configoptions' => ['provider_id' => 2, 'image' => 'debian:12', 'traffic' => '100'],
    ];
    check(array_keys(oneclickvirt_ConfigOptions()) === [
        'provider_id', 'image', 'cpus', 'memory', 'disk', 'bandwidth', 'instance_type', 'network_type',
        'nat_limit', 'udp_enabled', 'traffic',
    ], 'configuration slots moved');
    $raw = str_repeat('a', 64); // synthetic test credential
    $file = tempnam(sys_get_temp_dir(), 'mofang-credentials-');
    register_shutdown_function(function () use ($file) { @unlink($file); });
    define('ONECLICKVIRT_MOFANG_CREDENTIALS_FILE', $file);
    $config = json_encode(['3' => ['token' => $raw, 'origin' => 'https://panel.example.test']]);
    file_put_contents($file, $config);
    chmod($file, 0600);
    Client::$responses = [['code' => 200, 'data' => ['status' => 'queued', 'taskId' => 4]]];
    check(oneclickvirt_CreateAccount($params)['status'] === 'success', 'async acceptance');
    check(count(Client::$requests) === 1, 'must not request a login token');
    $req = Client::$requests[0];
    check(($req[2]['headers']['Authorization'] ?? '') === 'Bearer ' . $raw, 'token truncated or omitted');
    check($req[1] === '/api/v1/provisions' && $req[2]['headers']['Idempotency-Key'] === 'mofang:3:841', 'wrong admission route or key');
    check($req[2]['json']['externalRef'] === 'mofang:3:841' && $req[2]['json']['trafficLimitMB'] === 102400, 'wrong quota/reference');

    Client::$responses = [['code' => 200, 'data' => ['status' => 'running']]];
    check(oneclickvirt_Status($params)['data']['des'] === '正在开通', 'pending counted as failed');
    $last = end(Client::$requests);
    check($last[1] === '/api/v1/provisions/by-external-ref' && $last[2]['query']['externalRef'] === 'mofang:3:841', 'not exact lookup');

    $live = ['code' => 200, 'data' => [
        'status' => 'succeeded', 'provisionId' => 'billing-item', 'instanceId' => 42,
        'instance' => ['id' => 42, 'status' => 'running'],
    ]];
    Client::$responses = [$live];
    $before = count(Client::$requests);
    $console = oneclickvirt_Vnc($params);
    check($console['url'] === 'https://panel.example.test:443/#/admin/instances?consoleInstanceId=42'
        && $console['pass'] === '' && count(Client::$requests) === $before + 1,
        'console link must use local admin login and never request or return a ticket');
    $before = count(Client::$requests);
    $insecure = array_replace($params, ['secure' => false]);
    check(oneclickvirt_Vnc($insecure)['status'] === 'error' && count(Client::$requests) === $before,
        'must reject plain HTTP before sending admin credentials');
    Client::$responses = [$live, ['code' => 409, 'errorCode' => 'TRAFFIC_LOCKED']];
    check(oneclickvirt_On($params)['status'] === 'error', 'start bypasses quota');
    Client::$responses = [$live, ['code' => 200]];
    check(oneclickvirt_SuspendAccount($params)['status'] === 'success', 'billing stop failed');
    $last = end(Client::$requests);
    check($last[1] === '/api/v1/provisions/billing-item/stop', 'billing stop must suppress automatic restart');
    Client::$responses = [['code' => 200, 'data' => ['providerId' => 2]]];
    check(oneclickvirt_TestLink($params)['data']['server_status'] === 1, 'scoped credential ping failed');
    $before = count(Client::$requests);
    check(oneclickvirt_TestLink(array_replace($params, ['server_ip' => 'other.example.test']))['data']['server_status'] === 0
        && count(Client::$requests) === $before, 'wrong origin received the credential');
    check(oneclickvirt_TestLink(array_replace($params, ['serverid' => 4]))['data']['server_status'] === 0
        && count(Client::$requests) === $before, 'another server received the credential');
    chmod($file, 0644);
    check(oneclickvirt_TestLink($params)['data']['server_status'] === 0
        && count(Client::$requests) === $before, 'world-readable credentials were accepted');
    chmod($file, 0600);
    $_SERVER['DOCUMENT_ROOT'] = dirname($file);
    check(oneclickvirt_TestLink($params)['data']['server_status'] === 0
        && count(Client::$requests) === $before, 'a file under the site root was accepted');
    unset($_SERVER['DOCUMENT_ROOT']);
    file_put_contents($file, '{invalid json');
    check(oneclickvirt_TestLink($params)['data']['server_status'] === 0
        && count(Client::$requests) === $before, 'malformed credential configuration was accepted');
    unlink($file);
    check(oneclickvirt_TestLink(array_replace($params, ['server_password' => 'must-not-fallback']))['data']['server_status'] === 0
        && count(Client::$requests) === $before, 'missing secret fell back to password login');
    echo "Mofang module tests passed\n";
}
