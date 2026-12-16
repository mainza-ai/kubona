package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/agents"
)

// kubonad agent-principal <create|list|get|suspend|resume|revoke> --store PATH ...
//
// Manages owner-bound agent principals: durable identities that link opaque
// kbt_ tokens to live status, scopes, per-minute rate, and UTC-day call
// budget. Tokens never embed authority; the daemon resolves this table live.
func runAgentPrincipal(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: kubonad agent-principal <create|list|get|suspend|resume|revoke> --store PATH ...")
		return 2
	}
	sub := args[0]
	fs := flag.NewFlagSet("agent-principal "+sub, flag.ContinueOnError)
	storePath := fs.String("store", "", "principal store path (required)")
	var scopes []string
	switch sub {
	case "create":
		id := fs.String("id", "", "explicit principal id (optional)")
		name := fs.String("name", "", "principal display/agent name (required)")
		owner := fs.String("owner", "", "owning human/operator id (required)")
		tenant := fs.String("tenant", "", "tenant id (required)")
		role := fs.String("role", "agent", "role")
		rate := fs.Float64("rate-per-minute", 0, "request rate per minute (default 60)")
		burst := fs.Int("burst", 0, "rate token-burst ceiling (default 20)")
		daily := fs.Int("daily-budget-calls", 0, "UTC-day call budget (default 10000)")
		fs.Func("scope", "scope (repeatable, explicit allowlist)", func(v string) error {
			scopes = append(scopes, v)
			return nil
		})
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*storePath) == "" || strings.TrimSpace(*name) == "" ||
			strings.TrimSpace(*owner) == "" || strings.TrimSpace(*tenant) == "" || len(scopes) == 0 {
			fmt.Fprintln(os.Stderr, "create requires --store --name --owner --tenant and at least one --scope")
			return 2
		}
		st, err := agents.NewPrincipalStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		p, err := st.Create(agents.PrincipalCreateRequest{
			ID: *id, Name: *name, Owner: *owner, TenantID: *tenant, Role: *role,
			Scopes: scopes, RatePerMinute: *rate, Burst: *burst, DailyBudgetCalls: *daily,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		return printAgentPrincipalJSON(map[string]any{"ok": true, "principal": p})
	case "list":
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*storePath) == "" {
			fmt.Fprintln(os.Stderr, "list requires --store")
			return 2
		}
		st, err := agents.NewPrincipalStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		rows, err := st.List()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		return printAgentPrincipalJSON(rows)
	case "get", "suspend", "resume", "revoke":
		id := fs.String("id", "", "principal id (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*storePath) == "" || strings.TrimSpace(*id) == "" {
			fmt.Fprintf(os.Stderr, "%s requires --store and --id\n", sub)
			return 2
		}
		st, err := agents.NewPrincipalStore(*storePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		switch sub {
		case "get":
			p, err := st.Get(*id)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				return 1
			}
			return printAgentPrincipalJSON(map[string]any{"ok": true, "principal": p})
		case "suspend":
			err = st.Suspend(*id)
		case "resume":
			err = st.Resume(*id)
		case "revoke":
			err = st.Revoke(*id)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		p, err := st.Get(*id)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		return printAgentPrincipalJSON(map[string]any{"ok": true, "status": p.Status, "principal": p})
	default:
		fmt.Fprintf(os.Stderr, "unknown agent-principal subcommand %q\n", sub)
		return 2
	}
}

func printAgentPrincipalJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

func defaultPrincipalStorePath(tokenStorePath string) string {
	if p := strings.TrimSpace(os.Getenv("KUBONA_AGENT_PRINCIPALS_PATH")); p != "" {
		return p
	}
	if strings.TrimSpace(tokenStorePath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(tokenStorePath), "agent_principals.json")
}
