# admin-users — Notes for AI Agents

See [README.md](README.md) for what this template does. Template rules that span folders are in [../AGENTS.md](../AGENTS.md).

## The Reset Password button answers beside Save

The `send-welcome` action's `send-email` step writes "Email sent." or a red failure message and retargets it to `#htmx-response-message`, as `inline-success` and `inline-error` do. htmx picks the first element with that ID on the page, which in the edit modal is the edit form's span beside Save. Do not add a `#htmx-response-message` to the modal's header beside the button: it would come first, and the edit form's validation errors would land there too (BUG-004215).

A failed send halts the action without an error. A returned error answers 500, which htmx discards, so the admin would see nothing at all.
