<?php

/**
 * Optional adapter for the billing-side OneClickVirt PHP module.
 * Uses its existing authenticated oneclickvirt_request() transport.
 * Keep TLS certificate verification enabled in that transport.
 */

function oneclickvirt_provisionReference($serverId, $hostId)
{
    $serverId = (int) $serverId;
    $hostId = (int) $hostId;
    if ($serverId < 1 || $hostId < 1) {
        throw new InvalidArgumentException('Both server ID and host ID are required.');
    }
    return 'mofang:' . $serverId . ':' . $hostId;
}

function oneclickvirt_submitProvision($params, $serverId, $body)
{
    $ref = oneclickvirt_provisionReference($serverId, $params['hostid'] ?? 0);
    $body['externalRef'] = $ref;
    return oneclickvirt_request($params, 'POST', '/api/v1/provisions', [
        'headers' => ['Idempotency-Key' => $ref],
        'json' => $body,
    ]);
}

function oneclickvirt_readProvision($params, $serverId)
{
    $ref = oneclickvirt_provisionReference($serverId, $params['hostid'] ?? 0);
    return oneclickvirt_request($params, 'GET', '/api/v1/provisions/by-external-ref', [
        'query' => ['externalRef' => $ref],
    ]);
}

/**
 * Returns a disposition for the caller's existing cron/notification policy.
 * Only a verified terminal failure should mark an order failed.
 */
function oneclickvirt_reconcileProvision($params, $serverId)
{
    $res = oneclickvirt_readProvision($params, $serverId);
    if (!is_array($res) || (int) ($res['code'] ?? 0) !== 200 || !is_array($res['data'] ?? null)) {
        return ['state' => 'unresolved'];
    }
    $data = $res['data'];
    $status = $data['status'] ?? '';
    if (in_array($status, ['queued', 'running'], true)) {
        return ['state' => 'waiting'];
    }
    if (in_array($status, ['failed', 'cancelled'], true)) {
        return ['state' => $status, 'msg' => $data['error']['message'] ?? '开通未完成'];
    }
    $id = (int) ($data['instanceId'] ?? 0);
    if ($status !== 'succeeded' || $id < 1 || !is_array($data['instance'] ?? null)) {
        return ['state' => 'unresolved'];
    }
    oneclickvirt_updateHost($params, ['dcimid' => $id]);
    oneclickvirt_syncHost($params, $data['instance']);
    return ['state' => 'succeeded', 'instanceId' => $id];
}
