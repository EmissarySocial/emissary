# Password Reset Email

Carries a single-use password reset link to a User. `DomainEmail.SendPasswordReset` (service/domainEmail.go) is reached through `User.SendPasswordResetEmail` (service/user.go), which first generates a fresh reset code; triggers are the forgot-password form (handler/signin.go), the `send-email` build step with `email:"password-reset"` (build/step_SendEmail.go), and steranko's password-reset hook (service/sterankoUser.go). A new User's first link goes out in [email-user-invitation](../email-user-invitation/README.md) instead. The forgot-password form mails every User that holds the address it is given, so the subject and body name the account by `Username` (BUG-006140). The button links to `{{.Domain_URL}}/signin/reset-code?userId={{.UserID}}&code={{.ResetCode}}`, where the code is validated and cleared after use.

The body states the 1 hour as plain text, so a change to `model.PasswordResetDurationReset` must change this sentence too.

[email.hjson](email.hjson) declares the `user-password-reset` emailId, the `User` model guard, and the to/subject templates; [body.html](body.html) is a Go html/template rendered by `ServerEmail.Send` (service/serverEmail.go). The data map provides `UserID`, `Username`, `Name`, `Email`, `ResetCode`, `ExpireDate`, plus `Domain_Owner`, `Domain_URL`, `Domain_Name`, and `Domain_Icon`.
