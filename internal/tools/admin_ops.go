package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Admin operations: self-provisioning packs (read), migrations (read), system
// logs (read), and reverse-DNS requests (read + a reversible approve/reject
// safe mutation). SP pack create/update/delete, migration start/rollback/stop,
// and rDNS zone/provider mutations are EXCLUDED (see admin-phase4-excluded.md).

func init() {
	toolRegistrars = append(toolRegistrars, registerAdminOpsTools)
}

// failureNote is appended to the descriptions of the task read tools. The tools
// return the task rows as the panel sends them, so message and failure_reason
// need no output-schema change; the text tells the model how to read them.
const failureNote = " A failed task carries a short plain message and a typed failure_reason (null when none): detach_not_confirmed (the disk or volume is STILL attached; shut the instance down and detach again), detach_needs_stop (the disk is on a bus that cannot be unplugged while the instance runs; nothing was changed, stop the instance and detach again), disk_target_in_use (the target is already used on the instance; nothing was attached, pick another target), no_space, device_busy, permission_denied, operation_timeout, instance_not_running, instance_not_found, resource_missing, node_unavailable, download_failed, node_worker_stopped, disk_state_unclear (the host could not tell which disk the instance holds; nothing was changed, retry or contact support), server_unreachable, invalid_cloud_config, insufficient_free_memory, node_task_failed. Both are passed through unchanged."

// EmailLogInput is the input of admin.system.email_log.
type EmailLogInput struct {
	ListLimit
	Status string `json:"status,omitempty" jsonschema:"optional delivery status filter: failed, sent or skipped (omit for every row)"`
}

// AdminRdnsProcessInput approves or rejects a pending reverse-DNS request. This
// is a reversible workflow decision, so it is confirm-gated and idempotency-key
// aware. action must be "approve" or "reject".
type AdminRdnsProcessInput struct {
	ID     string `json:"id" jsonschema:"UUID of the reverse-DNS request"`
	Action string `json:"action" jsonschema:"approve or reject"`
	Reason string `json:"reason,omitempty" jsonschema:"optional reason (shown to the requester)"`
	Confirmation
	Idempotent
}

// AdminInstanceResourcesInput changes the resources of an instance independently
// of its plan. Every field is optional (an omitted field keeps its value); at
// least one must be sent. sockets, cores and threads go together.
type AdminInstanceResourcesInput struct {
	ID          string `json:"id" jsonschema:"UUID of the instance"`
	RAM         *int64 `json:"ram,omitempty" jsonschema:"optional RAM in MB (64 to 524288)"`
	CPUCores    *int64 `json:"cpu_cores,omitempty" jsonschema:"optional vCPU count (1 to 64)"`
	CPUUnits    *int64 `json:"cpu_units,omitempty" jsonschema:"optional CPU weight (1 to 10000)"`
	CPUThrottle *int64 `json:"cpu_throttle,omitempty" jsonschema:"optional CPU throttle percentage (0 to 100)"`
	Bandwidth   *int64 `json:"bandwidth,omitempty" jsonschema:"optional bandwidth allowance in GB of the public interface"`
	Sockets     *int64 `json:"sockets,omitempty" jsonschema:"optional CPU sockets; send with cores and threads, their product must equal the resulting cpu_cores"`
	Cores       *int64 `json:"cores,omitempty" jsonschema:"optional cores per socket; send with sockets and threads"`
	Threads     *int64 `json:"threads,omitempty" jsonschema:"optional threads per core; send with sockets and cores"`
	Confirmation
	Idempotent
}

func adminChangeInstanceResources(ctx context.Context, cl *client.Client, in AdminInstanceResourcesInput) (AdminItemResult, error) {
	fields := map[string]int64{}
	for k, v := range map[string]*int64{"ram": in.RAM, "cpu_cores": in.CPUCores, "cpu_units": in.CPUUnits, "cpu_throttle": in.CPUThrottle,
		"bandwidth": in.Bandwidth, "sockets": in.Sockets, "cores": in.Cores, "threads": in.Threads} {
		if v != nil {
			fields[k] = *v
		}
	}
	if len(fields) == 0 {
		return AdminItemResult{}, fmt.Errorf("send at least one of ram, cpu_cores, cpu_units, cpu_throttle, bandwidth, or sockets, cores and threads")
	}
	return adminItem(cl.AdminChangeInstanceResources(ctx, in.ID, fields, IdempotencyKeyFromContext(ctx)))
}

func adminProcessRdnsRequest(ctx context.Context, cl *client.Client, in AdminRdnsProcessInput) (AdminItemResult, error) {
	if in.Action != "approve" && in.Action != "reject" {
		return AdminItemResult{}, fmt.Errorf("action must be \"approve\" or \"reject\", got %q", in.Action)
	}
	return adminItem(cl.AdminProcessRdnsRequest(ctx, in.ID, in.Action, in.Reason, IdempotencyKeyFromContext(ctx)))
}

