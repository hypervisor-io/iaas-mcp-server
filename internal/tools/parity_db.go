package tools

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Managed-database action tools and backup-policy update/reset tools, closing
// coverage gaps. All synchronous ({success,message}); backup returns the backup
// record.

func init() {
	toolRegistrars = append(toolRegistrars, registerParityDBTools)
}

type DBRestoreInput struct {
	ID       string `json:"id" jsonschema:"UUID of the managed database"`
	BackupID string `json:"backup_id" jsonschema:"UUID of the backup to restore"`
}

type DBRestorePitrInput struct {
	ID         string `json:"id" jsonschema:"UUID of the managed database"`
	TargetTime string `json:"target_time" jsonschema:"point-in-time to restore to (a date/time)"`
}

type DBApplyParameterGroupInput struct {
	ID               string `json:"id" jsonschema:"UUID of the managed database"`
	ParameterGroupID string `json:"parameter_group_id" jsonschema:"UUID of the parameter group to apply"`
	Restart          string `json:"restart,omitempty" jsonschema:"optional: now or later. now restarts the database and cuts active connections. later applies live settings and keeps the rest until the next restart (restart_pending: true). Omit to fail with 409 restart_confirmation_required if a restart is needed."`
}

type DBApplyParameterGroupResult struct {
	OK             bool   `json:"ok"`
	RestartPending bool   `json:"restart_pending,omitempty"`
	Message        string `json:"message,omitempty"`
}

type RetryPitrInput struct {
	ID             string `json:"id" jsonschema:"UUID of the managed database"`
	ConfirmRestart bool   `json:"confirm_restart,omitempty" jsonschema:"must be true to confirm the one-time engine restart (cuts active connections); otherwise the API refuses with 409 restart_confirmation_required"`
}

type UpdateInstanceBackupPolicyInput struct {
	ID                  string  `json:"id" jsonschema:"UUID of the policy"`
	Name                *string `json:"name,omitempty" jsonschema:"new policy name; omission preserves"`
	FullBackupFrequency *string `json:"full_backup_frequency,omitempty" jsonschema:"daily or weekly; omitted keeps current"`
	FullBackupTime      *string `json:"full_backup_time,omitempty" jsonschema:"HH:MM in the policy timezone or account owner timezone"`
	FullBackupDay       *int    `json:"full_backup_day,omitempty" jsonschema:"0-6 for weekly; weekly cannot clear its day"`
	MaxIncrementalChain *int    `json:"max_incremental_chain,omitempty" jsonschema:"0-30; omitted preserves"`
	RetentionCount      *int    `json:"retention_count,omitempty" jsonschema:"count retention 1-365; null preserves for GFS"`
	BackupDevice        *string `json:"backup_device,omitempty" jsonschema:"primary or all; omitted preserves"`
	RetentionMode       *string `json:"retention_mode,omitempty" jsonschema:"count or gfs; omission or null keeps the mode"`
	Timezone            *string `json:"timezone,omitempty" jsonschema:"named IANA zone; omitted preserves, null clears; timezone-only edits preserve stored clock/day"`
	KeepLast            *int    `json:"keep_last,omitempty" jsonschema:"GFS newest backups, 0-365; zero or null disables"`
	KeepWithinDays      *int    `json:"keep_within_days,omitempty" jsonschema:"GFS recent days, 0-3650; zero or null disables"`
	KeepDaily           *int    `json:"keep_daily,omitempty" jsonschema:"GFS calendar days, 0-365; zero or null disables"`
	KeepWeekly          *int    `json:"keep_weekly,omitempty" jsonschema:"GFS ISO weeks, 0-520; zero or null disables"`
	KeepMonthly         *int    `json:"keep_monthly,omitempty" jsonschema:"GFS calendar months, 0-120; zero or null disables"`
	KeepYearly          *int    `json:"keep_yearly,omitempty" jsonschema:"GFS calendar years, 0-30; zero or null disables"`
	present             map[string]bool
}

