package tools

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
	"github.com/hypervisor-io/terraform-provider-iaas/waiter"
)

// Virtual Desktop tools (Beta, task 356): one tool per desktop endpoint of the
// customer API. Per server: get, enable, update (settings), disable, retry,
// end_session, password and set_user. Per account: the desktop and desktop-user
// lists, and the desktop-user status, delete and password actions.
//
// Every endpoint sits behind the desktop feature switch: with the feature off
// the platform answers 404 not_found with no existence hint, which MapError
// renders like any other not-found.
//
// Generated portal passwords (enable with user "new", the password endpoints,
// set_user with "new") are returned by the platform exactly ONCE, in the tool
// result, and never by any read. They are secrets: results carry them verbatim
// and nothing logs them.
//
// Enable, retry and set_user are asynchronous (the setup waits for the server
// to be running with no live task): enable and retry converge on the desktop
// GET (state ready, or attention as a terminal error carrying the platform's
// notice); the desktop setup is polled on the shared IAAS_MCP_POLL_INTERVAL
// seam like every other waiter here.

func init() {
	toolRegistrars = append(toolRegistrars, registerDesktopTools)
}

// defaultDesktopTimeout bounds the desktop-setup convergence. A full Windows
// account preparation can take as long as an OS deploy, so it shares the
// create default.
const defaultDesktopTimeout = defaultCreateTimeout

// -- inputs --------------------------------------------------------------------

// DesktopInstanceInput identifies the server whose desktop is acted on.
type DesktopInstanceInput struct {
	ID string `json:"id" jsonschema:"UUID of the server (instance)"`
}

// DesktopDisableInput is the confirm-gated disable input.
type DesktopDisableInput struct {
	ID string `json:"id" jsonschema:"UUID of the server (instance)"`
	Confirmation
}

// DesktopEndSessionInput is the confirm-gated end-session input.
type DesktopEndSessionInput struct {
	ID string `json:"id" jsonschema:"UUID of the server (instance)"`
	Confirmation
}

// DesktopEnableInput is user.instance.desktop.enable's arguments: the same
// body the enable endpoint takes.
type DesktopEnableInput struct {
	ID              string `json:"id" jsonschema:"UUID of the server (instance), a Windows server that is not suspended"`
	Mode            string `json:"mode" jsonschema:"managed (the platform creates and manages the Windows account) or existing (the credentials of an existing Windows account are given)"`
	User            string `json:"user" jsonschema:"new (create a desktop user; username required, a one-time portal password is returned), or the UUID of an existing desktop user of the account. keep is only for re-entering existing Windows credentials on an already-enabled existing desktop"`
	Username        string `json:"username,omitempty" jsonschema:"desktop user name for user new: 1-64 characters, [a-z0-9][a-z0-9._@-]{0,63}, unique per account"`
	DisplayName     string `json:"display_name,omitempty" jsonschema:"optional display name of the desktop user, up to 100 characters"`
	Admin           bool   `json:"admin,omitempty" jsonschema:"managed mode only: the desktop user opens the desktop as a Windows administrator (default false)"`
	WindowsUsername string `json:"windows_username,omitempty" jsonschema:"existing mode: the Windows account name, up to 64 characters"`
	WindowsPassword string `json:"windows_password,omitempty" jsonschema:"existing mode: the password of the existing Windows account, up to 256 characters (never trimmed)"`
	WindowsDomain   string `json:"windows_domain,omitempty" jsonschema:"existing mode: optional Windows domain, up to 64 characters"`
}

// DesktopSettingsInput is user.instance.desktop.update's arguments.
type DesktopSettingsInput struct {
	ID        string `json:"id" jsonschema:"UUID of the server (instance)"`
	Clipboard string `json:"clipboard" jsonschema:"clipboard direction between the local machine and the desktop: both, in, out or off"`
}

// DesktopRetryInput is user.instance.desktop.retry's arguments.
type DesktopRetryInput struct {
	ID    string `json:"id" jsonschema:"UUID of the server (instance)"`
	Reset bool   `json:"reset,omitempty" jsonschema:"true confirms a password reset and only applies while the desktop needs_reset (attention reason password_mismatch); otherwise ignored"`
}

