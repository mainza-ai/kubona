package research

import (
	"encoding/hex"
	"errors"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// SiloClaim is a tenant-scoped claim commitment. Raw text is optional and
// never returned across silos.
type SiloClaim struct {
	Tenant  string `json:"tenant"`
	ClaimID string `json:"claim_id"`
	Hash    string `json:"hash"`
	Text    string `json:"text,omitempty"`
}

// Grant authorises one tenant to check claims from another for a scope.
type Grant struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Scope string `json:"scope"`
}

// FederatedIndex holds claims and explicit cross-tenant grants.
type FederatedIndex struct {
	claims []SiloClaim
	grants map[string]bool
}

// NewFederatedIndex creates an empty index.
func NewFederatedIndex() *FederatedIndex {
	return &FederatedIndex{grants: map[string]bool{}}
}

// AddClaim stores a claim and derives its hash if absent.
func (f *FederatedIndex) AddClaim(c SiloClaim) (SiloClaim, error) {
	if c.Tenant == "" || c.ClaimID == "" {
		return SiloClaim{}, errors.New("federated: tenant and claim_id are required")
	}
	if c.Hash == "" {
		h := kcrypto.HashSHA256([]byte(c.Tenant + "\x00" + c.ClaimID + "\x00" + c.Text))
		c.Hash = hex.EncodeToString(h[:])
	}
	f.claims = append(f.claims, c)
	return c, nil
}

// Grant authorises from -> to for a scope. Empty scope is refused.
func (f *FederatedIndex) Grant(g Grant) error {
	if g.From == "" || g.To == "" || g.Scope == "" {
		return errors.New("federated: grant requires from, to, and scope")
	}
	if g.From == g.To {
		return errors.New("federated: self-grant is not a cross-silo grant")
	}
	f.grants[g.From+"\x00"+g.To+"\x00"+g.Scope] = true
	return nil
}

// Check returns matching claim hashes visible to requester under a scope. A
// requester never sees a silo without an explicit grant; only hashes and IDs
// cross the boundary.
func (f *FederatedIndex) Check(requester, scope, hash string) ([]SiloClaim, error) {
	if requester == "" || scope == "" || hash == "" {
		return nil, errors.New("federated: requester, scope, and hash are required")
	}
	var out []SiloClaim
	for _, c := range f.claims {
		visible := c.Tenant == requester || f.grants[c.Tenant+"\x00"+requester+"\x00"+scope]
		if !visible || c.Hash != hash {
			continue
		}
		out = append(out, SiloClaim{Tenant: c.Tenant, ClaimID: c.ClaimID, Hash: c.Hash})
	}
	return out, nil
}