type UpdateDBBackupPolicyInput struct {
	ID                       string  `json:"id" jsonschema:"UUID of the db backup policy"`
	Name                     *string `json:"name,omitempty"`
	S3Endpoint               *string `json:"s3_endpoint,omitempty"`
	S3Bucket                 *string `json:"s3_bucket,omitempty"`
	S3Region                 *string `json:"s3_region,omitempty"`
	S3AccessKey              *string `json:"s3_access_key,omitempty"`
	S3SecretKey              *string `json:"s3_secret_key,omitempty"`
	S3PathPrefix             *string `json:"s3_path_prefix,omitempty"`
	FullBackupFrequency      *string `json:"full_backup_frequency,omitempty"`
	FullBackupTime           *string `json:"full_backup_time,omitempty"`
	FullBackupDay            *int    `json:"full_backup_day,omitempty"`
	IncrementalFrequency     *string `json:"incremental_frequency,omitempty"`
	PitrEnabled              *bool   `json:"pitr_enabled,omitempty"`
	RetentionFullCount       *int    `json:"retention_full_count,omitempty"`
	RetentionIncrementalDays *int    `json:"retention_incremental_days,omitempty"`
	RetentionPitrHours       *int    `json:"retention_pitr_hours,omitempty"`
	EncryptionEnabled        *bool   `json:"encryption_enabled,omitempty"`
}

type TestDBBackupPolicyConnectionInput struct {
	S3Endpoint   string `json:"s3_endpoint" jsonschema:"S3 endpoint URL"`
	S3Bucket     string `json:"s3_bucket" jsonschema:"S3 bucket"`
	S3Region     string `json:"s3_region" jsonschema:"S3 region"`
	PolicyID     string `json:"policy_id,omitempty" jsonschema:"optional existing policy UUID to reuse stored creds"`
	S3AccessKey  string `json:"s3_access_key,omitempty" jsonschema:"S3 access key (or reuse policy creds)"`
	S3SecretKey  string `json:"s3_secret_key,omitempty" jsonschema:"S3 secret key (or reuse policy creds)"`
	S3PathPrefix string `json:"s3_path_prefix,omitempty" jsonschema:"optional path prefix"`
}

// DBBackupInput is the input of user.managed_database.backup.
type DBBackupInput struct {
	ID         string `json:"id" jsonschema:"UUID of the managed database"`
	BackupType string `json:"backup_type,omitempty" jsonschema:"optional: full (default) or incremental. An incremental is only taken when the database can take one (a backup policy attached, a completed full backup to build on, PostgreSQL with point-in-time recovery active, not a replica); otherwise the API refuses with a reason and nothing is started"`
}

func backupManagedDatabase(ctx context.Context, cl *client.Client, in DBBackupInput) (ObjectResult, error) {
	switch in.BackupType {
	case "", "full", "incremental":
	default:
		return ObjectResult{}, fmt.Errorf("backup_type must be full or incremental")
	}
	return objectResult(cl.BackupManagedDatabaseOfType(ctx, in.ID, in.BackupType))
}

