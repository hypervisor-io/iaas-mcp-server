package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Managed database tools, mirroring the iaas_managed_database, iaas_db_replica,
// and iaas_db_parameter_group resources. Create is async (poll status to
// "active", fail "error"); delete converges to 404. Restart/resize/upgrade/
// reset_password/resync/retry/acknowledge are actions. A replica is its own
// database row, so its get/delete reuse the managed_database tools by the
// replica's id.
//
// Additional database actions (including backup, restore and parameter-group
// application) are registered in parity_db.go.
//
// Open gap: the panel's optional engine_version field on parameter groups is
// not yet modelled by the db_parameter_group tools.

func init() {
	toolRegistrars = append(toolRegistrars, registerManagedDatabaseTools)
}

// ── database inputs / outputs ───────────────────────────────────────────────

type CreateManagedDatabaseInput struct {
	Name              string `json:"name" jsonschema:"database name"`
	Engine            string `json:"engine" jsonschema:"mysql, mariadb, postgresql, or for a managed cache valkey or redis"`
	EngineVersion     string `json:"engine_version" jsonschema:"engine version"`
	DBPlanID          string `json:"db_plan_id" jsonschema:"UUID of the database plan"`
	VPCID             string `json:"vpc_id" jsonschema:"UUID of the VPC"`
	VPCSubnetID       string `json:"vpc_subnet_id" jsonschema:"UUID of the VPC subnet"`
	LocationID        string `json:"location_id,omitempty" jsonschema:"optional location (hypervisor group) UUID"`
	HypervisorGroupID string `json:"hypervisor_group_id,omitempty" jsonschema:"deprecated alias for location_id"`
	ParameterGroupID  string `json:"parameter_group_id,omitempty" jsonschema:"optional UUID of one of your parameter groups with the same engine, applied to the new database (unknown or foreign group: 404, engine mismatch: 422)"`
	CacheTopology     string `json:"cache_topology,omitempty" jsonschema:"valkey and redis only: standalone, the only accepted value and the default; cannot be changed later"`
	PersistenceMode   string `json:"persistence_mode,omitempty" jsonschema:"valkey and redis only: rdb (default), rdb+aof or none; a cache with none cannot have replicas"`
	TLSMode           string `json:"tls_mode,omitempty" jsonschema:"valkey and redis only: optional (default) or required; a public subnet always requires TLS; a cache that requires TLS listens on port 6380 only and cannot have replicas; cannot be changed later"`
}

type GetManagedDatabaseInput struct {
	ID string `json:"id" jsonschema:"UUID of the managed database"`
}

type ListManagedDatabasesInput struct {
	ListLimit
}

type DeleteManagedDatabaseInput struct {
	ID            string `json:"id" jsonschema:"UUID of the managed database to delete"`
	DeleteBackups bool   `json:"delete_backups,omitempty" jsonschema:"also delete the database's backups (objects, point-in-time archive, records) once it is gone; default false keeps them and lists them under user.deleted_database_backup.list"`
	Confirmation
}

type ManagedDatabaseIDInput struct {
	ID string `json:"id" jsonschema:"UUID of the managed database"`
}

type RestartManagedDatabaseInput struct {
	ID string `json:"id" jsonschema:"UUID of the managed database"`
	Confirmation
}

type RetryManagedDatabaseInput struct {
	ID              string `json:"id" jsonschema:"UUID of the managed database"`
	ConfirmDataLoss bool   `json:"confirm_data_loss" jsonschema:"Required. Must be true to confirm that retrying rebuilds the server and all data on it is deleted."`
	Confirmation
}

type ResizeManagedDatabaseInput struct {
	ID       string `json:"id" jsonschema:"UUID of the managed database"`
	DBPlanID string `json:"db_plan_id" jsonschema:"UUID of the new database plan"`
}

type UpgradeManagedDatabaseInput struct {
	ID               string `json:"id" jsonschema:"UUID of the managed database"`
	TargetVersion    string `json:"target_version" jsonschema:"target engine version to upgrade to"`
	ParameterGroupID string `json:"parameter_group_id,omitempty" jsonschema:"optional UUID of a parameter group for the target version (needed when the attached group is pinned to another version); the upgrade only attaches it, apply it afterwards with user.managed_database.apply_parameter_group and user consent"`
	Confirmation
}

