// Package tools is the MCP tool framework and the golden instance/vpc tools.
//
// A "tool" here is one MCP tool (an agent-callable action) bound to a business
// function that talks to the platform API through the shared
// terraform-provider-iaas client. The framework (this file) supplies the
// cross-cutting behavior every tool needs so each business function stays a
// thin, readable mapping onto client calls:
//
//   - per-request client acquisition from the TokenSource seam (the token
//     rides on ctx, put there by the bearer-auth middleware - see
//     internal/iaasauth),
//   - error mapping: a client *APIError becomes a clear MCP tool error with
//     the same hints spec 17 mandates (401/403 -> IP-lock/scope; 422 -> field
//     errors; 404 -> not found; 429 -> retryable),
//   - a destructive-op confirm gate (delete/destroy tools refuse unless the
//     caller passes confirm:true),
//   - an idempotency-key seam (an optional key on the input is threaded onto
//     ctx for client methods that support the Idempotency-Key header).
//
// Async convergence (poll a task/resource to a terminal state) lives in
// async.go and is invoked by the create/delete business functions directly,
// reusing the provider's waiter package and its Ready/Fail predicates.
package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/iaas-mcp-server/internal/iaasauth"
	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Deps are the collaborators every tool needs. It is built once in main and
// passed to Register. TokenSource is the ONLY way a tool obtains an API
// client, so auth stays isolated behind that seam.
type Deps struct {
	TokenSource iaasauth.TokenSource

	// RawAPI shares TokenSource credentials and transport settings for
	// operations the pinned SDK cannot perform, including single-shot migration.
	RawAPI iaasauth.RawAPISource

	// NodeHTTPClient is the HTTP client the sandbox run API tools use to call a sandbox's NODE after minting a token
	// (internal/tools/runapi_node.go). Nil = a plain client that never follows a redirect. Tests inject one.
	NodeHTTPClient *http.Client

	// AllowInsecureNodeURL lets those tools call an http:// node address. It exists for tests against a local
	// server; production leaves it false and the tools refuse any address that is not https.
	AllowInsecureNodeURL bool
}

// Spec is the static description of a tool: its wire name, its human/agent
// description, and whether it is destructive (which turns on the confirm gate).
type Spec struct {
	// Name is the MCP tool name, e.g. "user.instance.create".
	Name string
	// Description is shown to the agent; keep it action-oriented and note any
	// gate (e.g. "requires confirm:true").
	Description string
	// Destructive marks delete/destroy tools. When true, the framework refuses
	// the call unless the input carries confirm:true (see confirmer / Confirm).
	Destructive bool
	// ConfirmRefusal overrides the default refusal error when Destructive is
	// true and confirm is not set, so callers learn the exact impact.
	ConfirmRefusal string
	// Admin marks tools that call the admin API (prefix /v1). It does NOT change
	// auth (the same Bearer pass-through seam is used; the admin API authorizes
	// server-side), it only enriches a 401/403 into an admin-scope hint so the
	// caller knows to present an admin-scoped, IP-registered token.
	Admin bool
}

// Handler is a tool's business function: given the per-request client and the
// typed input, it performs the API calls and returns the typed output. It
// returns the RAW error from the client; the framework applies MapError so
// every tool maps errors identically.
type Handler[In, Out any] func(ctx context.Context, cl *client.Client, in In) (Out, error)

// Register wires one tool onto the MCP server: it builds the cross-cutting
// wrapper around fn and hands it to mcp.AddTool, which auto-generates the
// input/output JSON schema from the In/Out types and validates incoming
// arguments before the handler runs.
func Register[In, Out any](s *mcp.Server, deps Deps, spec Spec, fn Handler[In, Out]) {
	// AddTool panics on a schema error, so a name is only recorded once the tool
	// is actually, successfully registered.
	mcp.AddTool(s, &mcp.Tool{
		Name:        spec.Name,
		Description: spec.Description,
	}, wrap(deps, spec, fn))
	recordToolName(spec.Name)
}