// DesktopSetUserInput is user.instance.desktop.set_user's arguments.
type DesktopSetUserInput struct {
	ID          string `json:"id" jsonschema:"UUID of the server (instance)"`
	User        string `json:"user" jsonschema:"new (create a desktop user; username required, a one-time portal password is returned) or the UUID of an existing desktop user of the account. Assigning the same user changes nothing and returns no password"`
	Username    string `json:"username,omitempty" jsonschema:"desktop user name for user new: 1-64 characters, [a-z0-9][a-z0-9._@-]{0,63}, unique per account"`
	DisplayName string `json:"display_name,omitempty" jsonschema:"optional display name of the desktop user, up to 100 characters"`
}

// DesktopUserIDInput identifies one desktop user.
type DesktopUserIDInput struct {
	ID string `json:"id" jsonschema:"UUID of the desktop user"`
}

// DeleteDesktopUserInput is the confirm-gated desktop-user delete input.
type DeleteDesktopUserInput struct {
	ID string `json:"id" jsonschema:"UUID of the desktop user to delete"`
	Confirmation
}

// DesktopUserStatusInput is user.desktop_user.set_status's arguments.
type DesktopUserStatusInput struct {
	ID      string `json:"id" jsonschema:"UUID of the desktop user"`
	Enabled bool   `json:"enabled" jsonschema:"true enables, false disables; disabling ends all sessions and sign-ins of this desktop user"`
}

// ListDesktopsInput is user.desktop.list's arguments: the endpoint's optional
// filters plus the shared list cap.
type ListDesktopsInput struct {
	Search        string `json:"search,omitempty" jsonschema:"optional text matched against the server name, hostname, desktop user name or display name, and Windows account"`
	State         string `json:"state,omitempty" jsonschema:"optional state filter: ready, preparing, attention or in_use"`
	DesktopUserID string `json:"desktop_user_id,omitempty" jsonschema:"optional UUID: only desktops opened by this desktop user"`
	ProjectID     string `json:"project_id,omitempty" jsonschema:"optional project UUID, or unassigned for servers in no project"`
	ListLimit
}

// ListDesktopUsersInput is user.desktop_user.list's arguments.
type ListDesktopUsersInput struct {
	Search string `json:"search,omitempty" jsonschema:"optional text matched against the user name and display name"`
	Status string `json:"status,omitempty" jsonschema:"optional status filter: enabled or disabled"`
	Totp   string `json:"totp,omitempty" jsonschema:"optional authenticator-code filter: on or off"`
	ListLimit
}

// -- results -------------------------------------------------------------------

// DesktopActionResult carries the desktop after an action, plus the ONE-TIME
// password and the optional warning of an enable or set_user (both absent when
// no new desktop user was created).
type DesktopActionResult struct {
	Desktop map[string]any `json:"desktop,omitempty"`
	// Password is the one-time portal password, shown exactly once and never
	// returned by any read. A secret: store it safely; rotate it with
	// user.instance.desktop.password when lost.
	Password string `json:"password,omitempty"`
	Warning  string `json:"warning,omitempty"`
}

// DesktopPasswordResult carries a one-time portal password.
type DesktopPasswordResult struct {
	Password string `json:"password"`
}

// DesktopListResult wraps the desktop list plus its count.
type DesktopListResult struct {
	ListMeta
	Desktops []map[string]any `json:"desktops"`
	Count    int              `json:"count"`
}

// DesktopUserListResult wraps the desktop-user list plus its count.
type DesktopUserListResult struct {
	ListMeta
	DesktopUsers []map[string]any `json:"desktop_users"`
	Count        int              `json:"count"`
}

// -- handlers ------------------------------------------------------------------

// getDesktop returns the FULL desktop envelope of one server: the account
// flags, the desktop users the caller may see, and the desktop object (null
// when the server has no desktop, which is not an error).
func getDesktop(ctx context.Context, cl *client.Client, in DesktopInstanceInput) (ObjectResult, error) {
	return objectResult(cl.GetInstanceDesktop(ctx, in.ID))
}

