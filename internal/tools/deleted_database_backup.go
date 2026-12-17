package tools

import (
	"context"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Backups of managed databases the account deleted without deleting their
// backups (3.4.3): GET/DELETE /deleted-database-backups and
// POST /deleted-database-backups/{id}/restore-to-new.

type ListDeletedDatabaseBackupsInput struct {
	ListLimit
	DatabaseID string `json:"database_id,omitempty" jsonschema:"optional UUID of the deleted database to list backups of"`
}

type DeletedDatabaseBackupListResult struct {
	ListMeta
	Backups []map[string]any `json:"backups"`
	Count   int              `json:"count"`
}

type DeleteDeletedDatabaseBackupInput struct {
	ID string `json:"id" jsonschema:"UUID of the backup of a deleted database"`
	Confirmation
}

type RestoreDeletedDatabaseBackupToNewInput struct {
	ID          string `json:"id" jsonschema:"UUID of the backup of a deleted database (a restorable backup from user.deleted_database_backup.list)"`
	Name        string `json:"name,omitempty" jsonschema:"new database name, max 64 characters; defaults to the deleted database's name with -restored"`
	DBPlanID    string `json:"db_plan_id,omitempty" jsonschema:"optional new plan UUID; defaults to the deleted database's plan"`
	VPCID       string `json:"vpc_id,omitempty" jsonschema:"optional same-location VPC UUID; supply a subnet if setting this"`
	VPCSubnetID string `json:"vpc_subnet_id,omitempty" jsonschema:"subnet UUID of the VPC"`
}

func listDeletedDatabaseBackups(ctx context.Context, cl *client.Client, in ListDeletedDatabaseBackupsInput) (DeletedDatabaseBackupListResult, error) {
	items, err := cl.ListDeletedDatabaseBackups(ctx, in.DatabaseID)
	if err != nil {
		return DeletedDatabaseBackupListResult{}, err
	}
	return DeletedDatabaseBackupListResult{Backups: items, Count: len(items)}, nil
}

func deleteDeletedDatabaseBackup(ctx context.Context, cl *client.Client, in DeleteDeletedDatabaseBackupInput) (DeleteResult, error) {
	if err := cl.DeleteDeletedDatabaseBackup(ctx, in.ID); err != nil {
		return DeleteResult{}, err
	}
	return DeleteResult{ID: in.ID, Deleted: true}, nil
}

func restoreDeletedDatabaseBackupToNew(ctx context.Context, cl *client.Client, in RestoreDeletedDatabaseBackupToNewInput) (client.ManagedDatabaseRestoreToNewResult, error) {
	body := map[string]any{}
	for key, value := range map[string]string{"name": in.Name, "db_plan_id": in.DBPlanID, "vpc_id": in.VPCID, "vpc_subnet_id": in.VPCSubnetID} {
		if value != "" {
			body[key] = value
		}
	}
	return cl.RestoreDeletedDatabaseBackupToNew(ctx, in.ID, body)
}

func init() { toolRegistrars = append(toolRegistrars, registerDeletedDatabaseBackupTools) }

func registerDeletedDatabaseBackupTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "user.deleted_database_backup.list", Description: "List the backups kept from managed databases you deleted without deleting their backups. Each row has database_name, engine, backup_type, status, size_bytes, created_at and restorable. Optional database_id narrows to one deleted database."}, listDeletedDatabaseBackups)
	Register(s, deps, Spec{
		Name:        "user.deleted_database_backup.delete",
		Description: "Delete one backup of a deleted database and its stored object; a full backup takes its dependent incrementals and, as the last full, the point-in-time archive. DESTRUCTIVE: requires \"confirm\": true. 409 backup_has_dependents, backup_in_progress or backup_in_use_by_restore refuse it.",
		Destructive: true,
	}, deleteDeletedDatabaseBackup)
	Register(s, deps, Spec{Name: "user.deleted_database_backup.restore_to_new", Description: "Restore a backup of a deleted database into a NEW database (a point in time is not offered). Returns managed_database_id, task_id and restoring on acceptance; follow the new database until active. Billing starts on activation. Sent once: 503 deploy_dispatch_unconfirmed retains database/task IDs; do not retry that request, follow the returned database."}, restoreDeletedDatabaseBackupToNew)
}
