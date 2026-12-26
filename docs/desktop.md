# Virtual Desktop tools (Beta)

All tools use the calling user's API token and the `instances` scope family (reads `instances:read`, every other verb `instances:write`). Every desktop endpoint sits behind the desktop feature switch: with the feature off (and a valid token) each one answers `404 not_found` with no existence hint. Generated portal passwords are returned exactly once, in the tool result, and never by any read; treat them as secrets.

## Per server

| Tool | Operation |
| --- | --- |
| `user.instance.desktop.get` | Read the full desktop envelope of one server: the account flags (`company_code`, `available`, `can_manage`), the desktop users the caller may see, and the `desktop` object (null when the server has no desktop, which is not an error) |
| `user.instance.desktop.enable` | Enable desktop access and wait until the setup settles (state `ready`; `attention` fails with the platform's notice) |
| `user.instance.desktop.update` | Update the clipboard direction (`both`, `in`, `out`, `off`); synchronous |
| `user.instance.desktop.disable` | Disable desktop access: live sessions end and the desktop is removed; requires `confirm:true` |
| `user.instance.desktop.retry` | Queue another setup (`reset:true` confirms a password reset while `needs_reset`) and wait until it settles |
| `user.instance.desktop.end_session` | End the live session; requires `confirm:true` |
| `user.instance.desktop.password` | New ONE-TIME portal password for the desktop user of this server (all of that user's sign-ins end) |
| `user.instance.desktop.set_user` | Give the server to another desktop user; `user:"new"` returns a ONE-TIME password, the same user returns none |

Enable takes `mode` (`managed` or `existing`), `user` (`new` or a desktop user UUID; `keep` only re-enters existing Windows credentials on an already-enabled existing desktop) and the optional `username`, `display_name`, `admin`, `windows_username`, `windows_password`, `windows_domain` fields.

Setup is asynchronous: the platform writes the desktop row, queues the preparation and waits for the server to be running with no live task. Poll `user.instance.desktop.get` (or let enable/retry/set_user converge): `desktop.state` is `preparing`, `ready` or `attention`, `desktop.busy` is true while a command is in flight, `desktop.notice` is the plain sentence when something needs doing, and `desktop.needs_reset` says a password reset must be confirmed with `retry` `reset:true`.

Typed refusals: `403/409 not_allowed` (the member may not manage the user's servers, desktop access is already on, the user still opens servers, retry while suspended), `404 not_found` (feature off, server bind, no desktop, missing or foreign desktop user), `422 invalid_request` (with `errors.<field>`), `422 not_available` (the server cannot have desktop access), `422 weak_password`, `503 not_available` (setup or password unavailable).

## Per account

| Tool | Operation |
| --- | --- |
| `user.desktop.list` | List the account's desktops, oldest first; filters `search`, `state` (`ready`, `preparing`, `attention`, `in_use`), `desktop_user_id`, `project_id` (UUID or `unassigned`) |
| `user.desktop_user.list` | List the desktop users the caller may see; filters `search`, `status` (`enabled`, `disabled`), `totp` (`on`, `off`) |
| `user.desktop_user.set_status` | Enable or disable one desktop user; disabling ends all of that user's sessions and sign-ins |
| `user.desktop_user.delete` | Delete one desktop user; requires `confirm:true`; refused `409 not_allowed` while the user still opens any desktop (the message names the servers) |
| `user.desktop_user.password` | New ONE-TIME portal password for one desktop user (all of that user's sign-ins end) |

Both lists take the shared optional `limit`, walk every page and report `truncated:true` when more rows exist. Enrolling authenticator codes (TOTP) is a panel-only action.

## Server create

`user.instance.create` accepts two new optional fields:

- `security_group_ids`: at most 10 UUIDs of the account's security groups, attached before the server is deployed or booted. A group that does not exist, is global, or belongs to another account is refused with `422 security_group_not_attachable`; more than 10 with `422 max_security_groups_exceeded`. Nothing is created in either case.
- `desktop` (Beta): the same inputs as enable (`user:"keep"` is refused at create). It requires `image_id` (a Windows image): while the feature is off or the image is not Windows the create is refused with `422 not_available`, and invalid desktop input with `422 invalid_request` naming `errors.desktop.*`. On success the result carries the create-time `desktop` object (`state`, and `password` only when a new desktop user was created - shown once) next to the deployed `instance`. The desktop setup stays asynchronous (poll `user.instance.desktop.get`), and a desktop setup failure never fails or rolls back the server create.

```json
{
  "location_id": "LOC_UUID",
  "plan_id": "PLAN_UUID",
  "image_id": "WINDOWS_IMAGE_UUID",
  "security_group_ids": ["SG_UUID"],
  "desktop": {"mode": "managed", "user": "new", "username": "anna", "display_name": "Anna"}
}
```
