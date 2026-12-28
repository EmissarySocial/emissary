# User Invitation Email

Invites a User who has no password yet to choose one. `DomainEmail.SendInvitation` (service/domainEmail.go) is reached through `User.SendInvitationEmail` (service/user.go), which first mints a reset code that lasts 24 hours. Four paths send it: the `send-email` step with `email:"welcome"` (Admin > Users), the setup console's invitation to a Domain owner (handler/setup_users.go), the owner of a newly bootstrapped Domain (service/domain.go), and the Mastodon API's resend of the confirmation email (handler/mastodon/emails.go). The button links to `{{.Domain_URL}}/signin/reset-code?userId={{.UserID}}&code={{.ResetCode}}`, the same page a password reset uses, where the code is checked and cleared after use.

The body states the 24 hours as plain text, so a change to `model.PasswordResetDurationWelcome` must change this sentence too. The 1-hour reset email does the same with `model.PasswordResetDurationReset`.

[email.hjson](email.hjson) declares the `user-invitation` emailId, the `User` model guard, and the to/subject templates; [body.html](body.html) is a Go html/template rendered by `ServerEmail.Send` (service/serverEmail.go). The data map provides `UserID`, `Username`, `Name`, `Email`, `ResetCode`, `ExpireDate`, plus `Domain_Owner`, `Domain_URL`, `Domain_Name`, and `Domain_Icon`.
