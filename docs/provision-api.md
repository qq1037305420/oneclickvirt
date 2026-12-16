# Provision API for billing integrations

This module is additive. Existing login, admin instance, task, console, and
instance-operation APIs keep their routes and response formats. Provision
covers instance creation and reconciliation; it does not replace stop, start,
delete, port mapping, traffic accounting, or password management.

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
  policy and its own password; this API never accepts or returns passwords.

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

## Wiring the PHP billing module

Keep the existing `ConfigOptions()` order. No config slot or table column is
required. The [PHP adapter example](examples/mofang-provision.php) wraps the
existing transport and sync helpers without copying the older API calls.

1. In `CreateAccount`, stop checking for a same-name instance. Build the same
   existing create body and add the stable reference, e.g.
   `$body['externalRef'] = "mofang:{$serverId}:{$hostId}";`. Submit that body to
   `/api/v1/provisions` with the same string as `Idempotency-Key`. The billing
   caller can keep its existing “task submitted” acknowledgment.
2. In cron, include the server ID in the query, build the same reference, and
   call the exact lookup instead of scanning an instances list. Use the
   status table above. Only on failure/cancellation call the existing
   failure notification; “not yet found” is not evidence of failure.
3. On success write `dcimid` before calling the existing host sync routine.
   The response uses the IP and expiry field spellings that routine expects.
   A successful create task does not itself mean SSH is reachable; the
   instance's runtime state is returned separately. Password authority remains
   with the billing panel, and its existing password flow is unchanged.
