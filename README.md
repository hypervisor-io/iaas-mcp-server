<div align="center">

# iaas-mcp-server

**A remote, stateless Streamable-HTTP [MCP](https://modelcontextprotocol.io) server that exposes the Hypervisor.io cloud platform to AI agents.**

380 tools (309 user + 71 curated admin) over the platform REST API, backed by the
same tested API client as the OpenTofu provider.

</div>

---

`iaas-mcp-server` lets an AI agent (any MCP client - hosted connector, IDE
extension, or stdio bridge) manage real infrastructure on the Hypervisor.io platform: create and
manage instances, VPCs and subnets, Kubernetes clusters, managed databases, load
balancers, DNS, VPNs, object storage, volumes, autoscaling, and more. It speaks the
modern **Streamable-HTTP** MCP transport in **stateless** mode, so any request lands
on any replica and it scales horizontally with no session store.

It reuses the tested API client and async waiter from the OpenTofu provider
[`github.com/hypervisor-io/terraform-provider-iaas`](https://github.com/hypervisor-io/terraform-provider-iaas)
so the IaC provider and the MCP server call the platform API through one shared,
tested implementation. The API is the single source of truth; the provider and this
server are kept in lockstep with it by a CI gate (see [Tri-sync](#tri-sync)).

## Authentication

The server is a **Bearer pass-through**: it does not verify or store tokens. Every MCP
request must carry `Authorization: Bearer <platform-api-token>`; the server relays that
token to the platform API, which authorizes it. Token handling lives behind one seam
(`internal/iaasauth`), so a later OAuth 2.1 facade can replace it without touching any
tool.

Minting a token:

- **User token** (for `user.*` tools): create one in the platform panel under API
  tokens. By default it works from any IP; if you set `allowed_ips` on the token, the
  MCP server's egress IP must be in that list.
- **Admin token** (for `admin.*` tools): on the Master host run
  `php artisan api:admin-token generate`. Admin tokens are **IP-locked** to a
  registered IP, so the operator must register the MCP server's egress IP for that
  token. There is no client-side scope check: present a user token and `admin.*` tools
  return an authorization error with a hint; present an admin token and they work.

Never hard-code a token. The examples below read it from `$IAAS_API_TOKEN`.

## Running it

Requires Go 1.25+.

```bash
export IAAS_API_ENDPOINT="https://panel.example.com/api"   # required: platform API base URL
export IAAS_MCP_LISTEN=":8080"                             # optional (default shown)
export IAAS_API_TIMEOUT="30s"                              # optional (default shown)
export IAAS_API_INSECURE="false"                           # optional (default shown)

go build -o iaas-mcp-server .
./iaas-mcp-server
# or: go run .
```

Endpoints:

- `POST /mcp` - the Streamable-HTTP MCP endpoint. Requires `Authorization: Bearer`;
  a request without it gets an MCP auth error (HTTP 401).
- `GET /healthz` - a plain, unauthenticated liveness probe (returns `ok`).

The process shuts down gracefully on SIGINT/SIGTERM (draining in-flight requests).

### Environment variables

| Variable            | Required | Default | Meaning                                               |
|---------------------|----------|---------|-------------------------------------------------------|
| `IAAS_API_ENDPOINT` | yes      | -       | Base URL of the platform API (e.g. `https://panel.example.com/api`) |
| `IAAS_MCP_LISTEN`   | no       | `:8080` | Address the HTTP server binds to                      |
| `IAAS_API_TIMEOUT`  | no       | `30s`   | Per-request timeout to the platform API (Go duration) |
| `IAAS_API_INSECURE` | no       | `false` | Skip TLS verification on calls to the platform API (staging only) |

### Docker

```dockerfile
FROM golang:1.25 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /iaas-mcp-server .

FROM gcr.io/distroless/static
COPY --from=build /iaas-mcp-server /iaas-mcp-server
EXPOSE 8080
ENTRYPOINT ["/iaas-mcp-server"]
```

```bash
docker run --rm -p 8080:8080 -e IAAS_API_ENDPOINT="https://panel.example.com/api" iaas-mcp-server
```

## Tool surface

Tool names are `user.<family>.<action>` and `admin.<family>.<action>`. A grouped
sample (not exhaustive):

| Group | Example tools |
|-------|---------------|
| Instances | `user.instance.create`, `user.instance.list`, `user.instance.get`, `user.instance.delete` |
| VPC networking | `user.vpc.create`, `user.vpc.attach_instance`, `user.nat_gateway.create`, `user.instance_vpc.add_ip` |
| Custom IPv4 routing | `user.vpc_route_table.create`, `user.vpc_route.create`, `user.vpc_route_table.associate_subnet`, `user.vpc_subnet.effective_routes` ([contract](docs/vpc-route-tables.md)) |
| Firewall | `user.security_group.create`, `user.security_group.add_rule`, `user.ip_set.create`, `user.static_ip.allocate` |
| Kubernetes | `user.kubernetes_cluster.create`, `user.kubernetes_node_pool.create`, `user.kubernetes_cluster.kubeconfig`, `user.kubernetes_cluster.upgrade_workers` |
| Databases | `user.managed_database.create`, `user.managed_database.resize`, `user.db_replica.create`, `user.db_parameter_group.create` |
| Load balancers | `user.load_balancer.create`, `user.load_balancer.frontend_create`, `user.load_balancer.backend_create`, `user.load_balancer.target_create` |
| Storage | `user.volume.create`, `user.volume.snapshot_create`, `user.s3_bucket.create`, `user.s3_access_key.create` |
| DNS | `user.dns_zone.create`, `user.dns_record_set.create`, `user.dns_record.create`, `user.dns_zone.attach_vpc` |
| VPN | `user.vpn_gateway.create`, `user.vpn_gateway.add_peer`, `user.vpn_peering.create`, `user.vpn_gateway.peer_config`, `user.vpn_ipsec.create`, `user.vpn_ipsec.remote_settings` |
| Autoscaling | `user.autoscaling_group.create`, `user.autoscaling_policy.create`, `user.autoscaling_group.pause` |
| Compute add-ons | `user.image.create`, `user.docker_deployment.deploy_app`, `user.instance_backup_policy.create` |
| MicroVMs | `user.microvm.create`, `user.microvm.list`, `user.microvm.image.create`, `user.microvm.settings.get`, `user.microvm.settings.set` |
| Account / misc | `user.ssh_key.create`, `user.user_script.create`, `user.project.create`, `user.notification_channel.create`, `user.alert_rule.create` |
| Catalog (read-only) | `user.catalog.locations`, `user.catalog.plans`, `user.catalog.images`, `user.catalog.k8s_versions` |
| Admin (curated) | `admin.instance.list`, `admin.hypervisor.list`, `admin.hypervisor.set_maintenance`, `admin.rdns_request.process` |

Cross-cutting behavior every tool inherits:

Database operation admission: `user.managed_database.backup` supports full (default) and incremental, with shared atomic admission. It returns a tool error for HTTP 409 `backup_in_progress`, `database_busy`, `restore_not_activated`, `recovery_in_progress` or `pitr_reopen_in_progress`, and for unmet incremental prerequisites (`incremental_requires_policy`, `incremental_not_supported_on_replica`, `incremental_requires_pitr`, `incremental_requires_full_backup`). A MySQL or MariaDB incremental whose latest full backup cannot be built on is taken as a full backup and the message says so. It sends each backup request once; transport/5xx/invalid dispatch acknowledgements can keep a pending backup/task reservation. Inspect backups and tasks before retrying. User backup dispatch failures can answer HTTP 200 with `success: false` and a message; this is also a tool error. Acceptance is not completion. Restart, reset_password, resize and apply_parameter_group likewise return errors for `409 restore_not_activated` until a restore-to-new database successfully activates, including a failed restore.

Managed cache: `user.managed_database.create` takes `engine` `valkey` or `redis` with optional `cache_topology` (`standalone`), `persistence_mode` (`rdb` by default, `rdb+aof`, `none`) and `tls_mode` (`optional` by default, `required`; a public subnet always requires TLS). Results carry `connection_port`, 6380 for a cache that requires TLS. Cache ACL users are managed in the panel.

`user.managed_database.resize` waits for the outcome (`resize_pending`, also shown by get and list): the new plan is billed when the resize is done, and a failed resize is an error with the previous plan back. An older panel that sends no `resize_pending` does not report the outcome; the result message then says to check the tasks. `restart_required: true` means the size applies after `user.managed_database.restart`, which stops and starts the server.

- **Confirm gate on destructive ops.** Delete/deallocate tools refuse unless the call
  passes `"confirm": true`, so an agent cannot destroy on a slip.
- **Idempotency keys.** Mutating tools accept an optional `idempotency_key`; where the
  platform endpoint supports it (e.g. Kubernetes create/update/delete) it is threaded
  through so a retried call is deduplicated server-side.
- **Async convergence.** Create tools that enqueue a task poll to a terminal state and
  return the converged object (e.g. `user.instance.create` waits until the instance is
  `deployed`; `user.kubernetes_cluster.create` waits until `running`).
- **Error mapping.** Platform `401/403` becomes a scope/IP-lock hint, `422` surfaces
  field errors, `404` becomes not-found, `429` is surfaced as retryable.
- **Account on hold.** Reason `account_locked` (HTTP `403` on any call, `422` on a billed create) is a non-retryable error that tells the agent to stop and have the user open a support ticket.
- **Busy answers.** When the platform answers HTTP `409` with reason
  `address_reservation_busy` or `concurrent_update_retry` ("another request is in progress"; a
  `Retry-After` header names the wait), the server repeats the call up to two more times,
  honouring `Retry-After` (about six seconds in all). The platform guarantees nothing was
  created, changed or deleted on such an answer. If it is still busy, the tool returns the
  platform's message with a hint that repeating the same call is safe. No other `409` is
  repeated. A `500` with reason `database_error` is returned with the platform's fixed
  sentence and a hint to try again later.
- **Instance delete.** `user.instance.delete` waits until the instance answers not found. A
  repeated delete while one is running (HTTP `409`, reason `delete_in_progress`) counts as
  accepted. If the platform gives up after its own retries, the instance shows
  `delete_state` `failed` with `delete_error`, `delete_reason` and `delete_attempts`, keeps
  running, and the tool fails at once with that text; calling it again starts a new attempt.
  `user.instance.get` returns the same four fields (null for an ordinary instance). A delete
  refused with `409` `public_ip_operation_in_flight` (a public address change is still being
  applied) is returned with the wait the platform named; repeat the call after it.
- **Hostname and user data.** The platform checks an instance `hostname` as a host name
  (RFC 1123: letters, digits and hyphens, dots between parts, each part 1-63 characters
  without a hyphen at either end, 253 in all; upper case and a single part are fine, an
  underscore is not) wherever it is accepted, and a changed value only (the stored one is
  always accepted). A refusal is `422` with reason `invalid_hostname` and the sentence under
  `hostname`. `cloudcfg` (and a scaling group's `cloud_init`) is checked when submitted: it
  must be cloud-init YAML, not a script, with the list keys as lists; a refusal is `422` with
  reason `invalid_cloud_config` and the key or line named. When `user.instance.create` gets
  that second refusal the instance record already exists: the error names its id, fix the
  input and call `user.instance.deploy`, or delete it. A deploy task that still fails with
  `failure_reason` `invalid_cloud_config` carries the same message. An SSH key that is not an
  OpenSSH public key is `422` with `public_key` named.
- **Failed tasks.** The task tools return `message` and `failure_reason` as the platform
  sends them. `failure_reason` is one of a closed list (`detach_not_confirmed`,
  `detach_needs_stop`, `disk_target_in_use`, `no_space`, `device_busy`, `permission_denied`,
  `operation_timeout`, `instance_not_running`, `instance_not_found`, `resource_missing`,
  `node_unavailable`, `download_failed`, `node_worker_stopped`, `disk_state_unclear`,
  `server_unreachable`, `invalid_cloud_config`, `insufficient_free_memory`,
  `node_task_failed`) or null. `detach_not_confirmed` means the disk or volume is still
  attached; `detach_needs_stop` means the disk bus cannot be unplugged while the instance
  runs (stop it first); `disk_state_unclear` means the host could not tell which disk the
  instance holds (nothing was changed; retry or contact support). Volume attach and detach
  errors, and instance deploy waits, include the failed task's message and reason.

### Curated admin allowlist

`admin.*` is a deliberately narrow, safe allowlist (spec 17 decision D3): admin
**reads** (list/get/inspect/stats across instances, users, hypervisors, subnets, tasks,
plans, storages, etc.) plus three **reversible** safe mutations
(`admin.hypervisor.set_maintenance`, `admin.rdns_request.process`,
`admin.instance.change_resources`: RAM, vCPU, CPU and bandwidth of one instance, applied at its next stop and start). Deliberately **not**
exposed: any billing/credit mutation, user deletion, impersonation-token minting,
hypervisor destroy/decommission, bulk IP/subnet deletion, and other irreversible or
fleet-wide-risk operations.

## Clients

See [`docs/CLIENTS.md`](docs/CLIENTS.md) for copy-paste configs (remote connector,
stdio bridge, generic `mcp.json`), a `curl` smoke test, and a first-task
walkthrough.

## Tri-sync

The platform API is the source of truth for three consumers that must stay in lockstep:
the API itself, the OpenTofu provider, and this MCP server. A checked-in
`api-manifest.json` records, per endpoint, whether the provider and MCP cover or
explicitly exclude it. Three CI checks (one per repo) fail the build on drift, and a
release cannot ship with an endpoint that this server neither covers nor excludes. This
repo's leg is `internal/tools/manifest_coverage_test.go` (it asserts every
`mcp.status=="covered"` endpoint names a tool this server actually registers), against
a vendored copy of the manifest refreshed with `make sync-manifest`. See spec 17
(`17-opentofu-mcp-api-trisync.md`) in the platform repo.

## Development

```bash
make build   # go build
make vet     # go vet
make fmt     # gofmt -w
make test    # go test ./...
make check   # all of the above
```

CI (`.github/workflows/ci.yml`) runs `go build`, `go vet`, `gofmt -l`, and `go test` on
every push and PR - no external services required.

Run `go test ./internal/tools -run '^(TestImage_FilterByLocation|TestLocationChangelog)$'`
for the focused location regressions. These test uppercase UUIDs in requests and
responses across image pages and keep the location changelog entry present. They
run on a source snapshot without Git metadata or Git writes.

## License

See [LICENSE](LICENSE).