// toolNameRecorder is a test-only hook. The MCP Go SDK exposes no public way to
// enumerate a server's registered tools without a live client session, so
// RegisteredToolNames captures each name at registration through this hook. It
// is nil in normal operation (production RegisterAll records nothing).
//
// The field is an atomic.Pointer, not a plain var behind recorderMu, on purpose:
// RegisteredToolNames holds recorderMu for the whole RegisterAll it drives, and
// RegisterAll calls recordToolName synchronously, so a mutex in recordToolName
// would re-enter recorderMu and deadlock. The atomic makes recordToolName's read
// and RegisteredToolNames' set/clear race-free without any lock (verified under
// go test -race). recorderMu still serializes concurrent RegisteredToolNames
// callers so their name slices never interleave.
var (
	recorderMu       sync.Mutex
	toolNameRecorder atomic.Pointer[func(string)]
)

func recordToolName(name string) {
	if fn := toolNameRecorder.Load(); fn != nil {
		(*fn)(name)
	}
}

// RegisteredToolNames returns the name of every tool RegisterAll registers. It
// registers all families onto a throwaway server (registration does not require
// a live token, so a zero-value Deps is fine) and captures each name via the
// recorder hook. Intended for the tri-sync coverage gate.
func RegisteredToolNames() []string {
	recorderMu.Lock()
	defer recorderMu.Unlock()

	var names []string
	fn := func(n string) { names = append(names, n) }
	toolNameRecorder.Store(&fn)
	defer toolNameRecorder.Store(nil)

	RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "trisync-enum", Version: "test"}, nil), Deps{})
	return names
}

// wrap turns a Handler into an mcp.ToolHandlerFor, layering (in order) the
// confirm gate, the idempotency-key seam, client acquisition, and error
// mapping around the business function.
func wrap[In, Out any](deps Deps, spec Spec, fn Handler[In, Out]) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out

		// Destructive-confirm gate. A destructive tool's input MUST embed
		// Confirm; refuse the call until confirm:true is supplied so an agent
		// cannot delete/destroy on a slip.
		if spec.Destructive && !confirmed(in) {
			if spec.ConfirmRefusal != "" {
				return nil, zero, errors.New(spec.ConfirmRefusal)
			}
			return nil, zero, fmt.Errorf(
				"refusing destructive operation %q: pass \"confirm\": true to authorize it",
				spec.Name,
			)
		}

		// Idempotency-key seam: if the input carries a non-empty key, thread it
		// onto ctx so a client method that supports the Idempotency-Key header
		// (e.g. Kubernetes create, in a later phase) can pick it up. The golden
		// instance/vpc create endpoints do NOT carry the idempotency.user
		// middleware server-side, so they ignore it; the seam is here so those
		// later tools need no extra wiring.
		if key := idempotencyKeyOf(in); key != "" {
			ctx = withIdempotencyKey(ctx, key)
		}

		// Every list call pages through all pages up to the item cap (the
		// input's limit, else the default); see ListLimit.
		// A list-like tool (its result can say truncated) pages through every page, 100 rows at a time, up to the
		// item cap. The client is asked for one row more than the cap so an exact fit is not reported as truncated.
		listCap := 0
		if isListResult(reflect.TypeOf(zero)) {
			listCap = listCapOf(in, spec.Name)
			ctx = client.WithListLimit(ctx, listCap+1)
			ctx = client.WithListPageSize(ctx, 100)
		}

		cl, err := deps.TokenSource(ctx)
		if err != nil {
			// No/invalid token reached the tool. In production the auth
			// middleware rejects this before the tool runs (HTTP 401); this is
			// the defensive in-band failure.
			return nil, zero, fmt.Errorf("authentication required: %w", err)
		}

		out, err := fn(ctx, cl, in)
		if err != nil {
			return nil, zero, mapToolError(spec, err)
		}
		if listCap > 0 {
			applyListCap(&out, listCap)
		}
		return nil, out, nil
	}
}

