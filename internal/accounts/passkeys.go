package accounts

import (
	"log/slog"
	"net/netip"
	"sync"

	"github.com/cplieger/access"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/subflux/internal/errtext"
)

// relyingParties is account's passkey getter: one relying party for each
// address, reused until the address changes.
type relyingParties struct {
	rp      *webauthn.RelyingParty
	logger  *slog.Logger
	address string
	mu      sync.Mutex
}

// relyingID is the name passkeys belong to under address: its host. Empty is an
// address passkeys do not work at.
func relyingID(address string) string {
	o, err := access.ParseOrigin(address)
	if err != nil {
		return ""
	}
	if _, err := netip.ParseAddr(o.Host()); err == nil || webauthn.ValidateRPID(o.Host()) != nil {
		return ""
	}
	return o.Host()
}

// get is the relying party of v's address, nil while passkeys are off.
func (p *relyingParties) get(v *Values) *webauthn.RelyingParty {
	id := relyingID(v.Reach.Address)
	if id == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.address == v.Reach.Address {
		return p.rp
	}
	rp, err := webauthn.New(webauthn.RPConfig{ID: id, DisplayName: appName, Origins: []string{v.Reach.Address}})
	if err != nil {
		p.logger.Error("auth.passkeys.off", "detail", "passkeys are off: their address is refused", "setting", "reach.address", "error", errtext.Line(accessError(err)), "", errtext.Detail(accessError(err)))
	}
	p.rp, p.address = rp, v.Reach.Address
	return rp
}
