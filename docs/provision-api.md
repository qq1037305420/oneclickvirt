# Provision API for billing integrations

This module is additive. Existing login, admin instance, task, console, and
instance-operation APIs keep their routes and response formats. Provision
adds instance creation and reconciliation, a per-instance traffic quota, and
a scoped browser console. It reuses the existing task queue, traffic meter
and console relay instead of introducing parallel implementations.

Use HTTPS with certificate verification and an operator bearer token. A
node-scoped administrator can provision only on nodes they own. The billing
reference and request are visible only to the operator identity that submitted
them, including when a token for that identity is rotated.

## Submit

```http
POST /api/v1/provisions
Authorization: Bearer <operator-token>
Idempotency-Key: mofang:3:841
Content-Type: application/json
```

```json
{
  "externalRef": "mofang:3:841",
  "name": "dev-841",
  "provider_id": 12,
  "image": "debian:12",
  "cpu": 2,
  "memory": 1024,
  "disk": 10,
  "bandwidth": 100,
  "trafficLimitMB": 102400,
  "instance_type": "container",
  "network_type": "nat_ipv4",
  "billingManaged": true
}
```

- Base the external reference on stable billing IDs, e.g. software/tenant,
  OneClickVirt server connection, and host ID. Use the same reference on POST
  and in the cron job; a domain name or VM name isn't an identity.
- An omitted `Idempotency-Key` defaults to `externalRef`. For a network retry,
  keep the reference, key, and request fields unchanged. Payload, key, or
  reference collisions return HTTP 409, not another VM. Queue admission and
  the reference are committed together; if the queue rejects the request,
  neither is recorded. A failed admitted task is not silently queued again.
- `memory` is MB, `disk` is GB, and `bandwidth` is Mbps, matching the attached
  billing module. The provider applies its existing capacity and network rules.
- `billingManaged` defaults to true. At creation the instance gets a manual
  expiry ten years out, matching the billing module. With false it follows the
  node's normal expiry rules. The billing panel still owns renew/suspend/delete
  policy. The Provision API never accepts or returns passwords.

A new request normally receives HTTP **202** and a `Location` header; an
idempotent replay receives HTTP **200** with the current status. Both use body
`code: 200` so the existing PHP `oneclickvirt_ok()` recognizes acceptance.
**Accepted is not active.**

```json
{
  "code": 200,
  "data": {
    "provisionId": "a5eb541a-ecc5-43b5-bc55-4d662577205e",
    "externalRef": "mofang:3:841",
    "taskId": 531,
    "status": "queued",
    "progress": 0,
    "instanceId": null
  }
}
```

## Check status without listing instances

- `GET /api/v1/provisions/{provisionId}` for callers saving the returned ID.
- `GET /api/v1/provisions/by-external-ref?externalRef=mofang%3A3%3A841`
  for a billing cron job that only has its own record. This needs no
  additional field in the billing host table.

| Status | Billing behavior |
| --- | --- |
| `queued`, `running` | Keep waiting. Do not submit a second request. Respect `Retry-After` (3 seconds) for immediate polling; cron may check less often. |
| `succeeded` | Save `data.instanceId` to `dcimid` first. Use `data.instance` for IP addresses, SSH host/port, username and expiry. Later operations should use the numeric ID. |
| `failed`, `cancelled` | Mark the host pending/manual review and notify once. See `data.error.code` and the admin task ID. A deliberate replacement needs a new reference and key after reconciliation. |
| `unknown`, HTTP 404, network error | Do not mark the host failed or create a replacement automatically. Inspect the original submission; retry an ambiguous POST only with the original reference, key and body. |

A successful operation remains successful if its instance is deleted later;
in that case the ID remains, but the live `instance` object is absent. The
normal old-task cleanup does not prune tasks linked to these billing
records. Administrative deletion of a node or its data can still make
reconciliation unavailable; it never releases the idempotency key.

## Instance traffic

- Set optional `trafficLimitMB` at creation, or update it with
  `PUT /api/v1/provisions/{provisionId}/traffic` and
  `{"trafficLimitMB":102400}`. Units are MiB (100 GiB = 102400 MiB).
  Zero or omission on POST means no instance quota. A nonzero quota
  requires traffic control enabled on the node, and a working pmacct collector.
- `GET /api/v1/provisions/{provisionId}/traffic` returns the configured limit,
  metered usage, remaining quota, current cycle dates, and whether the
  instance or its node is already restricted. `overQuota` compares the
  current usage against the instance quota before the periodic enforcer
  catches up. Disabled metering reports `usedMB: null`. An unlimited
  instance has `remainingMB: null`.
- The node's counting direction, multiplier, reset day and over-limit action
  apply. For the old PHP module's counting behavior, select both directions,
  a multiplier of 1, and reset day 1. Select `stop` if excess traffic should
  cause a shutdown; a node-level traffic cap remains independent.
- `POST /api/v1/provisions/{provisionId}/stop` reuses the normal stop task.
  If traffic policy already stopped the instance, this call suppresses its
  automatic restart. Use this for a manual stop or billing suspension.

## Console

`POST /api/v1/provisions/{provisionId}/console` returns
`data.url` (relative to the OneClickVirt panel) and `data.expiresAt`.
Open the link as a standalone page on the **same** HTTPS origin as the API.
The two-minute ticket can connect only to the specified instance, and cannot
call admin, instance sharing, file transfer, or other management APIs. After
ticket exchange the WebSocket uses an HttpOnly cookie; the ticket is not in
the socket URL. Expiration applies to new connections, not an already open
console. Open a new link from billing if you need to reconnect after expiry.

The page offers VNC or an available serial/container terminal using the
existing provider console runtime; it does not start a VNC server or expose
a node port. If the node only exposes SPICE or its VNC target is down, check
the admin panel's console. The external reverse proxy must forward the WebSocket
upgrade and preserve the public Host and scheme. No cross-origin VNC allowlist
entry or noVNC wrapper in billing is needed.

## PHP module

See [Mofang installation and test instructions](../integrations/mofang/README.md).
