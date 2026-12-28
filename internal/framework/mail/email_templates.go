package mail

const activationTemplate = `
<!DOCTYPE html>
<html lang="en">
<body style="font-family: Arial, sans-serif; color: #333;">
	<h2>Hi, {{.FirstName}}!</h2>
	<p>Thanks for signing up. Click the button below to activate your account:</p>
	<p><a href="{{.Link}}" style="background:#2563eb;color:#fff;padding:10px 18px;text-decoration:none;border-radius:6px;">Activate Account</a></p>
	<p>Or copy and paste this link into your browser:<br>{{.Link}}</p>
	<p><small>This link expires in {{.ExpiresIn}}.</small></p>
</body>
</html>
`

const passwordResetTemplate = `
<!DOCTYPE html>
<html lang="en">
<body style="font-family: Arial, sans-serif; color: #333;">
	<h2>Hi, {{.FirstName}}!</h2>
	<p>We received a request to reset your password. Click below to create a new one:</p>
	<p><a href="{{.Link}}" style="background:#dc2626;color:#fff;padding:10px 18px;text-decoration:none;border-radius:6px;">Reset Password</a></p>
	<p>If you didn't request this change, you can ignore this email.</p>
	<p><small>This link expires in {{.ExpiresIn}}.</small></p>
</body>
</html>
`
