package accountdb

import (
	"context"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/bolttable"
)

// A user's TOTP record, recovery code and temporary password are each one
// row keyed by the user's ID, which users' cascade deletes with the user
// (rule 24). The stored SSO mode is table 0x31's one row (rule 26), the
// session policy table 0x32's (rule 27).

func totpOf(userID int64, r *totpRow) access.TOTP {
	return access.TOTP{CreatedAt: r.CreatedAt, Sealed: r.Sealed, UserID: userID, LastStep: r.LastStep}
}

func (r authReader) totp(userID int64) (access.TOTP, bool, error) {
	row, ok, err := r.a.totp.get(r.r, userID)
	if err != nil || !ok {
		return access.TOTP{}, false, err
	}
	return totpOf(userID, &row), true, nil
}

// totps reads at most limit records whose UserID is above afterUserID, in
// ascending UserID. The scan starts at ID 1 for a negative cursor, whose key
// would sort above every ID's, and stops at maxID, past which no ID exists.
func (r authReader) totps(afterUserID int64, limit int) ([]access.TOTP, error) {
	if limit < 1 {
		return nil, errListLimit
	}
	out := []access.TOTP{}
	if afterUserID >= maxID {
		return out, nil
	}
	from := max(afterUserID, 0) + 1
	err := r.a.totp.scan(r.r, bolttable.Range{From: idKeys.AppendKey(nil, from)}, func(id int64, row *totpRow) (bool, error) {
		out = append(out, totpOf(id, row))
		return len(out) < limit, nil
	})
	return out, err
}

func (r authReader) recoveryCode(userID int64) (access.RecoveryCode, bool, error) {
	row, ok, err := r.a.recoveryCodes.get(r.r, userID)
	if err != nil || !ok {
		return access.RecoveryCode{}, false, err
	}
	return access.RecoveryCode{CreatedAt: row.CreatedAt, Hash: access.NewHash(row.Hash), UserID: userID}, true, nil
}

func (r authReader) temporaryPassword(userID int64) (access.TemporaryPassword, bool, error) {
	row, ok, err := r.a.temporary.get(r.r, userID)
	if err != nil || !ok {
		return access.TemporaryPassword{}, false, err
	}
	return access.TemporaryPassword{
		CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, Hash: access.NewHash(row.Hash), UserID: userID,
		Dormant: row.Dormant,
	}, true, nil
}

// ssoMode answers account.SSOAlongside and set false while no mode is stored.
func (r authReader) ssoMode() (account.SSOMode, bool, error) {
	row, ok, err := r.a.ssoMode.get(r.r, constKey{})
	if err != nil || !ok {
		return account.SSOAlongside, false, err
	}
	return account.SSOMode(row.Mode), true, nil
}

// sessionPolicy answers the zero policy and set false while none is stored.
func (r authReader) sessionPolicy() (account.SessionPolicy, bool, error) {
	row, ok, err := r.a.sessionPolicy.get(r.r, constKey{})
	if err != nil || !ok {
		return account.SessionPolicy{}, false, err
	}
	return account.SessionPolicy{
		Timeouts:            access.SessionTimeouts{Idle: time.Duration(row.Idle), Absolute: time.Duration(row.Absolute)},
		RequireSecondFactor: row.RequireSecondFactor,
	}, true, nil
}

// putUserRow writes row under userID in t, refusing a record that names no
// user or a user that is not stored.
func putUserRow[V any](x *accountTx, t authTable[int64, V], userID int64, row *V) error {
	if userID < 1 {
		return errNoUser
	}
	if _, ok, err := x.s.a.users.get(x.tx.Read(), userID); err != nil || !ok {
		if err != nil {
			return err
		}
		return errNoUser
	}
	return t.put(x.tx, userID, row)
}

func deleteUserRow[V any](x *accountTx, t authTable[int64, V], userID int64) error {
	_, err := t.delete(x.tx, userID)
	return err
}

func (x *accountTx) TOTPByUserID(_ context.Context, userID int64) (access.TOTP, bool, error) {
	return x.read().totp(userID)
}

// SetTOTP writes rec over any record rec.UserID holds.
func (x *accountTx) SetTOTP(_ context.Context, rec access.TOTP) error {
	return putUserRow(x, x.s.a.totp, rec.UserID, &totpRow{CreatedAt: rec.CreatedAt, Sealed: rec.Sealed, LastStep: rec.LastStep})
}

func (x *accountTx) DeleteTOTP(_ context.Context, userID int64) error {
	return deleteUserRow(x, x.s.a.totp, userID)
}

func (x *accountTx) ListTOTP(_ context.Context, afterUserID int64, limit int) ([]access.TOTP, error) {
	return x.read().totps(afterUserID, limit)
}

func (x *accountTx) RecoveryCodeByUserID(_ context.Context, userID int64) (access.RecoveryCode, bool, error) {
	return x.read().recoveryCode(userID)
}

// SetRecoveryCode writes rec over any code rec.UserID holds.
func (x *accountTx) SetRecoveryCode(_ context.Context, rec access.RecoveryCode) error {
	if rec.Hash.IsZero() {
		return errNoHash
	}
	return putUserRow(x, x.s.a.recoveryCodes, rec.UserID, &recoveryCodeRow{CreatedAt: rec.CreatedAt, Hash: rec.Hash.Reveal()})
}

func (x *accountTx) DeleteRecoveryCode(_ context.Context, userID int64) error {
	return deleteUserRow(x, x.s.a.recoveryCodes, userID)
}

func (x *accountTx) TemporaryPasswordByUserID(_ context.Context, userID int64) (access.TemporaryPassword, bool, error) {
	return x.read().temporaryPassword(userID)
}

