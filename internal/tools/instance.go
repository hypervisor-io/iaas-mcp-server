package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Golden instance tools. These mirror the iaas_instance provider resource's
// semantics exactly: the TWO-PHASE async create (record row -> deploy OS ->
// poll task to "completed"), the bare-model get, and the confirm-gated async
// delete that converges on a 404. Same endpoints, same required fields, same
// waiter predicates.

// ── inputs / outputs ────────────────────────────────────────────────────────

// CreateInstanceInput is user.instance.create's arguments. location_id,
// plan_id, and image_id are required (phase 1 records the row from
// location+plan; phase 2 deploys the OS from image). The rest are optional and
// mirror the provider's plan fields.
type CreateInstanceInput struct {
	LocationID  string   `json:"location_id" jsonschema:"UUID of the location/region to deploy in"`
	PlanID      string   `json:"plan_id" jsonschema:"UUID of the instance plan (sizing)"`
	ImageID     string   `json:"image_id" jsonschema:"UUID of the OS image to deploy"`
	VPCID       string   `json:"vpc_id,omitempty" jsonschema:"optional UUID of a VPC to attach at create time"`
	VPCSubnetID string   `json:"vpc_subnet_id,omitempty" jsonschema:"optional UUID of a VPC subnet (required with vpc_id)"`
	Hostname    string   `json:"hostname,omitempty" jsonschema:"optional hostname, a host name (RFC 1123): letters, digits and hyphens, dots between parts, each part 1-63 characters without a hyphen at either end, 253 in all; an underscore or other character is refused with 422 invalid_hostname"`
	SSHKeys     []string `json:"ssh_keys,omitempty" jsonschema:"optional list of SSH key UUIDs to install"`
	Timezone    string   `json:"timezone,omitempty" jsonschema:"optional IANA timezone, e.g. Europe/London"`
	Firmware    string   `json:"firmware,omitempty" jsonschema:"optional firmware, bios or uefi (default bios; a uefi-only image defaults to uefi). A choice the image's boot_mode cannot start is refused with 422 firmware_unsupported_by_image"`
	Idempotent
	Cloudcfg string `json:"cloudcfg,omitempty" jsonschema:"optional cloud-init user-data (YAML or JSON), for example starting with #cloud-config; not a script. runcmd, bootcmd, write_files, packages, users and ssh_authorized_keys must be lists. A wrong document is refused with 422 invalid_cloud_config naming the key or line"`
}

// validateFirmware refuses a firmware other than bios or uefi before any call (IMAGE-BOOT-MODE). Empty means "not chosen".
func validateFirmware(firmware string) error {
	if firmware == "" || firmware == "bios" || firmware == "uefi" {
		return nil
	}
	return fmt.Errorf("firmware must be bios or uefi, got %q", firmware)
}

// GetInstanceInput identifies one instance.
type GetInstanceInput struct {
	ID string `json:"id" jsonschema:"UUID of the instance"`
}

// ListInstancesInput takes no arguments (tenant scope is implicit in the token).
type ListInstancesInput struct {
	ListLimit
}

// DeleteInstanceInput is confirm-gated: Confirmation is embedded so the
// framework refuses the delete unless confirm:true is supplied.
type DeleteInstanceInput struct {
	ID string `json:"id" jsonschema:"UUID of the instance to delete"`
	Confirmation
}

// InstanceResult wraps a single instance object (the bare SHOW model).
type InstanceResult struct {
	Instance map[string]any `json:"instance"`
}

// InstanceListResult wraps the instance list plus its count.
type InstanceListResult struct {
	ListMeta
	Instances []map[string]any `json:"instances"`
	Count     int              `json:"count"`
}

// DeleteResult reports a converged delete.
type DeleteResult struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
	// Backups is the delete_backups outcome of a managed database delete
	// ({deleted, remaining, reason?}); absent for every other delete.
	Backups map[string]any `json:"backups,omitempty"`
}

// ── handlers ────────────────────────────────────────────────────────────────

