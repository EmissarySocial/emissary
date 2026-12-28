# Password Set Email

Tells a new User that the password they chose from their invitation is saved, and to tell the people who run the site if they did not choose it. It is the invitation's counterpart to [email-user-password-reset-confirmation](../email-user-password-reset-confirmation/README.md): `PostResetCode` (handler/signin.go) sends this one through `DomainEmail.SendPasswordSetConfirmation` (service/domainEmail.go) when the User had no password before, and the reset confirmation otherwise. A send failure is only logged, so it never blocks the password from being saved.

[email.hjson](email.hjson) declares the `user-password-set` emailId, the `User` model guard, and the to/subject templates; [body.html](body.html) is a Go html/template rendered by `ServerEmail.Send` (service/serverEmail.go). The data map provides `UserID`, `Username`, `Name`, and `Email`, plus `Domain_Owner`, `Domain_URL`, `Domain_Name`, and `Domain_Icon`.
