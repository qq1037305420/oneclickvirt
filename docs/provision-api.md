# Provision API for billing integrations

This module is additive. Existing login, admin instance, task, console, and
instance-operation APIs keep their routes and response formats. Provision
adds instance creation and reconciliation, a per-instance traffic quota, and
a scoped browser console. It reuses the existing task queue, traffic meter
and console relay instead of introducing parallel implementations.

Use HTTPS with certificate verification outside private or separately encrypted links.
A node-scoped administrator can provision only on nodes they own. The billing
reference and request are visible only to the operator identity that submitted
them, including when a token for that identity is rotated.

## Service authentication

The bundled Mofang PHP module signs in with its configured administrator
username and password using the existing `POST /api/v1/auth/login`. It sends
the resulting session JWT as `Authorization: Bearer` on same-origin Provision
requests. With an administrator session, `GET /api/v1/provisions/ping` confirms
authentication; per-order operations derive the node from the order owned by
that operator and still enforce node access. The module supports normal HTTP
for private networks or encrypted tunnels. It does not bypass login CAPTCHA
or disable HTTPS certificate verification.

Independent integrations can still use scoped service tokens:

An interactive administrator session can mint
`POST /api/v1/provision-tokens` with `{"name":"mofang","providerId":12,"expireDays":30}`.
The response contains the raw token once; the server stores its SHA-256 digest.
Expiry is required (1–90 days). Use `GET /api/v1/provision-tokens` for metadata
only, and `DELETE /api/v1/provision-tokens/{id}` to revoke a token. API tokens
cannot create, list, or revoke service tokens using those management routes.
To rotate an integration without losing its order lookup, use the same issuing
operator and bound node.

Send the token over HTTPS. The API accepts it only in an `Authorization: Bearer` header and only
on specific Provision method/route pairs. It is not accepted by legacy admin
APIs or console/SSH endpoints. A token cannot submit to another node or
access orders for another node or operator by UUID or external reference.
The transport check `GET /api/v1/provisions/ping` returns its assigned provider ID.
Existing administrator and legacy token routes are unchanged.

Provision routes for a completed order include `POST /{id}/power` (start/restart),
`POST /{id}/stop`, `DELETE /{id}`, and `PUT /{id}/resources` (CPU, MiB for memory
and disk, not rename/SSH/config fields), under `/api/v1/provisions`. The dedicated
`GET /{id}/access` endpoint returns only the guest password for the matched
order, with `Cache-Control: no-store`. It requires the owning administrator's
login JWT or the matching node-bound billing token.
Do not include it in logs or browser responses.

## Manage an existing instance by ID

For the bundled billing module, operations after provisioning use
`/api/v1/provisions/instances/{instanceId}` with `providerId` and the exact
stored `domain` as query parameters. These routes require an administrator
login session with access to the node; Provision service tokens cannot use
direct instance IDs. A Provision order is not required.

The direct routes cover `/power` (including stop), instance deletion,
`/resources`, `/traffic`, `/ports`, `/domains`, `/reinstall`,
`/password-reset`, and `/access`. They enforce the existing instance,
port, quota and authorization checks. The order-based routes below are
unchanged for other integrations.

## Look up by domain

`GET /api/v1/provisions/by-domain?providerId=12&domain=dev-841` matches the
exact submitted instance name on the specified node, for the owning operator.
It returns the usual order result plus `domain`. Multiple matching active
instances or orders return HTTP 409; the API never picks one automatically.
Once an order has a bound instance ID, a deleted instance is not replaced
by a different instance reusing the name. The existing UUID and legacy
reference lookups remain available for independent integrations.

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

- The bundled Mofang module omits `externalRef`, supplies a stable
  `Idempotency-Key`, and looks up by saved `domain` and node. Older integrations
  may still supply a stable billing reference and look it up explicitly.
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
  policy. Order submission and status never accept or return passwords.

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
| `queued`, `running` | When `data.instanceId` first appears, save it to `dcimid` without activating the order. Keep waiting and do not submit a second request. Respect `Retry-After` (3 seconds) for immediate polling; cron may check less often. |
| `succeeded` | Save `data.instanceId` to `dcimid` first. Use `data.instance` for IP addresses, SSH host/port, username and expiry. Later operations should use the numeric ID. |
| `failed`, `cancelled` | Mark the host pending/manual review and add one order note for the terminal task. See `data.error.code` and the admin task ID. A deliberate replacement needs a new reference and key after reconciliation. |
| `unknown`, HTTP 404, network error | Do not mark the host failed or create a replacement automatically. Inspect the original submission; retry an ambiguous POST only with the original reference, key and body. |

The worker saves the instance ID in the Provision record when it creates the
database row, then records success in the same transaction as task completion.
A queued response can still have a null `instanceId`. An assigned ID does not
mean the instance is ready; live details are not returned before success.

Deleting the task after success does not hide the instance or change the
order result. Deleting the instance itself leaves the successful ID but no
live `instance` object. After upgrade, completed legacy tasks that still
exist are backfilled into their orders. Missing legacy tasks cannot be used
to reconstruct an association. Normal old-task cleanup still preserves
linked tasks. Deleting a node or its data can still make reconciliation
unavailable and does not release the idempotency key.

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

Provision does not issue console tickets or expose a public console endpoint.
Mofang links to the existing OneClickVirt admin panel with only the numeric
instance ID as a navigation hint. The operator logs into OneClickVirt with
their own admin account. The existing admin console and provider ownership
checks still apply; a billing service account never becomes a browser session.

The panel and its VNC/terminal WebSocket use the same HTTPS origin. Forward
the WebSocket upgrade and preserve the public host and scheme in the reverse
proxy. No billing-origin allowlist or embedded noVNC is needed. The Mofang
link is for operators, not a single-sign-on link for customers.

## PHP module

See [Mofang installation and test instructions](../integrations/mofang/README.md).