// mapToolError applies MapError, then for an admin tool that got a 401/403
// replaces the generic access-denied wording with an admin-scope hint: the
// admin API needs an admin-scoped token that is registered from the calling IP
// (admin tokens are IP-locked) and enabled.
func mapToolError(spec Spec, err error) error {
	mapped := MapError(err)
	if !spec.Admin {
		return mapped
	}
	var apiErr *client.APIError
	if errors.As(mapped, &apiErr) && (apiErr.Status == 401 || apiErr.Status == 403) {
		return fmt.Errorf(
			"admin authorization failed: this tool calls the admin API and needs an admin-scoped token "+
				"that is enabled and registered from this IP (admin tokens are IP-locked): %w",
			apiErr,
		)
	}
	return mapped
}

// reasonAccountLocked is the typed API refusal of an account on hold after a
// gateway chargeback (HTTP 403, or 422 on a billed create).
const reasonAccountLocked = "account_locked"

// Typed refusals of a point-in-time restore (422, a time that cannot be restored)
// and of an S3 access key or bucket delete (409, backups of deleted databases).
const (
	reasonTargetTimeOutOfRange = "target_time_out_of_range"
	reasonNeededByBackups      = "needed_by_backups"
)

// Typed 503 refusals of a VPC create or a subnet create on a Proxmox location.
//
//   - vpc_network_unavailable: the location cannot take the network (a lasting
//     refusal, for example several EVPN controllers). No Retry-After: retrying will not help.
//   - vpc_sdn_sync_failed: the network sync failed for a transient reason and the VPC was
//     not kept. Retry-After names the wait; the shared client already replayed it a few times.
const (
	reasonVpcNetworkUnavailable = "vpc_network_unavailable"
	reasonVpcSdnSyncFailed      = "vpc_sdn_sync_failed"
)

