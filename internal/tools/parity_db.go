package tools

import (
	"context"
	"encoding/json"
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
	Confirmation
}

type DBRestorePitrInput struct {
	ID         string `json:"id" jsonschema:"UUID of the managed database"`
	TargetTime string `json:"target_time" jsonschema:"point in time to restore to (ISO 8601; no offset means UTC). MySQL and MariaDB: a time up to the last incremental backup, and there can be gaps"`
	Confirmation
}

type DBApplyParameterGroupInput struct {
	ID               string  `json:"id" jsonschema:"UUID of the managed database"`
	ParameterGroupID *string `json:"parameter_group_id,omitempty" jsonschema:"UUID of the parameter group to apply, or null to return to platform settings"`
	PlatformSettings bool    `json:"platform_settings,omitempty" jsonschema:"set true (instead of parameter_group_id) to return the database to platform settings (sends parameter_group_id: null)"`
	Restart          string  `json:"restart,omitempty" jsonschema:"optional: prefer later (applies live settings with no restart; restart_pending: true). now restarts the database immediately (cuts active connections, brief downtime) and requires confirm: true; ask the user first. Omit to fail with 409 restart_confirmation_required if a restart is needed."`
	Confirmation
	present map[string]bool
}

func (in *DBApplyParameterGroupInput) UnmarshalJSON(data []byte) error {
	type plain DBApplyParameterGroupInput
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	present, err := policyFieldPresence(data)
	if err != nil {
		return err
	}
	*in = DBApplyParameterGroupInput(decoded)
	in.present = present
	return nil
}

type DBApplyParameterGroupResult struct {
	OK             bool   `json:"ok"`
	RestartPending bool   `json:"restart_pending,omitempty"`
	Message        string `json:"message,omitempty"`
}