// SetTemporaryPassword writes rec over any record rec.UserID holds.
func (x *accountTx) SetTemporaryPassword(_ context.Context, rec access.TemporaryPassword) error {
	if rec.Hash.IsZero() {
		return errNoHash
	}
	return putUserRow(x, x.s.a.temporary, rec.UserID, &temporaryPasswordRow{
		CreatedAt: rec.CreatedAt, ExpiresAt: rec.ExpiresAt, Hash: rec.Hash.Reveal(), Dormant: rec.Dormant,
	})
}

func (x *accountTx) DeleteTemporaryPassword(_ context.Context, userID int64) error {
	return deleteUserRow(x, x.s.a.temporary, userID)
}

func (x *accountTx) SSOMode(context.Context) (account.SSOMode, bool, error) {
	return x.read().ssoMode()
}

// SetSSOMode stores mode; a mode outside account's three fails the row's
// check.
func (x *accountTx) SetSSOMode(_ context.Context, mode account.SSOMode) error {
	return x.s.a.ssoMode.put(x.tx, constKey{}, &ssoModeRow{Mode: ssoModeByte(mode)})
}

func (x *accountTx) SessionPolicy(context.Context) (account.SessionPolicy, bool, error) {
	return x.read().sessionPolicy()
}

func (x *accountTx) SetSessionPolicy(_ context.Context, p account.SessionPolicy) error {
	row := sessionPolicyRow{Idle: int64(p.Timeouts.Idle), Absolute: int64(p.Timeouts.Absolute), RequireSecondFactor: p.RequireSecondFactor}
	return x.s.a.sessionPolicy.put(x.tx, constKey{}, &row)
}

// TOTPByUserID reads userID's TOTP record in its own View.
func (a *AccountStore) TOTPByUserID(ctx context.Context, userID int64) (access.TOTP, bool, error) {
	return viewFound(ctx, a, func(r authReader) (access.TOTP, bool, error) { return r.totp(userID) })
}

// SetTOTP writes rec over any record rec.UserID holds.
func (a *AccountStore) SetTOTP(ctx context.Context, rec access.TOTP) error {
	return a.single(ctx, "set totp", func(x *accountTx) error { return x.SetTOTP(ctx, rec) })
}

// DeleteTOTP deletes userID's TOTP record, if any.
func (a *AccountStore) DeleteTOTP(ctx context.Context, userID int64) error {
	return a.single(ctx, "delete totp", func(x *accountTx) error { return x.DeleteTOTP(ctx, userID) })
}

// ListTOTP reads at most limit records above afterUserID, in ascending UserID.
func (a *AccountStore) ListTOTP(ctx context.Context, afterUserID int64, limit int) ([]access.TOTP, error) {
	return viewList(ctx, a, func(r authReader) ([]access.TOTP, error) { return r.totps(afterUserID, limit) })
}

// RecoveryCodeByUserID reads userID's recovery code in its own View.
func (a *AccountStore) RecoveryCodeByUserID(ctx context.Context, userID int64) (access.RecoveryCode, bool, error) {
	return viewFound(ctx, a, func(r authReader) (access.RecoveryCode, bool, error) { return r.recoveryCode(userID) })
}

// SetRecoveryCode writes rec over any code rec.UserID holds.
func (a *AccountStore) SetRecoveryCode(ctx context.Context, rec access.RecoveryCode) error {
	return a.single(ctx, "set recovery code", func(x *accountTx) error { return x.SetRecoveryCode(ctx, rec) })
}

// DeleteRecoveryCode deletes userID's recovery code, if any.
func (a *AccountStore) DeleteRecoveryCode(ctx context.Context, userID int64) error {
	return a.single(ctx, "delete recovery code", func(x *accountTx) error { return x.DeleteRecoveryCode(ctx, userID) })
}

// TemporaryPasswordByUserID reads userID's temporary password in its own View.
func (a *AccountStore) TemporaryPasswordByUserID(ctx context.Context, userID int64) (access.TemporaryPassword, bool, error) {
	return viewFound(ctx, a, func(r authReader) (access.TemporaryPassword, bool, error) { return r.temporaryPassword(userID) })
}

// SetTemporaryPassword writes rec over any record rec.UserID holds.
func (a *AccountStore) SetTemporaryPassword(ctx context.Context, rec access.TemporaryPassword) error {
	return a.single(ctx, "set temporary password", func(x *accountTx) error { return x.SetTemporaryPassword(ctx, rec) })
}

// DeleteTemporaryPassword deletes userID's temporary password, if any.
func (a *AccountStore) DeleteTemporaryPassword(ctx context.Context, userID int64) error {
	return a.single(ctx, "delete temporary password", func(x *accountTx) error { return x.DeleteTemporaryPassword(ctx, userID) })
}

// SSOMode reads the stored SSO mode in its own View.
func (a *AccountStore) SSOMode(ctx context.Context) (account.SSOMode, bool, error) {
	return viewFound(ctx, a, authReader.ssoMode)
}

// SetSSOMode stores mode.
func (a *AccountStore) SetSSOMode(ctx context.Context, mode account.SSOMode) error {
	return a.single(ctx, "set sso mode", func(x *accountTx) error { return x.SetSSOMode(ctx, mode) })
}

// SessionPolicy reads the stored session policy in its own View.
func (a *AccountStore) SessionPolicy(ctx context.Context) (account.SessionPolicy, bool, error) {
	return viewFound(ctx, a, authReader.sessionPolicy)
}

// SetSessionPolicy writes p in its own batched write; a zero p still reads back set.
func (a *AccountStore) SetSessionPolicy(ctx context.Context, p account.SessionPolicy) error {
	return a.single(ctx, "set session policy", func(x *accountTx) error { return x.SetSessionPolicy(ctx, p) })
}