// MapError converts a client *APIError into a tool-facing error carrying the
// hints spec 17 requires. The client's APIError.Error() already appends the
// IP-lock/scope hint for 401/403 and formats 422 field errors, so MapError
// only prefixes a stable, machine-greppable category. Non-APIError errors
// (transport failures, waiter timeouts, terminal task-fail states) pass
// through unchanged.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	// An account on hold (chargeback lock): 403 on any user call, 422 on a billed
	// create. Never retryable; only a platform administrator lifts it.
	if apiErr.Reason == reasonAccountLocked && (apiErr.Status == 401 || apiErr.Status == 403 || apiErr.Status == 422) {
		return fmt.Errorf("account on hold (account_locked): do NOT retry this or any other call, it will keep failing and nothing was created or changed. Stop and tell the user their account is on hold and that they must open a support ticket: %w", err)
	}
	switch apiErr.Status {
	case 404:
		return fmt.Errorf("not found: %w", err)
	case 401, 403:
		return fmt.Errorf("access denied: %w", err)
	case 409:
		if apiErr.Reason == "vpc_in_use" || apiErr.Reason == "vpc_subnet_in_use" {
			return fmt.Errorf("deletion did not start (%s). Release the assigned addresses before trying again. %w", apiErr.Reason, err)
		}
		// A create aimed at a VPC that is being deleted is a permanent refusal
		// for that VPC: nothing was created and a retry gets the same answer.
		if apiErr.Reason == client.ReasonVpcDeleting {
			return fmt.Errorf("refused (vpc_deleting): the target VPC is being deleted, so nothing was created and retrying will not help; use another VPC: %w", err)
		}
		// Another request was in progress (typed, WITH Retry-After: the managed
		// database backup and restore admission answers 409 database_busy, a different refusal,
		// without that header, and that one is a real conflict that lasts until
		// the other operation ends, so it gets no hint). The shared
		// client already repeated the call a few times within a short budget;
		// the panel guarantees nothing was created, changed or deleted, so the
		// caller may simply repeat the same call.
		if apiErr.RetryAfter > 0 && (apiErr.Reason == client.ReasonAddressReservationBusy || apiErr.Reason == client.ReasonConcurrentUpdateRetry) {
			return fmt.Errorf("busy (%s): another request was in progress and the call was retried a few times; nothing was created, changed or deleted, so it is safe to repeat the same call: %w", apiErr.Reason, err)
		}
		// A deploy or reinstall of an instance whose delete is running or failed
		// is refused before any task: nothing changed, deploying cannot help.
		if apiErr.Reason == client.ReasonDeleteState {
			return fmt.Errorf("refused (delete_state): this instance is being deleted, or its delete failed, so it cannot be deployed; nothing was changed. Send the delete again (user.instance.delete) to finish or restart it: %w", err)
		}
		// A delete refused while a public address change is on its way to the
		// host clears by itself; the wait is the panel's Retry-After.
		if apiErr.Reason == client.ReasonPublicIPOperationInFlight {
			wait := "a short while"
			if apiErr.RetryAfter > 0 {
				wait = apiErr.RetryAfter.String()
			}
			return fmt.Errorf("refused (public_ip_operation_in_flight): a public address change is still being applied; nothing was changed, repeat the same call after %s: %w", wait, err)
		}
		if hint := instanceRefusalHint(apiErr.Reason); hint != "" {
			return fmt.Errorf("%s (%s): %w", hint, apiErr.Reason, err)
		}
		if hint := databaseRefusalHint(apiErr.Reason); hint != "" {
			return fmt.Errorf("%s (%s): %w", hint, apiErr.Reason, err)
		}
		return err
	case 422:
		// The panel checks an instance hostname (RFC 1123) and the cloud-init user data when they are
		// submitted; the field message (errors.hostname, errors.cloudcfg) is in err.
		switch apiErr.Reason {
		case "credit_limit_reached":
			return fmt.Errorf("refused (credit_limit_reached): credit limit reached, pay the open invoice or ask for a higher limit; nothing was created and repeating the call will not help until the user acts: %w", err)
		case "insufficient_credit":
			return fmt.Errorf("refused (insufficient_credit): not enough credit, top up; nothing was created and repeating the call will not help until the user tops up: %w", err)
		case client.ReasonInvalidHostname:
			return fmt.Errorf("validation failed (invalid_hostname): the hostname must be a host name: letters, digits and hyphens, dots between parts, each part 1-63 characters without a hyphen at either end, 253 characters in all; an underscore or other character is refused. Nothing was deployed; correct it and repeat the call: %w", err)
		case client.ReasonInvalidCloudConfig:
			return fmt.Errorf("validation failed (invalid_cloud_config): cloudcfg must be cloud-init YAML (for example starting with #cloud-config), not a script; runcmd, bootcmd, write_files, packages, users and ssh_authorized_keys must be lists. The message names the key or line. Correct it and repeat the call: %w", err)
		}
		if hint := instanceRefusalHint(apiErr.Reason); hint != "" {
			return fmt.Errorf("%s (%s): %w", hint, apiErr.Reason, err)
		}
		if hint := databaseRefusalHint(apiErr.Reason); hint != "" {
			return fmt.Errorf("%s (%s): %w", hint, apiErr.Reason, err)
		}
		return fmt.Errorf("validation failed: %w", err)
	case 500:
		// A database failure never carries SQL text: a fixed sentence and the
		// typed reason. The cause is on the panel side, not in the request.
		if apiErr.Reason == client.ReasonDatabaseError {
			return fmt.Errorf("panel database error (database_error): not caused by the request; try again later, and report it to the platform administrator if it persists: %w", err)
		}
		return err
	case 503:
		if apiErr.Reason == reasonVpcNetworkUnavailable {
			return fmt.Errorf("refused (vpc_network_unavailable): this location cannot take the network right now, so nothing was created and retrying will not help. Do NOT repeat the call; tell the user to contact support or pick another location: %w", err)
		}
		if apiErr.Reason == reasonVpcSdnSyncFailed {
			wait := "a minute"
			if apiErr.RetryAfter > 0 {
				wait = apiErr.RetryAfter.String()
			}
			return fmt.Errorf("unavailable (vpc_sdn_sync_failed, retryable): the network could not be provisioned and the call was retried a few times; the VPC was not kept. Repeat the same call once, after %s; if it fails again, stop and tell the user: %w", wait, err)
		}
		return err
	case 429:
		// Idempotent requests were already retried by the shared client; a
		// single-attempt command (volume mutations, snapshot and backup
		// creation) is never replayed by it, and its gate refusals are waited
		// out by volumeop. A 429 that still reaches here is surfaced as
		// retryable, with the wait the API named in Retry-After when present.
		if apiErr.RetryAfter > 0 {
			return fmt.Errorf("rate limited (retryable, retry after %s): %w", apiErr.RetryAfter, err)
		}
		return fmt.Errorf("rate limited (retryable): %w", err)
	default:
		return err
	}
}