type ManagedDatabaseResult struct {
	ManagedDatabase map[string]any `json:"managed_database"`
}

// ResizeManagedDatabaseResult is the outcome of a finished resize.
type ResizeManagedDatabaseResult struct {
	ManagedDatabase map[string]any `json:"managed_database"`
	RestartRequired bool           `json:"restart_required"`
	Message         string         `json:"message,omitempty"`
}

// withConnectionPort adds connection_port to a cache: a cache that requires TLS
// listens on 6380 only while its port field stays 6379.
func withConnectionPort(db map[string]any) map[string]any {
	if engine, _ := db["engine"].(string); client.IsCacheEngine(engine) {
		if port, ok := client.ManagedDatabaseConnectionPort(db); ok {
			db["connection_port"] = port
		}
	}
	return db
}

type ManagedDatabaseListResult struct {
	ListMeta
	Databases []map[string]any `json:"databases"`
	Count     int              `json:"count"`
}

type PasswordResult struct {
	Password string `json:"password"`
}

// ── replica inputs / outputs ────────────────────────────────────────────────

type CreateDatabaseReplicaInput struct {
	PrimaryID   string `json:"primary_id" jsonschema:"UUID of the primary database"`
	DBPlanID    string `json:"db_plan_id" jsonschema:"UUID of the database plan for the replica"`
	VPCSubnetID string `json:"vpc_subnet_id" jsonschema:"UUID of the VPC subnet for the replica"`
	Name        string `json:"name,omitempty" jsonschema:"optional replica name"`
}

// ── parameter group inputs / outputs ────────────────────────────────────────

type CreateDBParameterGroupInput struct {
	Name       string         `json:"name" jsonschema:"parameter group name"`
	Engine     string         `json:"engine" jsonschema:"mysql, mariadb, postgresql, valkey or redis"`
	Parameters map[string]any `json:"parameters" jsonschema:"engine parameters as key/value pairs"`
}

type GetDBParameterGroupInput struct {
	ID string `json:"id" jsonschema:"UUID of the parameter group"`
}

type ListDBParameterGroupsInput struct {
	ListLimit
}

type UpdateDBParameterGroupInput struct {
	ID         string         `json:"id" jsonschema:"UUID of the parameter group"`
	Name       *string        `json:"name,omitempty" jsonschema:"new name"`
	Parameters map[string]any `json:"parameters,omitempty" jsonschema:"replacement parameter map"`
}

type DeleteDBParameterGroupInput struct {
	ID string `json:"id" jsonschema:"UUID of the parameter group to delete"`
	Confirmation
}

type DBParameterGroupResult struct {
	ParameterGroup map[string]any `json:"parameter_group"`
}

type DBParameterGroupListResult struct {
	ListMeta
	ParameterGroups []map[string]any `json:"parameter_groups"`
	Count           int              `json:"count"`
}

// ── database handlers ───────────────────────────────────────────────────────

func createManagedDatabase(ctx context.Context, cl *client.Client, in CreateManagedDatabaseInput) (ManagedDatabaseResult, error) {
	body := map[string]any{
		"name":           in.Name,
		"engine":         in.Engine,
		"engine_version": in.EngineVersion,
		"db_plan_id":     in.DBPlanID,
		"vpc_id":         in.VPCID,
		"vpc_subnet_id":  in.VPCSubnetID,
	}
	if loc := resolveLocationID(in.LocationID, in.HypervisorGroupID); loc != "" {
		body["location_id"] = loc
	}
	for key, value := range map[string]string{
		"parameter_group_id": in.ParameterGroupID,
		"cache_topology":     in.CacheTopology,
		"persistence_mode":   in.PersistenceMode,
		"tls_mode":           in.TLSMode,
	} {
		if value != "" {
			body[key] = value
		}
	}
	return createManagedDatabaseAndWait(ctx, cl, func() (map[string]any, error) {
		return cl.CreateManagedDatabase(ctx, body)
	})
}