func registerAdminOpsTools(s *mcp.Server, deps Deps) {
	// Self-provisioning packs (read).
	Register(s, deps, Spec{Name: "admin.self_provisioning_pack.list", Description: "List self-provisioning packs (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListSpPacks(ctx))
		})
	Register(s, deps, Spec{Name: "admin.self_provisioning_pack.get", Description: "Get a self-provisioning pack by UUID (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, in AdminIDInput) (AdminItemResult, error) {
			return adminItem(cl.AdminGetSpPack(ctx, in.ID))
		})

	// Migrations (read).
	Register(s, deps, Spec{Name: "admin.migration.list", Description: "List instance migrations (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListMigrations(ctx))
		})
	Register(s, deps, Spec{Name: "admin.migration.get", Description: "Get a migration by UUID (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, in AdminIDInput) (AdminItemResult, error) {
			return adminItem(cl.AdminGetMigration(ctx, in.ID))
		})
	Register(s, deps, Spec{Name: "admin.migration.logs", Description: "Get a migration's logs (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, in AdminIDInput) (AdminItemResult, error) {
			return adminItem(cl.AdminGetMigrationLogs(ctx, in.ID))
		})

	// System logs (read).
	//
	// admin_logs carries NO filter input schema: the underlying client call
	// (AdminGetAdminLogs -> doList, github.com/hypervisor-io/terraform-provider-iaas
	// client, a published/tagged dependency of this module, not a local
	// path) takes no query parameters at all and always auto-paginates the
	// full result set. The Master admin API gained several optional list
	// filters (search, from/to, user_id, action prefix, resource_type,
	// ip_address, target_user_id, guard, status) plus a nested target_user
	// object per row, but wiring real filtering into this tool would mean
	// either (a) reimplementing Master's filter semantics a second time in
	// Go against the already-fully-fetched rows (a drift risk the Master
	// side explicitly guards against with its own web/API equivalence
	// tests), or (b) extending the vendored client package, which requires
	// a new tagged terraform-provider-iaas release + a go.mod bump - out of
	// scope for this tool. So only the description is updated (documenting
	// the current response shape); no input fields were added.
	Register(s, deps, Spec{Name: "admin.system.admin_logs", Description: "List admin audit logs (admin); fetches every page up to limit (default 100, max 5000; truncated:true when more rows exist). Each row now includes a nested target_user {id, email} for the affected customer account, when resolved. For a filtered/bounded export, use the Master admin panel's CSV export instead.", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminGetAdminLogs(ctx))
		})
	Register(s, deps, Spec{Name: "admin.system.email_log", Description: "List the outgoing email log (admin). Optional status filter: failed, sent or skipped. Every row carries status (sent for rows written before the field existed; skipped for a client mail held back by the panel's Client emails switch) and error (null for sent rows, a cleaned one-line transport error for failed rows, the switch reason for skipped rows); mailer is the mailer name only. A failed or skipped row has an empty html_body and user_id may be empty or null (the recipient is not a panel user). Fetches every page up to limit (default 100, max 5000; truncated:true when more rows exist): filter by status to keep the answer small.", Admin: true},
		func(ctx context.Context, cl *client.Client, in EmailLogInput) (AdminListResult, error) {
			status := strings.TrimSpace(in.Status)
			if status != "" && status != "failed" && status != "sent" && status != "skipped" {
				return AdminListResult{}, fmt.Errorf("status must be \"failed\", \"sent\" or \"skipped\", got %q", in.Status)
			}
			return adminList(cl.AdminGetEmailLogByStatus(ctx, status))
		})
	Register(s, deps, Spec{Name: "admin.system.ip_log", Description: "List the IP audit log (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminGetIPLog(ctx))
		})

	// Instance resources: RAM, vCPU, CPU weight/throttle, bandwidth and topology, independent of the plan.
	Register(s, deps, Spec{
		Name: "admin.instance.change_resources",
		Description: "Change an instance's RAM, vCPU, CPU weight, CPU throttle, bandwidth or CPU topology independently of its plan (any subset; omitted fields keep their value; the plan stays). " +
			"The change is stored at once and reaches a running instance at its next stop and start; the answer's pending_restart says whether that restart is still due. " +
			"Refused with a typed reason when the instance is migrating, deleting, importing, has an active forge session or has a task running. A RAM or vCPU reduction takes effect at the next stop and start too. Requires \"confirm\": true.",
		Admin:       true,
		Destructive: true,
	}, adminChangeInstanceResources)

	// Reverse-DNS requests: read + safe approve/reject.
	Register(s, deps, Spec{Name: "admin.rdns_request.list", Description: "List pending reverse-DNS requests (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListRdnsRequests(ctx))
		})
	Register(s, deps, Spec{
		Name:        "admin.rdns_request.process",
		Description: "Approve or reject a reverse-DNS request (reversible workflow decision). Requires \"confirm\": true.",
		Admin:       true,
		Destructive: true,
	}, adminProcessRdnsRequest)
}