// instanceRefusalHint says what to do about a typed refusal of a reinstall or of a
// change to an instance's processors. Empty for any other reason.
func instanceRefusalHint(reason string) string {
	switch reason {
	case "reinstall_extra_disks":
		return "refused: the instance has additional disks or attached volumes and nothing was changed. Do NOT delete a disk on your own to get past this: deleting it erases its data. Show this to the user and let the user decide"
	case "hypervisor_max_vcpu":
		return "refused: the host cannot give the instance this many processors and nothing was changed; use fewer processors or another host"
	case "cpu_instance_busy":
		return "refused: an earlier processor change of this instance is not confirmed yet and nothing was changed; repeat the same call in a few minutes"
	case "cpu_plan_change_required":
		return "refused: this plan has dedicated processors and nothing was changed; assign the instance first without changing the plan, then change the plan"
	}
	return ""
}

// databaseRefusalHint says what to do about a typed refusal of a managed
// database, cache or database plan call. Empty for any other reason.
func databaseRefusalHint(reason string) string {
	switch reason {
	case client.ReasonTaskRunning, client.ReasonResizePending:
		return "refused, retryable: an earlier change is not finished and nothing was changed; repeat the same call in a few minutes"
	case client.ReasonRestartPending:
		return "refused: a restart is already on its way and nothing was changed; for a restart call do not repeat, the restart that is already on its way does the work; for other calls repeat in a few minutes"
	case client.ReasonDatabaseBusy:
		return "refused: another operation is running on this database and nothing was started; repeat the call when it has finished"
	case client.ReasonDatabaseSuspended:
		return "refused: the database is suspended, so it cannot be restarted; repeating the call will not help"
	case client.ReasonInsufficientHostMemory:
		return "refused: there is not enough free memory for the new size and the database keeps running; choose a smaller plan or tell the user to contact support"
	case client.ReasonRestartRefused:
		return "refused: the restart was not confirmed and the server may still switch off (if it does, it is started again automatically); check the database before repeating"
	case client.ReasonStartRefused:
		return "refused: the server was off and could not be started yet; the start is tried again automatically for a while, and if the server stays off last_error says so and restart starts it"
	case client.ReasonPlanInUse:
		return "refused: databases still use this plan, so it was not deleted"
	case client.ReasonCacheNotSupportedOnLocation:
		return "refused: caches are not available in this location and nothing was created; use another location"
	case client.ReasonCacheTopologyNotSupported:
		return "refused: only a standalone cache is available; nothing was created"
	case client.ReasonReplicaNeedsPersistence:
		return "refused: a cache without persistence cannot have replicas"
	case client.ReasonReplicaTLSNotSupported:
		return "refused: a cache that requires TLS cannot have replicas"
	case client.ReasonNodeUpgradeRequired:
		return "refused: the server's host must be updated before this action can run; tell the user to contact support"
	case client.ReasonRestartConfirmationRequired:
		return "refused: this change restarts the database server and cuts active connections; nothing was changed. Prefer restart=\"later\" where supported (applies live settings with no restart). Ask the user first. Send restart=\"now\" (with confirm=true) or confirm_restart=true only when the user explicitly agreed to a restart now"
	case client.ReasonUpgradeInProgress:
		return "refused: an engine version upgrade is already open on this database and nothing was changed; while the database status is upgrading, wait until it finishes; if the message says the upgrade did not finish, or the status is error, stop and tell the user to contact support"
	case client.ReasonPolicyInUse:
		return "refused: attached databases still use point-in-time recovery on this policy; detach them first"
	case client.ReasonParameterGroupInUse:
		return "refused: one or more databases still use this parameter group; switch or detach them first"
	case reasonTargetTimeOutOfRange:
		return "refused: the database cannot be restored to that time and nothing was changed. The message names the window or the nearest times that can be restored; show them to the user and let the user choose, do not pick another time yourself"
	case reasonNeededByBackups:
		return "refused: backups of deleted databases still need this storage, so nothing was deleted and repeating the call will not help until those backups are gone (user.deleted_database_backup.list shows them). Deleting backups is permanent: ask the user first"
	}
	return ""
}