// enableDesktop enables desktop access and converges on the asynchronous
// setup: state ready succeeds, state attention fails with the platform's
// notice (the desktop stays enabled; retry, or rotate the password when the
// notice says the credentials did not take). The one-time password of a new
// desktop user is returned exactly once here.
func enableDesktop(ctx context.Context, cl *client.Client, in DesktopEnableInput) (DesktopActionResult, error) {
	body := map[string]any{"mode": in.Mode, "user": in.User}
	if in.Username != "" {
		body["username"] = in.Username
	}
	if in.DisplayName != "" {
		body["display_name"] = in.DisplayName
	}
	if in.Admin {
		body["admin"] = true
	}
	if in.WindowsUsername != "" {
		body["windows_username"] = in.WindowsUsername
	}
	if in.WindowsPassword != "" {
		body["windows_password"] = in.WindowsPassword
	}
	if in.WindowsDomain != "" {
		body["windows_domain"] = in.WindowsDomain
	}
	env, err := cl.EnableInstanceDesktop(ctx, in.ID, body)
	if err != nil {
		return DesktopActionResult{}, err
	}
	password, _ := env["password"].(string)
	warning, _ := env["warning"].(string)
	desk, err := waitForDesktop(ctx, cl, in.ID, defaultDesktopTimeout)
	if err != nil {
		if password != "" {
			return DesktopActionResult{}, fmt.Errorf("%w (a one-time portal password was generated but is not returned with this error: rotate it with user.instance.desktop.password)", err)
		}
		return DesktopActionResult{}, err
	}
	return DesktopActionResult{Desktop: desk, Password: password, Warning: warning}, nil
}

// updateDesktopSettings applies the clipboard setting (synchronous).
func updateDesktopSettings(ctx context.Context, cl *client.Client, in DesktopSettingsInput) (OKResult, error) {
	if err := cl.UpdateInstanceDesktop(ctx, in.ID, map[string]any{"clipboard": in.Clipboard}); err != nil {
		return OKResult{}, err
	}
	return okResult("desktop settings updated"), nil
}

// disableDesktop disables desktop access: live sessions end, the desktop row
// is removed and the managed Windows account is queued for disable (an
// existing account is left as is). The desktop is gone from the GET
// immediately, which this confirms. Confirm-gated.
func disableDesktop(ctx context.Context, cl *client.Client, in DesktopDisableInput) (OKResult, error) {
	if err := cl.DisableInstanceDesktop(ctx, in.ID); err != nil {
		if client.IsNotFound(err) {
			return okResult("server has no desktop (already disabled)"), nil
		}
		return OKResult{}, err
	}
	if _, err := waitForDesktopGone(ctx, cl, in.ID, defaultDeleteTimeout); err != nil {
		return OKResult{}, err
	}
	return okResult("desktop access disabled"), nil
}

// retryDesktop queues another desktop setup (or confirms a password reset
// with reset:true while needs_reset) and converges like enable.
func retryDesktop(ctx context.Context, cl *client.Client, in DesktopRetryInput) (DesktopActionResult, error) {
	if err := cl.RetryInstanceDesktop(ctx, in.ID, in.Reset); err != nil {
		return DesktopActionResult{}, err
	}
	desk, err := waitForDesktop(ctx, cl, in.ID, defaultDesktopTimeout)
	if err != nil {
		return DesktopActionResult{}, err
	}
	return DesktopActionResult{Desktop: desk}, nil
}

