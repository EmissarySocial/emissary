# admin-users — Notes for AI Agents

See [README.md](README.md) for what this template does. Template rules that span folders are in [../AGENTS.md](../AGENTS.md).

## The Reset Password button answers into its own output element

The `send-welcome` action's `send-email` step writes "Email sent." or a red failure message into its response, in the markup of `inline-success` and `inline-error` but without their retarget. The button's form targets the `.send-email-result` output element inside itself with `hx-target="find .send-email-result"`. Do not point it at `#htmx-response-message`, through `inline-success`, `inline-error`, or the form's target. The edit modal's own form carries a `#htmx-response-message` span after this one, and htmx retargets to the first match, so the message would land beside Save at the bottom of the modal (BUG-004215).

A failed send halts the action without an error. A returned error answers 500, which htmx discards, so the admin would see nothing at all.