func promoteManagedDatabase(ctx context.Context, cl *client.Client, in ManagedDatabaseIDInput) (OKResult, error) {
	if err := cl.PromoteManagedDatabase(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("promote queued"), nil
}

func restoreManagedDatabase(ctx context.Context, cl *client.Client, in DBRestoreInput) (OKResult, error) {
	if err := cl.RestoreManagedDatabase(ctx, in.ID, map[string]any{"backup_id": in.BackupID}); err != nil {
		return OKResult{}, err
	}
	return okResult("restore queued"), nil
}

func restoreManagedDatabasePitr(ctx context.Context, cl *client.Client, in DBRestorePitrInput) (OKResult, error) {
	if err := cl.RestoreManagedDatabasePitr(ctx, in.ID, map[string]any{"target_time": in.TargetTime}); err != nil {
		return OKResult{}, err
	}
	return okResult("point-in-time restore queued"), nil
}

func retryManagedDatabasePitr(ctx context.Context, cl *client.Client, in RetryPitrInput) (OKResult, error) {
	if err := cl.RetryManagedDatabasePitrWithOptions(ctx, in.ID, in.ConfirmRestart); err != nil {
		return OKResult{}, err
	}
	return okResult("PITR configuration retry queued"), nil
}

func applyDatabaseParameterGroup(ctx context.Context, cl *client.Client, in DBApplyParameterGroupInput) (DBApplyParameterGroupResult, error) {
	switch in.Restart {
	case "", "now", "later":
	default:
		return DBApplyParameterGroupResult{}, fmt.Errorf("restart must be now or later")
	}
	body := map[string]any{"parameter_group_id": in.ParameterGroupID}
	if in.Restart != "" {
		body["restart"] = in.Restart
	}
	res, err := cl.ApplyDatabaseParameterGroupWithResult(ctx, in.ID, body)
	if err != nil {
		return DBApplyParameterGroupResult{}, err
	}
	pending, _ := res["restart_pending"].(bool)
	msg, _ := res["message"].(string)
	if msg == "" {
		if pending {
			msg = "live settings applied; remaining settings wait for the next restart"
		} else {
			msg = "parameter group applied"
		}
	}
	return DBApplyParameterGroupResult{OK: true, RestartPending: pending, Message: msg}, nil
}

func updateInstanceBackupPolicy(ctx context.Context, cl *client.Client, in UpdateInstanceBackupPolicyInput) (BackupPolicyResult, error) {
	body := map[string]any{}
	putPolicyField(body, in.present, "name", in.Name)
	putPolicyField(body, in.present, "full_backup_frequency", in.FullBackupFrequency)
	putPolicyField(body, in.present, "full_backup_time", in.FullBackupTime)
	putPolicyField(body, in.present, "full_backup_day", in.FullBackupDay)
	putPolicyField(body, in.present, "max_incremental_chain", in.MaxIncrementalChain)
	putPolicyField(body, in.present, "backup_device", in.BackupDevice)
	addInstancePolicyRetention(body, in.present, in.RetentionMode, in.Timezone, in.RetentionCount,
		in.KeepLast, in.KeepWithinDays, in.KeepDaily, in.KeepWeekly, in.KeepMonthly, in.KeepYearly)
	obj, err := cl.UpdateInstanceBackupPolicy(ctx, in.ID, body)
	if err != nil {
		return BackupPolicyResult{}, err
	}
	return BackupPolicyResult{Policy: obj}, nil
}

func resetInstanceBackupPolicyFailures(ctx context.Context, cl *client.Client, in InstanceBackupPolicyIDInput) (OKResult, error) {
	if err := cl.ResetInstanceBackupPolicyFailures(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("failures reset"), nil
}

func updateDBBackupPolicy(ctx context.Context, cl *client.Client, in UpdateDBBackupPolicyInput) (BackupPolicyResult, error) {
	body := map[string]any{}
	setStr := func(k string, v *string) {
		if v != nil {
			body[k] = *v
		}
	}
	setInt := func(k string, v *int) {
		if v != nil {
			body[k] = *v
		}
	}
	setBool := func(k string, v *bool) {
		if v != nil {
			body[k] = *v
		}
	}
	setStr("name", in.Name)
	setStr("s3_endpoint", in.S3Endpoint)
	setStr("s3_bucket", in.S3Bucket)
	setStr("s3_region", in.S3Region)
	setStr("s3_access_key", in.S3AccessKey)
	setStr("s3_secret_key", in.S3SecretKey)
	setStr("s3_path_prefix", in.S3PathPrefix)
	setStr("full_backup_frequency", in.FullBackupFrequency)
	setStr("full_backup_time", in.FullBackupTime)
	setInt("full_backup_day", in.FullBackupDay)
	setStr("incremental_frequency", in.IncrementalFrequency)
	setBool("pitr_enabled", in.PitrEnabled)
	setInt("retention_full_count", in.RetentionFullCount)
	setInt("retention_incremental_days", in.RetentionIncrementalDays)
	setInt("retention_pitr_hours", in.RetentionPitrHours)
	setBool("encryption_enabled", in.EncryptionEnabled)

	obj, err := cl.UpdateDBBackupPolicy(ctx, in.ID, body)
	if err != nil {
		return BackupPolicyResult{}, err
	}
	return BackupPolicyResult{Policy: obj}, nil
}

func resetDBBackupPolicyFailures(ctx context.Context, cl *client.Client, in DBBackupPolicyIDInput) (OKResult, error) {
	if err := cl.ResetDBBackupPolicyFailures(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("failures reset"), nil
}

func testDBBackupPolicyConnection(ctx context.Context, cl *client.Client, in TestDBBackupPolicyConnectionInput) (OKResult, error) {
	body := map[string]any{"s3_endpoint": in.S3Endpoint, "s3_bucket": in.S3Bucket, "s3_region": in.S3Region}
	if in.PolicyID != "" {
		body["policy_id"] = in.PolicyID
	}
	if in.S3AccessKey != "" {
		body["s3_access_key"] = in.S3AccessKey
	}
	if in.S3SecretKey != "" {
		body["s3_secret_key"] = in.S3SecretKey
	}
	if in.S3PathPrefix != "" {
		body["s3_path_prefix"] = in.S3PathPrefix
	}
	if _, err := cl.TestDBBackupPolicyConnection(ctx, body); err != nil {
		return OKResult{}, err
	}
	return okResult("S3 connection ok"), nil
}

func registerParityDBTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "user.managed_database.backup", Description: "Take an on-demand backup of a managed database. Optional backup_type: full (default) or incremental. Both types refuse with 409 backup_in_progress for a pending/in_progress backup, database_busy for nonterminal work on the actual source VM, restore_not_activated, recovery_in_progress or pitr_reopen_in_progress. Incrementals additionally require a policy and usable full parent, PostgreSQL PITR active, and a primary; never silently falls back to full. Sent once; a transport/5xx/invalid dispatch acknowledgement can leave pending backup/task ownership. Inspect backups and tasks before retrying; acceptance is not completion."}, backupManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.promote", Description: "Promote a managed database replica to primary."}, promoteManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.restore", Description: "Restore a managed database from a backup."}, restoreManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.restore_pitr", Description: "Restore a managed database to a point in time."}, restoreManagedDatabasePitr)
	Register(s, deps, Spec{Name: "user.managed_database.retry_pitr", Description: "Retry a managed database's PITR configuration. Restarting the engine cuts active connections: pass confirm_restart true to accept the one-time restart; otherwise the API returns 409 restart_confirmation_required."}, retryManagedDatabasePitr)
	Register(s, deps, Spec{Name: "user.managed_database.apply_parameter_group", Description: "Apply a parameter group to a managed database. Set restart to \"now\" (restarts the database and cuts active connections) or \"later\" (applies settings that need no restart and leaves restart_pending true until the next restart). Without restart, returns 409 restart_confirmation_required when the change needs a restart and nothing changes. Refused with 409 node_upgrade_required when the host needs an update, 409 upgrade_in_progress during an engine upgrade, or 409 restore_not_activated until a restore-to-new database activates."}, applyDatabaseParameterGroup)

	Register(s, deps, Spec{Name: "user.instance_backup_policy.update", Description: "Update an instance backup policy (all fields required)."}, updateInstanceBackupPolicy)
	Register(s, deps, Spec{Name: "user.instance_backup_policy.reset_failures", Description: "Reset an instance backup policy's failure counters."}, resetInstanceBackupPolicyFailures)

	Register(s, deps, Spec{Name: "user.db_backup_policy.update", Description: "Update a database backup policy's fields."}, updateDBBackupPolicy)
	Register(s, deps, Spec{Name: "user.db_backup_policy.reset_failures", Description: "Reset a database backup policy's failure counters."}, resetDBBackupPolicyFailures)
	Register(s, deps, Spec{Name: "user.db_backup_policy.test_connection", Description: "Test a database backup policy's S3 connection."}, testDBBackupPolicyConnection)
}
