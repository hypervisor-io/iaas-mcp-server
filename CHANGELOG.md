# Changelog

## Unreleased

- Tool errors for the typed API refusal `account_locked` (an account on hold after a gateway chargeback: HTTP 403 on any call, 422 on a billed create) now say "account on hold", tell the agent not to retry and to tell the user to open a support ticket. Other 403 and 422 answers are unchanged.
- The vendored API manifest is synced (new `account_lock_contract`; the admin-only `subuser_has_resources` refusal is on an excluded endpoint). No tool changes.
