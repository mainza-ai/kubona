package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
)

// kubonad agent-token <issue|verify|revoke|list> --store PATH ...
//
// Manages the server-side hashed opaque agent bearer store. The plaintext
// token is printed exactly once at issue; the store only ever holds SHA-256
// hashes. The Go API and Python MCP gateway reload the file on use.
func runAgentToken(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: kubonad agent-token <issue|verify|revoke|list> --store PATH ...")
		return 2
	}
	sub := args[0]
	fs := flag.NewFlagSet("agent-token "+sub, flag.ContinueOnError)
	storePath := fs.String("store", "", "token store path (required)")
	switch sub {
	case "issue":
		subject := fs.String("subject", "", "agent subject (required)")
		tenant := fs.String("tenant", "", "tenant id (required)")
		role := fs.String("role", "agent", "role")
		ttl := fs.Float64("ttl-seconds", 0, "token lifetime seconds (required, <= 86400)")
		var scopes []string
		fs.Func("scope", "scope (repeatable, explicit allowlist)", func(v string) error {
			scopes = append(scopes, v)
			return nil
		})
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *storePath == "" || *subject == "" || *tenant == "" || *ttl <= 0 || len(scopes) == 0 {
			fmt.Fprintln(os.Stderr, "issue requires --store --subject --tenant --ttl-seconds and at least one --scope")
			return 2
		}
		st, err := agents.NewOpaqueTokenStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		plain, rec, err := st.IssuePersisted(agents.IssueRequest{
			Subject: *subject, TenantID: *tenant, Role: *role,
			Scopes: scopes, TTL: time.Duration(*ttl * float64(time.Second)),
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"token": plain, "token_id": rec.ID, "expires_at": rec.ExpiresAt}); err != nil {
			return 1
		}
		return 0
	case "verify":
		token := fs.String("token", "", "plaintext token (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *storePath == "" || *token == "" {
			fmt.Fprintln(os.Stderr, "verify requires --store and --token")
			return 2
		}
		st, err := agents.NewOpaqueTokenStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		rec, err := st.Verify(*token)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		raw, _ := json.MarshalIndent(map[string]any{
			"token_id": rec.ID, "subject": rec.Subject, "tenant_id": rec.TenantID,
			"role": rec.Role, "scopes": rec.Scopes, "expires_at": rec.ExpiresAt,
		}, "", "  ")
		fmt.Println(string(raw))
		return 0
	case "revoke":
		id := fs.String("id", "", "token id (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *storePath == "" || *id == "" {
			fmt.Fprintln(os.Stderr, "revoke requires --store and --id")
			return 2
		}
		st, err := agents.NewOpaqueTokenStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		if err := st.RevokeByID(*id); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		fmt.Printf("agent-token: revoked %s\n", *id)
		return 0
	case "list":
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *storePath == "" {
			fmt.Fprintln(os.Stderr, "list requires --store")
			return 2
		}
		st, err := agents.NewOpaqueTokenStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		raw, _ := json.MarshalIndent(st.List(), "", "  ")
		fmt.Println(string(raw))
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown agent-token subcommand %q\n", sub)
		return 2
	}
}