func createManagedDatabaseAndWait(ctx context.Context, cl *client.Client, create func() (map[string]any, error)) (ManagedDatabaseResult, error) {
	created, err := create()
	if err != nil {
		return ManagedDatabaseResult{}, err
	}
	id, _ := created["id"].(string)
	if id == "" {
		return ManagedDatabaseResult{}, fmt.Errorf("create response did not include a database id")
	}
	err = waitForStatus(ctx,
		func() (map[string]any, error) { return cl.GetManagedDatabase(ctx, id) },
		"status", []string{"active"}, []string{"error"}, defaultCreateTimeout)
	if err != nil {
		return ManagedDatabaseResult{}, fmt.Errorf("database %s did not become active: %w", id, err)
	}
	obj, err := cl.GetManagedDatabase(ctx, id)
	if err != nil {
		return ManagedDatabaseResult{}, err
	}
	return ManagedDatabaseResult{ManagedDatabase: withConnectionPort(obj)}, nil
}

func getManagedDatabase(ctx context.Context, cl *client.Client, in GetManagedDatabaseInput) (ManagedDatabaseResult, error) {
	obj, err := cl.GetManagedDatabase(ctx, in.ID)
	if err != nil {
		return ManagedDatabaseResult{}, err
	}
	return ManagedDatabaseResult{ManagedDatabase: withConnectionPort(obj)}, nil
}

func listManagedDatabases(ctx context.Context, cl *client.Client, _ ListManagedDatabasesInput) (ManagedDatabaseListResult, error) {
	items, err := cl.ListManagedDatabases(ctx)
	if err != nil {
		return ManagedDatabaseListResult{}, err
	}
	for _, item := range items {
		withConnectionPort(item)
	}
	return ManagedDatabaseListResult{Databases: items, Count: len(items)}, nil
}

func deleteManagedDatabase(ctx context.Context, cl *client.Client, in DeleteManagedDatabaseInput) (DeleteResult, error) {
	backups, err := cl.DeleteManagedDatabaseWithBackups(ctx, in.ID, in.DeleteBackups)
	if err != nil {
		return DeleteResult{}, err
	}
	err = waitForGone(ctx, func() (map[string]any, error) { return cl.GetManagedDatabase(ctx, in.ID) }, defaultDeleteTimeout)
	if err != nil {
		return DeleteResult{}, fmt.Errorf("database %s was not removed: %w", in.ID, err)
	}
	return DeleteResult{ID: in.ID, Deleted: true, Backups: backups}, nil
}

func restartManagedDatabase(ctx context.Context, cl *client.Client, in RestartManagedDatabaseInput) (OKResult, error) {
	message, err := cl.RestartManagedDatabaseWithMessage(ctx, in.ID)
	if err != nil {
		return OKResult{}, err
	}
	if message == "" {
		message = "database restart queued"
	}
	return okResult(message), nil
}

func resetManagedDatabasePassword(ctx context.Context, cl *client.Client, in ManagedDatabaseIDInput) (PasswordResult, error) {
	obj, err := cl.ResetManagedDatabasePassword(ctx, in.ID)
	if err != nil {
		return PasswordResult{}, err
	}
	pw, _ := obj["password"].(string)
	return PasswordResult{Password: pw}, nil
}

// resizeOutcomeNotReported is added to the result on an older panel, which sends no resize_pending.
const resizeOutcomeNotReported = "This panel does not report whether a resize finished. The database shows the requested plan, but a task that failed on the server is not detected here: check the \"Resizing managed database\" and \"Modify Disk\" tasks with user.task.list."

func resizeManagedDatabase(ctx context.Context, cl *client.Client, in ResizeManagedDatabaseInput) (ResizeManagedDatabaseResult, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultCreateTimeout)
	defer cancel()
	out, err := cl.ResizeManagedDatabaseAndWait(ctx, in.ID, in.DBPlanID, pollInterval())
	if err != nil {
		return ResizeManagedDatabaseResult{}, err
	}
	message := out.Message
	if _, known := client.ManagedDatabaseResizePending(out.Database); !known {
		message = strings.TrimSpace(strings.TrimSpace(message) + " " + resizeOutcomeNotReported)
	}
	return ResizeManagedDatabaseResult{
		ManagedDatabase: withConnectionPort(out.Database),
		RestartRequired: out.RestartRequired,
		Message:         message,
	}, nil
}

