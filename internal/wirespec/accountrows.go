package wirespec

// accountRows are the calls of access that subflux serves, and accountRowsLeftOut
// the others: nobody registers here without an invitation, and the two addresses
// a password manager asks for lead to pages there are none of yet. A call that
// access adds stops the start until it stands in one of them.
var (
	accountRows = []string{
		"auth.state", "auth.setup.password",
		"auth.login.password", "auth.login.code", "auth.login.second_passkey.begin", "auth.login.second_passkey.finish",
		"auth.login.recovery_code", "auth.login.set_password", "auth.login.set_passkey.begin", "auth.login.set_passkey.finish",
		"auth.login.passkey.begin", "auth.login.passkey.finish",
		"auth.pending.totp.begin", "auth.pending.totp.finish", "auth.pending.passkey.begin", "auth.pending.passkey.finish",
		"auth.logout", "auth.invite.password", "auth.invite.passkey.begin", "auth.invite.passkey.finish",
		"auth.oidc.start.signin", "auth.oidc.start.link", "auth.oidc.start.stepup", "auth.oidc.start.confirm", "auth.oidc.start.recover",
		"auth.oidc.start.invite", "auth.oidc.callback", "auth.oidc.pending", "auth.oidc.pending.create_account",
		"auth.oidc.pending.link_by_admin", "auth.oidc.link", "auth.oidc.link.delete",
		"auth.me", "auth.profile.set_display_name", "auth.rights",
		"auth.stepup.password", "auth.stepup.passkey.begin", "auth.stepup.passkey.finish", "auth.stepup.code",
		"auth.password.set", "auth.password.remove", "auth.totp.begin", "auth.totp.finish", "auth.totp.remove", "auth.recovery_code",
		"auth.passkeys", "auth.passkeys.begin", "auth.passkeys.finish", "auth.passkeys.rename", "auth.passkeys.remove", "auth.webauthn.signals",
		"auth.sessions", "auth.sessions.rename", "auth.sessions.delete", "auth.sessions.revoke_others", "auth.session.renew", "auth.session.present",
		"auth.browsers", "auth.browsers.delete", "auth.browsers.forget_others", "auth.activity",
		"auth.apikeys", "auth.apikeys.create", "auth.apikeys.self", "auth.apikeys.rename", "auth.apikeys.rights",
		"auth.apikeys.pause", "auth.apikeys.resume", "auth.apikeys.rotate", "auth.apikeys.delete",
		"auth.admin.apikeys", "auth.admin.apikeys.delete",
		"auth.users", "auth.users.create", "auth.users.update", "auth.users.set_owner", "auth.users.temporary_password",
		"auth.users.delete", "auth.users.oidc.delete", "auth.invites.create", "auth.invites.delete", "auth.tokens",
		"auth.sso.readiness", "auth.sso.apply", "auth.security_log",
	}
	accountRowsLeftOut = []string{
		"auth.register.password", "auth.register.passkey.begin", "auth.register.passkey.finish",
		"auth.well_known.change_password", "auth.well_known.passkey_endpoints",
	}
)
