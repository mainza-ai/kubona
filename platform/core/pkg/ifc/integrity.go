package ifc

// C-06: integrity labels for tool outputs. Confidentiality (ReaderSet) and
// integrity are different lattices: a public paper can still be untrusted
// input. TrustedInternal covers ledger/DB reads and the platform's own mission
// operations; ExternalUntrusted covers literature/web fetches, raw bridge
// stdout and any user-pasted external text.

type Integrity int

const (
	TrustedInternal Integrity = iota
	ExternalUntrusted
)

func (i Integrity) String() string {
	if i == ExternalUntrusted {
		return "external_untrusted"
	}
	return "trusted_internal"
}

// Join is the least upper bound: once a turn consumed external text it stays
// external for the rest of the turn.
func (i Integrity) Join(other Integrity) Integrity {
	if other > i {
		return other
	}
	return i
}

// IsExternal reports whether effectful tools need an explicit opt-in.
func (i Integrity) IsExternal() bool { return i >= ExternalUntrusted }
