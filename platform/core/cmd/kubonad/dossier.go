package main

// I-03: `kubonad dossier --session <id>` fetches the signed frontier dossier
// from the running daemon. Read-only; no spend, no mutation.

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

func runDossier(args []string) int {
	fs := flag.NewFlagSet("dossier", flag.ContinueOnError)
	session := fs.String("session", "", "session id")
	api := fs.String("api", "http://127.0.0.1:8080", "daemon base URL")
	token := fs.String("token", os.Getenv("KUBONA_API_TOKEN"), "operator bearer token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*session) == "" {
		fmt.Fprintln(os.Stderr, "dossier: --session is required")
		return 2
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(*api, "/")+"/api/sessions/"+*session+"/frontier-dossier", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dossier:", err)
		return 1
	}
	if strings.TrimSpace(*token) != "" {
		req.Header.Set("Authorization", "Bearer "+*token)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dossier: daemon unavailable:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "dossier: daemon returned HTTP %d\n", resp.StatusCode)
		return 1
	}
	var body any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		fmt.Fprintln(os.Stderr, "dossier: invalid JSON:", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(body)
	return 0
}