// endDesktopSession ends the live desktop session (if any). Confirm-gated:
// whoever is connected loses their session immediately.
func endDesktopSession(ctx context.Context, cl *client.Client, in DesktopEndSessionInput) (OKResult, error) {
	if err := cl.EndInstanceDesktopSession(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("desktop session ended"), nil
}

// createDesktopPassword creates a new ONE-TIME portal password for the desktop
// user of this server: every sign-in of that user ends and the password must
// be changed at the next sign-in. The password is returned exactly once.
func createDesktopPassword(ctx context.Context, cl *client.Client, in DesktopInstanceInput) (DesktopPasswordResult, error) {
	env, err := cl.CreateInstanceDesktopPassword(ctx, in.ID)
	if err != nil {
		return DesktopPasswordResult{}, err
	}
	password, _ := env["password"].(string)
	if password == "" {
		return DesktopPasswordResult{}, errors.New("the platform accepted the request but returned no password; call user.instance.desktop.password again")
	}
	return DesktopPasswordResult{Password: password}, nil
}

// setDesktopUser gives the server to another desktop user (desktop access
// stays on) and converges when the Windows account must be re-prepared. A
// one-time password is returned only when user is "new"; assigning the same
// user changes nothing and returns none.
func setDesktopUser(ctx context.Context, cl *client.Client, in DesktopSetUserInput) (DesktopActionResult, error) {
	body := map[string]any{"user": in.User}
	if in.Username != "" {
		body["username"] = in.Username
	}
	if in.DisplayName != "" {
		body["display_name"] = in.DisplayName
	}
	env, err := cl.SetInstanceDesktopUser(ctx, in.ID, body)
	if err != nil {
		return DesktopActionResult{}, err
	}
	password, _ := env["password"].(string)
	warning, _ := env["warning"].(string)
	desk, err := waitForDesktop(ctx, cl, in.ID, defaultDesktopTimeout)
	if err != nil {
		if password != "" {
			return DesktopActionResult{}, fmt.Errorf("%w (a one-time portal password was generated but is not returned with this error: rotate it with user.instance.desktop.password)", err)
		}
		return DesktopActionResult{}, err
	}
	return DesktopActionResult{Desktop: desk, Password: password, Warning: warning}, nil
}

// listDesktops returns the account's desktops, oldest first, with the
// endpoint's filters.
func listDesktops(ctx context.Context, cl *client.Client, in ListDesktopsInput) (DesktopListResult, error) {
	items, err := cl.ListDesktops(ctx, client.DesktopListQuery{
		Search:        in.Search,
		State:         in.State,
		DesktopUserID: in.DesktopUserID,
		ProjectID:     in.ProjectID,
	})
	if err != nil {
		return DesktopListResult{}, err
	}
	return DesktopListResult{Desktops: items, Count: len(items)}, nil
}

// listDesktopUsers returns the account's desktop users the caller may see.
func listDesktopUsers(ctx context.Context, cl *client.Client, in ListDesktopUsersInput) (DesktopUserListResult, error) {
	items, err := cl.ListDesktopUsers(ctx, client.DesktopUserListQuery{
		Search: in.Search,
		Status: in.Status,
		Totp:   in.Totp,
	})
	if err != nil {
		return DesktopUserListResult{}, err
	}
	return DesktopUserListResult{DesktopUsers: items, Count: len(items)}, nil
}

// setDesktopUserStatus enables or disables one desktop user (synchronous).
// Disabling ends all sessions and sign-ins of that user.
func setDesktopUserStatus(ctx context.Context, cl *client.Client, in DesktopUserStatusInput) (OKResult, error) {
	if err := cl.SetDesktopUserStatus(ctx, in.ID, in.Enabled); err != nil {
		return OKResult{}, err
	}
	if in.Enabled {
		return okResult("desktop user enabled"), nil
	}
	return okResult("desktop user disabled (all sessions and sign-ins ended)"), nil
}

// deleteDesktopUser deletes one desktop user. Refused with 409 not_allowed
// while the user still opens any desktop; the message names the servers.
// Confirm-gated.
func deleteDesktopUser(ctx context.Context, cl *client.Client, in DeleteDesktopUserInput) (OKResult, error) {
	if err := cl.DeleteDesktopUser(ctx, in.ID); err != nil {
		return OKResult{}, err
	}
	return okResult("desktop user deleted"), nil
}

// createDesktopUserPassword creates a new ONE-TIME portal password for one
// desktop user: every sign-in of that user ends and the password must be
// changed at the next sign-in. The password is returned exactly once.
func createDesktopUserPassword(ctx context.Context, cl *client.Client, in DesktopUserIDInput) (DesktopPasswordResult, error) {
	env, err := cl.CreateDesktopUserPassword(ctx, in.ID)
	if err != nil {
		return DesktopPasswordResult{}, err
	}
	password, _ := env["password"].(string)
	if password == "" {
		return DesktopPasswordResult{}, errors.New("the platform accepted the request but returned no password; call user.desktop_user.password again")
	}
	return DesktopPasswordResult{Password: password}, nil
}

// -- async convergence ---------------------------------------------------------

// waitForDesktop polls the desktop GET until the setup settles: busy clears
// and state is ready (returns the desktop object) or attention (terminal
// error carrying the platform's notice and the needs_reset hint). A desktop
// that disappears mid-wait (disabled elsewhere) is an error. Transport blips
// are tolerated like every other waiter here (tolerance 3, shared poll seam).
func waitForDesktop(ctx context.Context, cl *client.Client, instanceID string, timeout time.Duration) (map[string]any, error) {
	var last map[string]any
	consecutive := 0
	err := waiter.WaitFor(ctx, waiter.Options{
		Interval: pollInterval(),
		Timeout:  timeout,
		Refresh: func() (string, bool, error) {
			env, err := cl.GetInstanceDesktop(ctx, instanceID)
			if err != nil {
				consecutive++
				if consecutive <= 3 {
					return "", false, nil
				}
				return "", false, err
			}
			consecutive = 0
			desk, _ := env["desktop"].(map[string]any)
			if desk == nil {
				return "gone", false, errors.New("the desktop was removed while its setup was being prepared")
			}
			last = desk
			state, _ := desk["state"].(string)
			if busy, _ := desk["busy"].(bool); busy {
				return state, false, nil
			}
			switch state {
			case "ready":
				return state, true, nil
			case "attention":
				msg := "the desktop needs attention"
				if notice, _ := desk["notice"].(string); notice != "" {
					msg += ": " + notice
				}
				if needsReset, _ := desk["needs_reset"].(bool); needsReset {
					msg += " (a password reset must be confirmed: call user.instance.desktop.retry with reset:true)"
				}
				return state, false, errors.New(msg)
			default:
				return state, false, nil
			}
		},
	})
	if err != nil {
		return nil, err
	}
	return last, nil
}

// waitForDesktopGone polls the desktop GET until the desktop is gone (null or
// 404), the disable convergence.
func waitForDesktopGone(ctx context.Context, cl *client.Client, instanceID string, timeout time.Duration) (bool, error) {
	var gone bool
	err := waiter.WaitFor(ctx, waiter.Options{
		Interval: pollInterval(),
		Timeout:  timeout,
		Refresh: func() (string, bool, error) {
			env, err := cl.GetInstanceDesktop(ctx, instanceID)
			if err != nil {
				if client.IsNotFound(err) {
					gone = true
					return "gone", true, nil
				}
				return "", false, err
			}
			if desk, _ := env["desktop"].(map[string]any); desk == nil {
				gone = true
				return "gone", true, nil
			}
			return "present", false, nil
		},
	})
	if err != nil {
		return false, err
	}
	return gone, nil
}

// -- registration --------------------------------------------------------------

func registerDesktopTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{
		Name: "user.instance.desktop.get",
		Description: "Get the Virtual Desktop (Beta) state of one server: the account flags (company_code, " +
			"available, can_manage), the desktop users the caller may see, and the desktop object - state " +
			"(preparing, ready, attention), reachable, notice, busy, mode, clipboard, needs_reset, the assigned " +
			"user and the live session. desktop is null when the server has no desktop (not an error). While the " +
			"desktop feature is off the platform answers 404 with no hint. No password is ever returned by a read.",
	}, getDesktop)

	Register(s, deps, Spec{
		Name: "user.instance.desktop.enable",
		Description: "Enable Virtual Desktop access (Beta) on a Windows server and wait until the setup is ready. " +
			"mode managed (the platform creates and manages the Windows account) or existing (give the credentials " +
			"of an existing Windows account; also the re-entry path on an already-enabled existing desktop, with " +
			"user keep). user new creates a desktop user (username required) and its ONE-TIME portal password is " +
			"returned exactly once in this result, never again by any read. Setup is asynchronous and waits for the " +
			"server to be running; state attention fails with the platform's notice. Refusals: 409 not_allowed " +
			"(already on), 422 not_available (not a Windows server / suspended), 422 invalid_request, 403 " +
			"not_allowed (the member may not manage the chosen user's servers).",
	}, enableDesktop)

	Register(s, deps, Spec{
		Name:        "user.instance.desktop.update",
		Description: "Update the Virtual Desktop (Beta) settings of one server: the clipboard direction (both, in, out or off). Synchronous.",
	}, updateDesktopSettings)

	Register(s, deps, Spec{
		Name: "user.instance.desktop.disable",
		Description: "Disable Virtual Desktop access (Beta) on one server: live sessions end, the desktop is removed " +
			"and the managed Windows account is queued for disable (an existing Windows account is left as is). " +
			"DESTRUCTIVE for anyone connected: requires \"confirm\": true.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.instance.desktop.disable: ends every live session on this desktop and removes desktop access (the managed Windows account is disabled by a sweep; an existing Windows account is left as is). Ask the user first. Send \"confirm\": true only when the user agreed.",
	}, disableDesktop)

	Register(s, deps, Spec{
		Name: "user.instance.desktop.retry",
		Description: "Queue another Virtual Desktop (Beta) setup on one server and wait until it settles. reset:true " +
			"confirms a password reset and only applies while the desktop needs_reset (attention reason " +
			"password_mismatch); otherwise it is ignored. Refusals: 409 not_allowed (server suspended), 503 " +
			"not_available (automatic setup unavailable for this server).",
	}, retryDesktop)

	Register(s, deps, Spec{
		Name: "user.instance.desktop.end_session",
		Description: "End the live Virtual Desktop (Beta) session on one server. DESTRUCTIVE for whoever is " +
			"connected (unsaved work in the session is lost): requires \"confirm\": true.",
		Destructive:    true,
		ConfirmRefusal: "refusing user.instance.desktop.end_session: disconnects whoever is currently connected to this desktop immediately. Ask the user first. Send \"confirm\": true only when the user agreed.",
	}, endDesktopSession)

	Register(s, deps, Spec{
		Name: "user.instance.desktop.password",
		Description: "Create a new ONE-TIME portal password for the desktop user of this server (Virtual Desktop, " +
			"Beta): every sign-in of that user ends and the password must be changed at the next sign-in. The " +
			"password is returned exactly once in this result and never by any read; 503 not_available when it did " +
			"not persist.",
	}, createDesktopPassword)

	Register(s, deps, Spec{
		Name: "user.instance.desktop.set_user",
		Description: "Give this server's Virtual Desktop (Beta) to another desktop user; desktop access stays on. " +
			"user new creates a desktop user (username required) and its ONE-TIME portal password is returned " +
			"exactly once; assigning the same user changes nothing and returns no password. Waits for the Windows " +
			"account re-preparation when one is queued.",
	}, setDesktopUser)

	Register(s, deps, Spec{
		Name: "user.desktop.list",
		Description: "List the account's Virtual Desktops (Beta), oldest first, with optional filters (search text, " +
			"state ready/preparing/attention/in_use, desktop_user_id, project_id or \"unassigned\"). Each row names " +
			"its server (instance_id) and the user who opens it.",
	}, listDesktops)

	Register(s, deps, Spec{
		Name: "user.desktop_user.list",
		Description: "List the account's Virtual Desktop users (Beta) the caller may see, with optional filters " +
			"(search text, status enabled/disabled, totp on/off). A user id pairs with the user argument of " +
			"user.instance.desktop.enable and set_user. Enrolling authenticator codes is a panel-only action.",
	}, listDesktopUsers)

	Register(s, deps, Spec{
		Name: "user.desktop_user.set_status",
		Description: "Enable or disable one Virtual Desktop user (Beta). Disabling ends all sessions and sign-ins " +
			"of that user (their desktops stay configured but cannot be opened until re-enabled). Synchronous. 403 " +
			"not_allowed when the acting member may not manage every server the user opens.",
	}, setDesktopUserStatus)

	Register(s, deps, Spec{
		Name: "user.desktop_user.delete",
		Description: "Delete one Virtual Desktop user (Beta). DESTRUCTIVE and irreversible: requires \"confirm\": " +
			"true. Refused with 409 not_allowed while the user still opens any desktop; the message names the " +
			"servers (reassign or disable those desktops first).",
		Destructive:    true,
		ConfirmRefusal: "refusing user.desktop_user.delete: deletes this desktop user permanently (refused with 409 while the user still opens any desktop). Ask the user first. Send \"confirm\": true only when the user agreed.",
	}, deleteDesktopUser)

	Register(s, deps, Spec{
		Name: "user.desktop_user.password",
		Description: "Create a new ONE-TIME portal password for one Virtual Desktop user (Beta): every sign-in of " +
			"that user ends and the password must be changed at the next sign-in. The password is returned exactly " +
			"once in this result and never by any read; 503 not_available when it did not persist.",
	}, createDesktopUserPassword)
}