// OKResult is the structured output for action tools that mutate state but
// return no object (attach/detach, add/remove a child, enable/disable, resize,
// restart). OK is always true on success; a failure comes back as an error
// result instead.
type OKResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// okResult is the conventional success value for a void action.
func okResult(msg string) OKResult { return OKResult{OK: true, Message: msg} }

// asObjectList coerces an envelope array value (decoded as []any of
// map[string]any) into []map[string]any, dropping any non-object elements. It
// never panics on an absent or mistyped value; it returns an empty slice.
func asObjectList(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// ── confirm gate ────────────────────────────────────────────────────────────

// confirmer is implemented by any input that gates a destructive operation.
// Destructive tool inputs get it for free by embedding Confirm.
type confirmer interface {
	confirmed() bool
}

// Confirmation is embedded in a destructive tool's input struct to add the
// confirm:true gate. It is intentionally not required by the JSON schema
// (absent -> false -> refused) so the refusal message, not a schema error,
// explains what to do.
//
// The type name deliberately differs from its field name (Confirm): an
// embedded struct whose type and field share a name collides under Go field
// promotion, which hides the promoted field from reflect.VisibleFields and so
// drops it from the SDK's generated JSON schema.
type Confirmation struct {
	Confirm bool `json:"confirm,omitempty" jsonschema:"set to true to authorize this destructive, irreversible operation"`
}

func (c Confirmation) confirmed() bool { return c.Confirm }

// confirmed reports whether in authorizes a destructive op. An input that does
// not embed Confirm is treated as not-confirmed (fail closed).
func confirmed[In any](in In) bool {
	if c, ok := any(in).(confirmer); ok {
		return c.confirmed()
	}
	return false
}

// ── idempotency seam ────────────────────────────────────────────────────────

// idempotent is implemented by any input that offers an idempotency key.
// Mutating inputs whose endpoint supports it embed Idempotent.
type idempotent interface {
	idempotencyKey() string
}

// Idempotent is embedded in a mutating tool's input to accept an optional
// idempotency key. Client methods that support the Idempotency-Key header read
// it back from ctx via IdempotencyKeyFromContext.
type Idempotent struct {
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"optional key that lets the server deduplicate a retried mutation"`
}

func (i Idempotent) idempotencyKey() string { return i.IdempotencyKey }

// idempotencyKeyOf returns the input's idempotency key, or "" when it carries
// none (input does not embed Idempotent, or the field is empty).
func idempotencyKeyOf[In any](in In) string {
	if i, ok := any(in).(idempotent); ok {
		return i.idempotencyKey()
	}
	return ""
}

type idempotencyKeyCtx struct{}

// withIdempotencyKey returns ctx carrying key.
func withIdempotencyKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, idempotencyKeyCtx{}, key)
}

// IdempotencyKeyFromContext returns the idempotency key threaded onto ctx by
// the framework, or "" if none. A business function passes it to a client
// method that supports the Idempotency-Key header.
func IdempotencyKeyFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(idempotencyKeyCtx{}).(string); ok {
		return v
	}
	return ""
}