// createInstance runs the provider's two-phase create then hydrates the result
// from SHOW. Phase 1 records the row (sync, returns id); phase 2 deploys the OS
// (async, returns task_id); the waiter converges on task status "completed".
func createInstance(ctx context.Context, cl *client.Client, in CreateInstanceInput) (InstanceResult, error) {
	if err := validateFirmware(in.Firmware); err != nil {
		return InstanceResult{}, err
	}
	// PHASE 1: record the instance row (sync, returns id).
	phase1 := map[string]any{
		"location_id": in.LocationID,
		"plan_id":     in.PlanID,
	}
	if in.VPCID != "" {
		phase1["vpc_id"] = in.VPCID
	}
	if in.VPCSubnetID != "" {
		phase1["vpc_subnet_id"] = in.VPCSubnetID
	}
	if in.Hostname != "" {
		phase1["hostname"] = in.Hostname
	}

	// 3397-CREATE-IDEM: the create carries an Idempotency-Key (the caller's
	// idempotency_key, else a fresh one per tool call) so a retried call is
	// replayed by the platform instead of creating a second, billed instance.
	created, err := cl.CreateCSInstanceWithKey(ctx, phase1, IdempotencyKeyFromContext(ctx))
	if err != nil {
		return InstanceResult{}, err
	}
	id, _ := created["id"].(string)
	if id == "" {
		return InstanceResult{}, fmt.Errorf("create response did not include an instance id")
	}

	// PHASE 2: deploy the OS (async, returns a top-level task_id).
	phase2 := map[string]any{"image_id": in.ImageID}
	if len(in.SSHKeys) > 0 {
		phase2["ssh_keys"] = in.SSHKeys
	}
	if in.Hostname != "" {
		phase2["hostname"] = in.Hostname
	}
	if in.Timezone != "" {
		phase2["timezone"] = in.Timezone
	}
	if in.Cloudcfg != "" {
		phase2["cloudcfg"] = in.Cloudcfg
	}
	if in.Firmware != "" {
		phase2["firmware"] = in.Firmware
	}

	deployResp, err := cl.DeployInstance(ctx, id, phase2)
	if err != nil {
		// The record exists but was not deployed (for example a hostname or cloudcfg the panel refused with 422).
		return InstanceResult{}, fmt.Errorf("instance %s was recorded but not deployed (fix the input and call user.instance.deploy with this id, or delete it): %w", id, err)
	}
	taskID, _ := deployResp["task_id"].(string)
	if taskID == "" {
		return InstanceResult{}, fmt.Errorf("deploy response did not include a task_id")
	}

	// ASYNC convergence: poll the deploy task until "completed" (fail "failed").
	if err := waitForInstanceDeploy(ctx, cl, id, taskID, defaultCreateTimeout); err != nil {
		return InstanceResult{}, fmt.Errorf("instance %s deploy task %s did not complete: %w", id, taskID, err)
	}

	// Hydrate from the now-deployed instance (bare SHOW model).
	obj, err := cl.GetInstance(ctx, id)
	if err != nil {
		return InstanceResult{}, err
	}
	return InstanceResult{Instance: obj}, nil
}

// getInstance returns the bare instance model; a 404 maps to a not-found error.
func getInstance(ctx context.Context, cl *client.Client, in GetInstanceInput) (InstanceResult, error) {
	obj, err := cl.GetInstance(ctx, in.ID)
	if err != nil {
		return InstanceResult{}, err
	}
	return InstanceResult{Instance: obj}, nil
}

// listInstances returns every instance visible to the token (auto-paginated).
func listInstances(ctx context.Context, cl *client.Client, _ ListInstancesInput) (InstanceListResult, error) {
	items, err := cl.ListCSInstances(ctx)
	if err != nil {
		return InstanceListResult{}, err
	}
	return InstanceListResult{Instances: items, Count: len(items)}, nil
}

// deleteInstance enqueues the delete then converges on a 404. A repeated delete
// answered 409 delete_in_progress counts as accepted (the client absorbs it). Confirm-gated by
// the framework (DeleteInstanceInput embeds Confirm).
func deleteInstance(ctx context.Context, cl *client.Client, in DeleteInstanceInput) (DeleteResult, error) {
	if err := cl.DeleteCSInstance(ctx, in.ID); err != nil {
		return DeleteResult{}, err
	}
	if err := waitForInstanceGone(ctx, cl, in.ID, defaultDeleteTimeout); err != nil {
		// The panel gave up: the instance still exists. Report its own
		// sentence (delete_error) and that a new delete starts a new attempt.
		var failed *client.InstanceDeleteError
		if errors.As(err, &failed) {
			return DeleteResult{}, failed
		}
		return DeleteResult{}, fmt.Errorf("instance %s was not removed: %w", in.ID, err)
	}
	return DeleteResult{ID: in.ID, Deleted: true}, nil
}

// registerInstanceTools registers the four golden instance tools.
func registerInstanceTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{
		Name: "user.instance.create",
		Description: "Create and deploy a Cloud Service instance (VM). Records the instance, deploys the " +
			"OS image, and waits until the deploy task completes; returns the deployed instance. The hostname and cloudcfg " +
			"are checked by the platform: a hostname that is not a host name (RFC 1123, no underscore) is refused with 422 " +
			"invalid_hostname before anything is created; a wrong cloudcfg is refused with 422 invalid_cloud_config after the " +
			"instance record was created (the error names its id: fix the input and call user.instance.deploy, or delete it).",
	}, createInstance)

	Register(s, deps, Spec{
		Name:        "user.instance.list",
		Description: "List all Cloud Service instances owned by the caller.",
	}, listInstances)

	Register(s, deps, Spec{
		Name: "user.instance.get",
		Description: "Get a single Cloud Service instance by its UUID. While a delete is running the instance " +
			"shows delete_state \"deleting\"; if the platform gave up it shows delete_state \"failed\" with " +
			"delete_error (plain sentence), delete_reason and delete_attempts, and the instance keeps running. " +
			"All four are null for an ordinary instance. A deleted instance answers not found.",
	}, getInstance)

	Register(s, deps, Spec{
		Name: "user.instance.delete",
		Description: "Delete a Cloud Service instance and wait until it is fully removed. DESTRUCTIVE and " +
			"irreversible: requires \"confirm\": true. The platform accepts the delete first and the host confirms " +
			"it later, so this waits for the instance to disappear. Calling it again while a delete is running is " +
			"safe (the platform answers \"delete_in_progress\", treated as accepted). If the platform gives up " +
			"after its own retries, the instance is marked delete_state \"failed\" with a plain delete_error, keeps " +
			"running, and this tool fails at once with that text; calling it again starts a new attempt.",
		Destructive: true,
	}, deleteInstance)
}
