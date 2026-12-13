package ledger

// vaultLeasesSchema is the durable credential-lease registry (A-01).
//
// Before it, live leases existed only in the API process's memory: list read
// the lease_issued/lease_revoked ledger events while revoke read the memory
// map, so after a restart list reported a lease valid and revoke answered
// 404. The table is the single source of truth for issue/validate/revoke;
// row-level tenant binding closes cross-tenant revocation. Secret material is
// never stored here (ConsumeLease refuses until the OpenBao broker lands).
const vaultLeasesSchema = `
	CREATE TABLE IF NOT EXISTS vault_leases (
		lease_id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		scope TEXT NOT NULL DEFAULT '',
		expires_at DATETIME NOT NULL,
		revoked_at DATETIME,
		consumed_at DATETIME,
		created_at DATETIME NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_vault_leases_tenant ON vault_leases(tenant_id, created_at DESC);
`
