# Changelog

## Unreleased

- `user.static_ip.allocate`: the panel now refuses with HTTP 422 and a typed reason (`credit_limit_reached`, `insufficient_credit`, `allocation_refused`). The tool error says "credit limit reached, pay the open invoice or ask for a higher limit" or "not enough credit, top up", is sent once and tells the agent that repeating will not help; an older panel's 200 with `success:false` still returns the panel's message as an error. The vendored API manifest is synced.
- Tool errors for the typed API refusal `account_locked` (an account on hold after a gateway chargeback: HTTP 403 on any call, 422 on a billed create) now say "account on hold", tell the agent not to retry and to tell the user to open a support ticket. Other 403 and 422 answers are unchanged.
- The vendored API manifest is synced (new `account_lock_contract`; the admin-only `subuser_has_resources` refusal is on an excluded endpoint). No tool changes.