type RetryPitrInput struct {
	ID             string `json:"id" jsonschema:"UUID of the managed database"`
	ConfirmRestart bool   `json:"confirm_restart,omitempty" jsonschema:"only send true after asking the user and getting explicit agreement to restart the database engine now (cuts active connections); otherwise leave unset and the API refuses with 409 restart_confirmation_required without changing anything"`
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
	BackupType string `json:"backup_type,omitempty" jsonschema:"optional: full (default) or incremental. An incremental requires a backup policy attached, a completed full backup, PostgreSQL with point-in-time recovery active, and a primary; a MySQL or MariaDB incremental whose latest full backup cannot be built on is taken as a full backup and the message says so; any other unmet prerequisite is refused with 409 and nothing is started"`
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
	if in.Restart == "now" && !in.Confirm {
		return DBApplyParameterGroupResult{}, fmt.Errorf("refusing user.managed_database.apply_parameter_group with restart=\"now\": this restarts the database server immediately, cuts active connections, and causes brief downtime. Prefer restart=\"later\" when no immediate restart is wanted. Ask the user first. Send \"confirm\": true only when the user agreed to a restart now")
	}
	body := map[string]any{}
	switch {
	case in.PlatformSettings:
		if in.ParameterGroupID != nil {
			return DBApplyParameterGroupResult{}, fmt.Errorf("do not set both parameter_group_id and platform_settings")
		}
		body["parameter_group_id"] = nil
	case in.ParameterGroupID != nil:
		if *in.ParameterGroupID == "" {
			return DBApplyParameterGroupResult{}, fmt.Errorf("parameter_group_id cannot be empty; pass null or platform_settings: true to return to platform settings")
		}
		body["parameter_group_id"] = *in.ParameterGroupID
	case in.present["parameter_group_id"]:
		body["parameter_group_id"] = nil
	default:
		return DBApplyParameterGroupResult{}, fmt.Errorf("pass parameter_group_id (UUID or null) or platform_settings: true")
	}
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
	Register(s, deps, Spec{Name: "user.managed_database.backup", Description: "Take an on-demand backup of a managed database. Optional backup_type: full (default) or incremental. Both types refuse with 409 backup_in_progress for a pending/in_progress backup, database_busy for nonterminal work on the actual source VM, restore_not_activated, recovery_in_progress or pitr_reopen_in_progress. Incrementals additionally require a policy, a completed full backup, PostgreSQL PITR active, and a primary. A MySQL or MariaDB incremental whose latest full backup cannot be built on is taken as a full backup and the message says so; nothing else falls back to full. Sent once; a transport/5xx/invalid dispatch acknowledgement can leave pending backup/task ownership. Inspect backups and tasks before retrying; acceptance is not completion."}, backupManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.promote", Description: "Promote a managed database replica to primary."}, promoteManagedDatabase)
	Register(s, deps, Spec{
		Name:           "user.managed_database.restore",
		Description:    "Restore a managed database from a backup. DESTRUCTIVE: requires \"confirm\": true. Overwrites the running database (data after the backup is lost, no way back) and takes the database offline while restoring. Ask the user first. Send \"confirm\": true only when the user agreed.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.managed_database.restore: restoring a backup OVERWRITES the running database (data after the backup is lost, no way back) and takes the database offline while restoring. Ask the user first. Send \"confirm\": true only when the user agreed to overwrite this database.",
	}, restoreManagedDatabase)
	Register(s, deps, Spec{
		Name:           "user.managed_database.restore_pitr",
		Description:    "Restore a managed database to a point in time. DESTRUCTIVE: requires \"confirm\": true. Overwrites the running database to target_time (data after target_time is lost, no way back) and takes the database offline while restoring. PostgreSQL sends its WAL continuously; MySQL and MariaDB send their binary logs only with each incremental backup, so they can be restored up to the last incremental backup, and with incremental backups off only to the backups themselves. A time that cannot be restored is refused with 422 target_time_out_of_range and nothing changes. Ask the user first. Send \"confirm\": true only when the user agreed.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.managed_database.restore_pitr: point-in-time restore OVERWRITES the running database to target_time (data after target_time is lost, no way back) and takes the database offline while restoring. Ask the user first. Send \"confirm\": true only when the user agreed to overwrite this database.",
	}, restoreManagedDatabasePitr)
	Register(s, deps, Spec{Name: "user.managed_database.retry_pitr", Description: "Retry a managed database's PITR configuration. Restarting the engine cuts active connections. Ask the user first. Send confirm_restart true only when the user agreed to a restart now; otherwise leave it unset and the API returns 409 restart_confirmation_required without changing anything."}, retryManagedDatabasePitr)
	Register(s, deps, Spec{Name: "user.managed_database.apply_parameter_group", Description: "Apply a parameter group to a managed database, or pass parameter_group_id: null (or platform_settings: true) to return to platform settings. Prefer restart=\"later\" (applies live settings with no restart and leaves restart_pending true until the next restart). restart=\"now\" restarts the database immediately (cuts active connections, brief downtime) and requires \"confirm\": true. Ask the user first. Send restart=\"now\" and \"confirm\": true only when the user agreed to a restart now. Without restart, returns 409 restart_confirmation_required when the change needs a restart and nothing changes. Refused with 409 node_upgrade_required when the host needs an update, 409 upgrade_in_progress during an engine upgrade, or 409 restore_not_activated until a restore-to-new database activates."}, applyDatabaseParameterGroup)

	Register(s, deps, Spec{Name: "user.instance_backup_policy.update", Description: "Update an instance backup policy (all fields required)."}, updateInstanceBackupPolicy)
	Register(s, deps, Spec{Name: "user.instance_backup_policy.reset_failures", Description: "Reset an instance backup policy's failure counters."}, resetInstanceBackupPolicyFailures)

	Register(s, deps, Spec{Name: "user.db_backup_policy.update", Description: "Update a database backup policy's fields. The result can carry pitr_warning (see user.db_backup_policy.get): tell the user when it is set."}, updateDBBackupPolicy)
	Register(s, deps, Spec{Name: "user.db_backup_policy.reset_failures", Description: "Reset a database backup policy's failure counters."}, resetDBBackupPolicyFailures)
	Register(s, deps, Spec{Name: "user.db_backup_policy.test_connection", Description: "Test a database backup policy's S3 connection."}, testDBBackupPolicyConnection)
}
