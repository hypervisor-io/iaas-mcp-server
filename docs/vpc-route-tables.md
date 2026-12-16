# Custom IPv4 route table tools

All tools use the calling user's API token and the VPC's account and project permissions. They target the customer REST surface under `/api/vpc/{vpc_id}`. The API checks ownership, project visibility and target membership; hidden, foreign and unknown references answer the same `404 not_found`.

| Tool | Operation |
| --- | --- |
| `user.vpc_route_table.list` | List the VPC's main and custom tables |
| `user.vpc_route_table.create` | Create a table with a name of 1 to 100 characters |
| `user.vpc_route_table.get` | Read a table and its routes |
| `user.vpc_route_table.update` | Rename a table |
| `user.vpc_route_table.delete` | Delete an unassociated custom table; requires `confirm:true` |
| `user.vpc_route.create` | Add a route to a table |
| `user.vpc_route.delete` | Remove a route; requires `confirm:true` |
| `user.vpc_route_table.associate_subnet` | Associate a subnet with a table in the same VPC |
| `user.vpc_route_table.disassociate_subnet` | Restore main-table inheritance; requires `confirm:true` |
| `user.vpc_subnet.effective_routes` | Read a subnet's desired effective routing and sync state |

Tables return `{id,vpc_id,name,is_main,sync_state,revision,routes}`. Route rows contain `{id,route_table_id,destination_cidr,target_type,target_id}`. Writes return after the database commit; they do not wait or poll for routing application. Read the table or effective routes to observe `sync_state`: `pending`, `applied` or `failed`. Tables are unbilled. List, get and effective-routes reads remain available during capability loss and return a top-level `available` Boolean alongside their result, including explicit `false`. Only writes can return `409 vpc_route_tables_unavailable`. The current `sync_state` remains visible.

Routes accept a canonical IPv4 destination, including `0.0.0.0/0`, and a `target_type` of `natgw`, `vpn`, `instance` or `blackhole`. A blackhole has `target_id` omitted or null; the other types require the UUID of a viewable target in the same VPC. An instance target needs VPC source check disabled. With source check disabled, upload attribution by source address can shift to another instance in the same VPC. Local, fabric and VPN managed destinations keep priority over custom routes.

Effective routing includes `subnet_id`, the resolved `route_table_id`, `sync_state`, `revision` and `routes`. It includes an implicit unreachable default when no usable default is configured. Removing internet access never falls through to the platform default. Hidden target IDs and next-hop addresses are redacted by the API.

Existing `user.vpc_subnet.create` and `.update` accept optional `route_table_id`. Omission preserves the current association on update; explicit JSON null restores main-table inheritance. An association-only update needs no name:

```json
{"vpc_id":"VPC_UUID","id":"SUBNET_UUID","route_table_id":"TABLE_UUID"}
```

```json
{"vpc_id":"VPC_UUID","id":"SUBNET_UUID","route_table_id":null}
```

Routing failures preserve their API reason, including `route_overlaps_vpc`, `route_overlaps_vpn`, `route_target_source_check`, `route_target_not_attached` and `route_duplicate`. Nothing is silently retried. Field errors remain attached to the API error.

The pinned provider client already supports subnet map payloads but predates route-table methods. Route-table tools therefore use the existing `RawAPISource` seam with per-request credentials and the configured timeout and TLS mode. The dependency stays pinned, without local module replacements. Migrate these handlers to released client methods when available. The manifest remains the contract inventory; its MCP annotations name the tools above.

Unit coverage uses in-memory MCP sessions and local HTTP fakes. The acceptance test is an explicit skipped stub and never calls a live API.

Only active nodes with a metrics heartbeat count toward capability. Existing custom routing remains enforced on capable nodes; placing its instances or gateways on an incapable node returns `409 vpc_route_tables_unavailable`, and the admin panel warns about that node. Capability loss never restores legacy egress for an isolated subnet.

Association and disassociation require `vpcs.manage`; disassociation also requires `confirm:true`. A capable VPC supports at most 151 subnets (`409 subnet_limit_reached` for a 152nd). Detaching NAT from a subnet sharing an explicit NAT route can copy its table and move the subnet while preserving siblings. This produces drift for OpenTofu associations and an unmanaged copied table; review the resulting state before applying another plan.

An appliance forwarding the original source address needs SNAT or a subnet with a different route table to avoid a source-policy routing loop. Malformed success payloads and table rows without IDs are errors. Non-404 failures remain errors; an HTTP 404 preserves the typed missing-resource status even if an upstream response is not JSON.

Effective-route GET reads existing tables only. A missing inherited main table or referenced table returns uniform `404 not_found`; the tool preserves this typed error and does not attempt a create or repair. Normal VPC creation provisions main. A null target on a non-blackhole table route can mean deleted or invalid target (including source check being re-enabled), or lost view permission; the API does not distinguish the cause. With complete prior route state, OpenTofu retains that state with a warning and permits planning, without inferring deletion or replacement. An imported route whose first read has a null non-blackhole target still fails safely because its target is not yet known.

During a rolling release, upgrade participating KVM nodes before offering subset NAT gateway creation or any subnet detach, including public subnet detach. These operations require routing capability and otherwise return `409 vpc_route_tables_unavailable` without changing membership. Creating a new gateway in a VPC with existing routing intent preserves a missing main-table default; add an explicit route to restore egress. First initialization without prior intent still supplies the automatic default for attached subnets.

Every routing write, including DELETE of a route, table or association, requires current routing proof on the designated NAT gateway when present. An unreported gateway or missing proof returns `409 vpc_route_tables_unavailable` even when another participant is capable. The tools preserve this typed refusal without retrying or reporting a successful deletion. Retry after recovery or gateway movement to a capable member. Unrelated offline or unreported peers do not block healthy participants.

Existing same-kernel and same-boot proof can survive a transient probe failure or the first unsupported result without refreshing its original age. A second unsupported result revokes it. Collector outages preserve only proof valid when collection stopped, through one recovery collection cycle. New placement still needs fresh successful metrics.