type UpgradeManagedDatabaseResult struct {
	OK      bool   `json:"ok"`
	TaskID  string `json:"task_id,omitempty"`
	Message string `json:"message,omitempty"`
}

func upgradeManagedDatabase(ctx context.Context, cl *client.Client, in UpgradeManagedDatabaseInput) (UpgradeManagedDatabaseResult, error) {
	res, err := cl.UpgradeManagedDatabaseWithOptions(ctx, in.ID, in.TargetVersion, in.ParameterGroupID)
	if err != nil {
		return UpgradeManagedDatabaseResult{}, err
	}
	msg := res.Message
	if msg == "" {
		msg = fmt.Sprintf("Upgrade to %s queued (asynchronous). A backup is taken first; the database is OFFLINE while the upgrade runs, and there is no downgrade back to the previous version.", in.TargetVersion)
	}
	msg += " Check progress with user.managed_database.get (watch engine_version, status, and last_error)."
	if res.TaskID != "" {
		msg += fmt.Sprintf(" Task ID: %s.", res.TaskID)
	}
	return UpgradeManagedDatabaseResult{OK: true, TaskID: res.TaskID, Message: msg}, nil
}

func resyncManagedDatabaseReplicas(ctx context.Context, cl *client.Client, in ManagedDatabaseIDInput) (OKResult, error) {
	if err := cl.ResyncManagedDatabaseReplicas(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("replica resync queued"), nil
}

func retryManagedDatabase(ctx context.Context, cl *client.Client, in RetryManagedDatabaseInput) (OKResult, error) {
	if err := cl.RetryManagedDatabaseWithOptions(ctx, in.ID, in.ConfirmDataLoss); err != nil {
		return OKResult{}, err
	}
	return okResult("database retry queued"), nil
}

func acknowledgeManagedDatabaseError(ctx context.Context, cl *client.Client, in ManagedDatabaseIDInput) (OKResult, error) {
	if err := cl.AcknowledgeManagedDatabaseError(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("error acknowledged"), nil
}

// ── replica handlers ────────────────────────────────────────────────────────

func createDatabaseReplica(ctx context.Context, cl *client.Client, in CreateDatabaseReplicaInput) (ManagedDatabaseResult, error) {
	body := map[string]any{"db_plan_id": in.DBPlanID, "vpc_subnet_id": in.VPCSubnetID}
	if in.Name != "" {
		body["name"] = in.Name
	}
	// A replica converges the same way a primary does (its own row -> active).
	return createManagedDatabaseAndWait(ctx, cl, func() (map[string]any, error) {
		return cl.CreateDatabaseReplica(ctx, in.PrimaryID, body)
	})
}

// ── parameter group handlers ────────────────────────────────────────────────

func createDBParameterGroup(ctx context.Context, cl *client.Client, in CreateDBParameterGroupInput) (DBParameterGroupResult, error) {
	body := map[string]any{"name": in.Name, "engine": in.Engine, "parameters": in.Parameters}
	obj, err := cl.CreateDBParameterGroup(ctx, body)
	if err != nil {
		return DBParameterGroupResult{}, err
	}
	return DBParameterGroupResult{ParameterGroup: obj}, nil
}

func getDBParameterGroup(ctx context.Context, cl *client.Client, in GetDBParameterGroupInput) (DBParameterGroupResult, error) {
	obj, err := cl.GetDBParameterGroup(ctx, in.ID)
	if err != nil {
		return DBParameterGroupResult{}, err
	}
	return DBParameterGroupResult{ParameterGroup: obj}, nil
}

func listDBParameterGroups(ctx context.Context, cl *client.Client, _ ListDBParameterGroupsInput) (DBParameterGroupListResult, error) {
	items, err := cl.ListDBParameterGroups(ctx)
	if err != nil {
		return DBParameterGroupListResult{}, err
	}
	return DBParameterGroupListResult{ParameterGroups: items, Count: len(items)}, nil
}

func updateDBParameterGroup(ctx context.Context, cl *client.Client, in UpdateDBParameterGroupInput) (DBParameterGroupResult, error) {
	body := map[string]any{}
	if in.Name != nil {
		body["name"] = *in.Name
	}
	if in.Parameters != nil {
		body["parameters"] = in.Parameters
	}
	obj, err := cl.UpdateDBParameterGroup(ctx, in.ID, body)
	if err != nil {
		return DBParameterGroupResult{}, err
	}
	return DBParameterGroupResult{ParameterGroup: obj}, nil
}

func deleteDBParameterGroup(ctx context.Context, cl *client.Client, in DeleteDBParameterGroupInput) (DeleteResult, error) {
	if err := cl.DeleteDBParameterGroup(ctx, in.ID); err != nil {
		return DeleteResult{}, err
	}
	return DeleteResult{ID: in.ID, Deleted: true}, nil
}

func registerManagedDatabaseTools(s *mcp.Server, deps Deps) {
	// Databases.
	Register(s, deps, Spec{Name: "user.managed_database.create", Description: "Create a managed database (mysql, mariadb, postgresql) or managed cache (valkey, redis) and wait until it is active. A cache can be refused with 422 cache_not_supported_on_location or 409 node_upgrade_required (nothing is created); a cache_topology value other than standalone is a 422 validation error on the field cache_topology. A cache result carries connection_port, the port to connect to. Cache ACL users are managed in the panel, not by a tool." + locationIDAliasNote}, createManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.list", Description: "List all managed databases owned by the caller."}, listManagedDatabases)
	Register(s, deps, Spec{Name: "user.managed_database.get", Description: "Get a managed database by UUID. resize_pending true means db_plan_id and credit_value are not proven yet and can still return to the old values."}, getManagedDatabase)
	Register(s, deps, Spec{
		Name:           "user.managed_database.delete",
		Description:    "Delete a managed database and wait until removed. DESTRUCTIVE: requires \"confirm\": true. Ask the user first. By default the database's backups are kept and stay restorable (user.deleted_database_backup.list); set delete_backups true to delete them too (irreversible). The result then carries backups {deleted, remaining, reason?}; a backup destination that refuses never fails the delete, retention finishes the removal.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.managed_database.delete: deleting a managed database destroys the running database (offline immediately, no way back; with delete_backups=true its backups are also deleted permanently). Ask the user first. Send \"confirm\": true only when the user agreed.",
	}, deleteManagedDatabase)
	Register(s, deps, Spec{
		Name:           "user.managed_database.restart",
		Description:    "Restart a managed database now; a resize that waits for a restart is applied by stopping and starting the server, and a server that is off is started (cuts active connections, a few minutes of downtime). DESTRUCTIVE: requires \"confirm\": true. Ask the user first. The result message says what happens. Refused with 409 task_running, database_busy, resize_pending, database_suspended or insufficient_host_memory: nothing is stopped. 409 restart_pending: the database is already being restarted and this request sends nothing more. 409 restart_refused: the restart was not confirmed and the server may still switch off (if it does, it is started again automatically); check the database before repeating. 409 start_refused: the server was off and could not be started yet; the start is tried again automatically for a while, and if the server stays off last_error says so and restart starts it. Also refused with 409 restore_not_activated until a restore-to-new database activates, including a failed restore.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.managed_database.restart: this restarts the database server now, cutting active connections and causing a few minutes of downtime. Ask the user first. Send \"confirm\": true only when the user agreed to a restart now.",
	}, restartManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.reset_password", Description: "Reset the admin password; returns the new password once. Refused with 409 restore_not_activated until a restore-to-new database activates; no password is returned on refusal."}, resetManagedDatabasePassword)
	Register(s, deps, Spec{Name: "user.managed_database.resize", Description: "Resize a managed database to a new plan and wait for the outcome (until resize_pending is false). The new plan is billed when the resize is done; a failed resize puts the previous plan and price back and is returned as an error. A panel that sends no resize_pending does not report the outcome: the tool then only waits until the plan stays unchanged, and the message says to check the tasks. A change already in progress (task_running, resize_pending, restart_pending) is waited for. restart_required true means the new size applies after user.managed_database.restart. Refused with 409 restore_not_activated until a restore-to-new database activates; no plan change starts on refusal."}, resizeManagedDatabase)
	Register(s, deps, Spec{
		Name:           "user.managed_database.upgrade",
		Description:    "Start an asynchronous in-place engine version upgrade on a managed database. DESTRUCTIVE: requires \"confirm\": true. Ask the user first: the database is OFFLINE while the upgrade runs, and there is NO downgrade back to the previous version. This tool ONLY starts the upgrade (sent once; do not retry blindly on a lost reply or 5xx) and returns the panel's message and task_id. Optional parameter_group_id attaches a group for the target version (needed if the current group is pinned to another version); apply it afterwards via user.managed_database.apply_parameter_group with user consent. A backup runs first, then status moves to \"upgrading\", and engine_version changes only after completion. Poll user.managed_database.get to check engine_version, status, and last_error. Refused with 409 upgrade_in_progress while an upgrade is open, or 409 node_upgrade_required when the host needs an update.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.managed_database.upgrade: the database will be OFFLINE while the upgrade runs, and there is NO way back (no downgrade to the previous engine version). Ask the user first. Send \"confirm\": true only when the user agreed to the downtime and irreversible upgrade.",
	}, upgradeManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.resync_replicas", Description: "Resync a managed database's replicas."}, resyncManagedDatabaseReplicas)
	Register(s, deps, Spec{
		Name:           "user.managed_database.retry",
		Description:    "Rebuild a managed database server from its image. DESTRUCTIVE: rebuilds the server, all data on it is deleted. Requires \"confirm\": true and \"confirm_data_loss\": true (passed unchanged to the API; never auto-filled). Despite the name, this is NOT a resume; the panel refuses without confirm_data_loss=true (409 data_loss_confirmation_required). Ask the user first.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.managed_database.retry: this rebuilds the server, all data on it is deleted (not a resume). Ask the user first. Send \"confirm\": true and \"confirm_data_loss\": true only when the user agreed to rebuild this database and lose all data on it.",
	}, retryManagedDatabase)
	Register(s, deps, Spec{Name: "user.managed_database.acknowledge_error", Description: "Acknowledge a managed database's last error."}, acknowledgeManagedDatabaseError)

	// Replica (get/delete via the managed_database tools by the replica's id).
	Register(s, deps, Spec{Name: "user.db_replica.create", Description: "Create a read replica of a primary database and wait until active. A valkey or redis primary with persistence_mode none (422 replica_needs_persistence) or one that requires TLS, which includes every public one (422 replica_tls_not_supported), cannot have replicas."}, createDatabaseReplica)

	// Parameter groups.
	Register(s, deps, Spec{Name: "user.db_parameter_group.create", Description: "Create a database parameter group."}, createDBParameterGroup)
	Register(s, deps, Spec{Name: "user.db_parameter_group.list", Description: "List all database parameter groups."}, listDBParameterGroups)
	Register(s, deps, Spec{Name: "user.db_parameter_group.get", Description: "Get a database parameter group by UUID."}, getDBParameterGroup)
	Register(s, deps, Spec{Name: "user.db_parameter_group.update", Description: "Update a parameter group's name or parameters. Editing a group changes NO database automatically: databases using it move to parameter_status \"changes_waiting\" (databases_waiting in the response says how many) until you call user.managed_database.apply_parameter_group on each one. Ask the user before restarting."}, updateDBParameterGroup)
	Register(s, deps, Spec{
		Name:           "user.db_parameter_group.delete",
		Description:    "Delete a database parameter group. DESTRUCTIVE: requires \"confirm\": true. Ask the user first. Refused with 409 parameter_group_in_use while any database or cache still uses it.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.db_parameter_group.delete: deletes this parameter group permanently (no way back; refused with 409 parameter_group_in_use if any database still uses it). Ask the user first. Send \"confirm\": true only when the user agreed.",
	}, deleteDBParameterGroup)
}
