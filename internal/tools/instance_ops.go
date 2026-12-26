package tools

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Instance sub-resource tools (backups, disks, IPs, network, ISO, forge,
// deploy), closing coverage gaps. Deploy/self-deploy are async (poll the deploy
// task to completed, then return the instance). Backup/disk/iso/forge writes
// enqueue server-side work; most return {success,message} synchronously.

func init() {
	toolRegistrars = append(toolRegistrars, registerInstanceOpsTools)
}

// ── inputs ───────────────────────────────────────────────────────────────────

type InstanceIDInput struct {
	ID string `json:"id" jsonschema:"UUID of the instance"`
}

type InstanceDeployInput struct {
	ID       string   `json:"id" jsonschema:"UUID of the instance"`
	ImageID  string   `json:"image_id" jsonschema:"UUID of the OS image to deploy"`
	Hostname string   `json:"hostname,omitempty" jsonschema:"optional hostname, a host name (RFC 1123, no underscore): refused with 422 invalid_hostname otherwise"`
	Timezone string   `json:"timezone,omitempty" jsonschema:"optional IANA timezone"`
	SSHKeys  []string `json:"ssh_keys,omitempty" jsonschema:"optional SSH key UUIDs"`
	Firmware string   `json:"firmware,omitempty" jsonschema:"optional firmware, bios or uefi; omitted keeps the instance's own (an image that starts with one firmware only decides then). A choice the image's boot_mode cannot start is refused with 422 firmware_unsupported_by_image"`
}

type InstanceSelfDeployInput struct {
	ID       string `json:"id" jsonschema:"UUID of the self-provisioned instance"`
	ImageID  string `json:"image_id" jsonschema:"UUID of the OS image"`
	Hostname string `json:"hostname" jsonschema:"hostname for the rebuilt instance, a host name (RFC 1123, no underscore): refused with 422 invalid_hostname otherwise"`
}

type CreateInstanceBackupInput struct {
	ID           string `json:"id" jsonschema:"UUID of the instance"`
	Name         string `json:"name,omitempty" jsonschema:"optional backup name"`
	Description  string `json:"description,omitempty" jsonschema:"optional description"`
	Encrypted    *bool  `json:"encrypted,omitempty" jsonschema:"encrypt the backup"`
	BackupType   string `json:"backup_type,omitempty" jsonschema:"full or incremental"`
	BackupDevice string `json:"backup_device,omitempty" jsonschema:"optional backup device"`
}

type DeleteInstanceBackupInput struct {
	ID       string `json:"id" jsonschema:"UUID of the instance"`
	BackupID string `json:"backup_id" jsonschema:"UUID of the backup to delete"`
	Confirmation
}

type RestoreInstanceBackupInput struct {
	ID           string `json:"id" jsonschema:"UUID of the instance"`
	BackupID     string `json:"backup_id" jsonschema:"UUID of the backup to restore"`
	TargetDiskID string `json:"target_disk_id,omitempty" jsonschema:"optional disk UUID to restore into"`
}

type BulkDestroyInstanceBackupsInput struct {
	ID      string   `json:"id" jsonschema:"UUID of the instance"`
	Backups []string `json:"backups" jsonschema:"UUIDs of the backups to destroy"`
	Confirmation
}

type InstanceDiskActionInput struct {
	ID        string `json:"id" jsonschema:"UUID of the instance"`
	StorageID string `json:"storage_id" jsonschema:"UUID of the instance disk"`
	Action    string `json:"action" jsonschema:"attach, detach, or delete"`
}

type SetInstanceIPRdnsInput struct {
	ID   string `json:"id" jsonschema:"UUID of the instance"`
	IPID string `json:"ip_id" jsonschema:"UUID of the instance IP"`
	Rdns string `json:"rdns" jsonschema:"reverse DNS hostname"`
}

type InstanceISOActionInput struct {
	ID     string `json:"id" jsonschema:"UUID of the instance"`
	Device string `json:"device" jsonschema:"primary or secondary"`
	Action string `json:"action" jsonschema:"insert or eject"`
	ISOID  string `json:"iso_id,omitempty" jsonschema:"UUID of an ISO to insert (from the ISO library)"`
	ISOURL string `json:"iso_url,omitempty" jsonschema:"URL of a custom ISO to insert"`
}

type ForgeEnableInput struct {
	ID      string   `json:"id" jsonschema:"UUID of the instance"`
	DiskIDs []string `json:"disk_ids" jsonschema:"UUIDs of the disks to place under Forge"`
}

// InstanceRescueInput is user.instance.rescue's arguments: one tool for both
// directions (NUI-V-R18-RESCUE1-TRISYNC), matching POST /instance/{id}/rescue
// body {enable: bool} exactly (Master 8eb77dcfe).
type InstanceRescueInput struct {
	ID     string `json:"id" jsonschema:"UUID of the instance"`
	Enable bool   `json:"enable" jsonschema:"true to enter rescue mode (boots a rescue ISO with a generated root password, KVM only), false to exit and restore the previous boot configuration"`
}

// ── handlers ─────────────────────────────────────────────────────────────────

func deployInstanceTool(ctx context.Context, cl *client.Client, in InstanceDeployInput) (InstanceResult, error) {
	if err := validateFirmware(in.Firmware); err != nil {
		return InstanceResult{}, err
	}
	body := map[string]any{"image_id": in.ImageID}
	if in.Firmware != "" {
		body["firmware"] = in.Firmware
	}
	if in.Hostname != "" {
		body["hostname"] = in.Hostname
	}
	if in.Timezone != "" {
		body["timezone"] = in.Timezone
	}
	if len(in.SSHKeys) > 0 {
		body["ssh_keys"] = in.SSHKeys
	}
	return deployAndWait(ctx, cl, in.ID, body, cl.DeployInstance)
}

func selfDeployInstance(ctx context.Context, cl *client.Client, in InstanceSelfDeployInput) (InstanceResult, error) {
	body := map[string]any{"image_id": in.ImageID, "hostname": in.Hostname}
	return deployAndWait(ctx, cl, in.ID, body, cl.SelfDeployInstance)
}

// deployAndWait runs a deploy that returns a top-level task_id, waits for the
// deploy task to complete, then hydrates the instance.
func deployAndWait(ctx context.Context, cl *client.Client, id string, body map[string]any,
	deploy func(context.Context, string, map[string]any) (map[string]any, error)) (InstanceResult, error) {
	resp, err := deploy(ctx, id, body)
	if err != nil {
		return InstanceResult{}, err
	}
	taskID, _ := resp["task_id"].(string)
	if taskID == "" {
		return InstanceResult{}, fmt.Errorf("deploy response did not include a task_id")
	}
	if err := waitForInstanceDeploy(ctx, cl, id, taskID, defaultCreateTimeout); err != nil {
		return InstanceResult{}, fmt.Errorf("instance %s deploy task %s did not complete: %w", id, taskID, err)
	}
	obj, err := cl.GetInstance(ctx, id)
	if err != nil {
		return InstanceResult{}, err
	}
	return InstanceResult{Instance: obj}, nil
}

func listInstanceBackups(ctx context.Context, cl *client.Client, in InstanceIDListInput) (ItemsResult, error) {
	return itemsResult(cl.ListInstanceBackups(ctx, in.ID))
}

func createInstanceBackup(ctx context.Context, cl *client.Client, in CreateInstanceBackupInput) (OKResult, error) {
	body := map[string]any{}
	if in.Name != "" {
		body["name"] = in.Name
	}
	if in.Description != "" {
		body["description"] = in.Description
	}
	if in.Encrypted != nil {
		body["encrypted"] = *in.Encrypted
	}
	if in.BackupType != "" {
		body["backup_type"] = in.BackupType
	}
	if in.BackupDevice != "" {
		body["backup_device"] = in.BackupDevice
	}
	if err := cl.CreateInstanceBackup(ctx, in.ID, body); err != nil {
		return OKResult{}, err
	}
	return okResult("backup queued"), nil
}

func deleteInstanceBackup(ctx context.Context, cl *client.Client, in DeleteInstanceBackupInput) (DeleteResult, error) {
	if err := cl.DeleteInstanceBackup(ctx, in.ID, in.BackupID); err != nil {
		return DeleteResult{}, err
	}
	return DeleteResult{ID: in.BackupID, Deleted: true}, nil
}

func restoreInstanceBackup(ctx context.Context, cl *client.Client, in RestoreInstanceBackupInput) (OKResult, error) {
	body := map[string]any{}
	if in.TargetDiskID != "" {
		body["target_disk_id"] = in.TargetDiskID
	}
	if err := cl.RestoreInstanceBackup(ctx, in.ID, in.BackupID, body); err != nil {
		return OKResult{}, err
	}
	return okResult("restore queued"), nil
}

// maxBulkBackupIDs is the Master's per-request cap on POST .../backups/destroy (a bigger
// list is a 422). The tool sends longer lists in chunks of this size; it is declared here
// (not read from the client package) so it holds against any pinned client version.
const maxBulkBackupIDs = 100

func destroyInstanceBackups(ctx context.Context, cl *client.Client, in BulkDestroyInstanceBackupsInput) (OKResult, error) {
	for start := 0; start == 0 || start < len(in.Backups); start += maxBulkBackupIDs {
		end := start + maxBulkBackupIDs
		if end > len(in.Backups) {
			end = len(in.Backups)
		}
		if err := cl.BulkDestroyInstanceBackups(ctx, in.ID, map[string]any{"backups": in.Backups[start:end]}); err != nil {
			if start > 0 {
				return OKResult{}, fmt.Errorf("backups %d-%d of %d failed after %d IDs were submitted in earlier chunks; inspect backup state before retrying: %w", start+1, end, len(in.Backups), start, err)
			}
			return OKResult{}, err
		}
	}
	return okResult("backups destroy queued"), nil
}

func listInstanceDisks(ctx context.Context, cl *client.Client, in InstanceIDListInput) (ItemsResult, error) {
	return itemsResult(cl.ListInstanceDisks(ctx, in.ID))
}

func instanceDiskAction(ctx context.Context, cl *client.Client, in InstanceDiskActionInput) (ObjectResult, error) {
	return objectResult(cl.InstanceDiskAction(ctx, in.ID, in.StorageID, in.Action, nil))
}

func listInstanceIPs(ctx context.Context, cl *client.Client, in InstanceIDListInput) (ItemsResult, error) {
	return itemsResult(cl.ListInstanceIPs(ctx, in.ID))
}

func setInstanceIPRdns(ctx context.Context, cl *client.Client, in SetInstanceIPRdnsInput) (OKResult, error) {
	if err := cl.SetInstanceIPRdns(ctx, in.ID, in.IPID, map[string]any{"rdns": in.Rdns}); err != nil {
		return OKResult{}, err
	}
	return okResult("rdns set"), nil
}

func enableInstancePublicNetwork(ctx context.Context, cl *client.Client, in InstanceIDInput) (ObjectResult, error) {
	return objectResult(cl.EnableInstancePublicInterface(ctx, in.ID))
}

func instanceISOAction(ctx context.Context, cl *client.Client, in InstanceISOActionInput) (ObjectResult, error) {
	body := map[string]any{}
	if in.ISOID != "" {
		body["iso_id"] = in.ISOID
	}
	if in.ISOURL != "" {
		body["iso_url"] = in.ISOURL
		body["custom_iso"] = 1
	}
	return objectResult(cl.InstanceISOAction(ctx, in.ID, in.Device, in.Action, body))
}

// forgeStatus is a READ tool (NUI-V-R19-FORGE1): whether Forge is currently
// active, and the latest session (falls back to the latest session of any
// status - including "failed" - when none is currently active/transitioning,
// so a failed session is still readable instead of the caller getting no
// signal at all).
func forgeStatus(ctx context.Context, cl *client.Client, in InstanceIDInput) (ObjectResult, error) {
	return objectResult(cl.ForgeStatus(ctx, in.ID))
}

func forgeEnable(ctx context.Context, cl *client.Client, in ForgeEnableInput) (ObjectResult, error) {
	return objectResult(cl.ForgeEnable(ctx, in.ID, map[string]any{"disk_ids": in.DiskIDs}))
}

func forgeCommit(ctx context.Context, cl *client.Client, in InstanceIDInput) (OKResult, error) {
	if err := cl.ForgeCommit(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("forge commit queued"), nil
}

func forgeDiscard(ctx context.Context, cl *client.Client, in InstanceIDInput) (OKResult, error) {
	if err := cl.ForgeDiscard(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("forge discard queued"), nil
}

func instanceDeployImages(ctx context.Context, cl *client.Client, in InstanceIDInput) (ObjectResult, error) {
	return objectResult(cl.GetInstanceDeployImages(ctx, in.ID))
}

// instanceRescue enters or exits rescue mode. Returned as-is (no task wait,
// unlike deployAndWait): the endpoint's response body already carries
// {success,message,task_id,rescue:{active,since,username,password}} in one
// shot (InstanceService::rescue(), Master 8eb77dcfe) and the caller can poll
// the instance/task separately if they want to wait for the power-cycle to
// finish - the same "return the queued/immediate result" shape as
// instanceISOAction/forgeEnable/instanceDiskAction, not the
// wait-until-deployed shape of deployInstanceTool.
func instanceRescue(ctx context.Context, cl *client.Client, in InstanceRescueInput) (ObjectResult, error) {
	return objectResult(cl.RescueInstance(ctx, in.ID, in.Enable))
}

func registerInstanceOpsTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "user.instance.deploy", Description: "Deploy (or redeploy) an OS image onto an instance and wait until deployed. Refused with 409 delete_state while the instance is being deleted or its delete failed (use user.instance.delete instead)."}, deployInstanceTool)
	Register(s, deps, Spec{Name: "user.instance.self_deploy", Description: "Rebuild a self-provisioned instance from an image and wait until deployed."}, selfDeployInstance)
	Register(s, deps, Spec{Name: "user.instance.deploy_images", Description: "List the OS images available to deploy on an instance (grouped by distro)."}, instanceDeployImages)

	Register(s, deps, Spec{Name: "user.instance.list_backups", Description: "List an instance's backups."}, listInstanceBackups)
	Register(s, deps, Spec{Name: "user.instance.create_backup", Description: "Create a backup of an instance."}, createInstanceBackup)
	Register(s, deps, Spec{Name: "user.instance.restore_backup", Description: "Restore an instance from one of its backups."}, restoreInstanceBackup)
	Register(s, deps, Spec{
		Name:        "user.instance.delete_backup",
		Description: "Delete an instance backup. DESTRUCTIVE: requires \"confirm\": true.",
		Destructive: true,
	}, deleteInstanceBackup)
	Register(s, deps, Spec{
		Name:        "user.instance.destroy_backups",
		Description: "Destroy multiple instance backups at once (at most 100 backup ids go in one API request; longer lists are sent in chunks of 100 and stop at the first refused chunk). DESTRUCTIVE: requires \"confirm\": true.",
		Destructive: true,
	}, destroyInstanceBackups)

	Register(s, deps, Spec{Name: "user.instance.list_disks", Description: "List an instance's disks."}, listInstanceDisks)
	Register(s, deps, Spec{Name: "user.instance.disk_action", Description: "Run attach, detach, or delete on an instance disk."}, instanceDiskAction)

	Register(s, deps, Spec{Name: "user.instance.list_ips", Description: "List an instance's IP addresses."}, listInstanceIPs)
	Register(s, deps, Spec{Name: "user.instance.set_ip_rdns", Description: "Set the reverse DNS for an instance IP."}, setInstanceIPRdns)
	Register(s, deps, Spec{Name: "user.instance.enable_public_network", Description: "Enable the public network interface on an instance."}, enableInstancePublicNetwork)

	Register(s, deps, Spec{Name: "user.instance.iso_action", Description: "Insert or eject an ISO on an instance's primary/secondary device."}, instanceISOAction)

	Register(s, deps, Spec{Name: "user.instance.forge", Description: "Read an instance's Forge session state: whether Forge is currently active, and the latest session (including a failed one, with its error)."}, forgeStatus)
	Register(s, deps, Spec{Name: "user.instance.forge_enable", Description: "Enable Forge layered snapshots on an instance's disks."}, forgeEnable)
	Register(s, deps, Spec{Name: "user.instance.forge_commit", Description: "Commit the current Forge layer on an instance."}, forgeCommit)
	Register(s, deps, Spec{Name: "user.instance.forge_discard", Description: "Discard the current Forge layer on an instance."}, forgeDiscard)

	Register(s, deps, Spec{
		Name: "user.instance.rescue",
		Description: "Enter or exit rescue mode on a KVM instance: enable:true boots a rescue ISO with a " +
			"generated root password (requires the instance to be deployed, not suspended, not migrating, " +
			"without an active Forge session or another task in flight; unsupported on Proxmox); " +
			"enable:false exits and restores the previous boot configuration.",
	}, instanceRescue)
}
