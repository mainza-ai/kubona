package api

// RO-Crate 1.2 + FAIR metadata/signposting helpers shared by manuscript
// exports, deposit bundles, session archives, and QEC exports (E-04).

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/prov"
)

const (
	ROCRateProfile1_2 = "https://w3id.org/ro/crate/1.2"
	ROCRateContext1_2 = "https://w3id.org/ro/crate/1.2/context"
	defaultLicenseURL = "https://creativecommons.org/licenses/by/4.0/"
)

func normalizeLicenseForROCRate(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return defaultLicenseURL
	}
	if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "urn:") {
		return v
	}
	switch strings.ToUpper(v) {
	case "CC-BY-4.0", "CC BY 4.0", "CCBY4.0":
		return "https://creativecommons.org/licenses/by/4.0/"
	case "CC-BY-SA-4.0":
		return "https://creativecommons.org/licenses/by-sa/4.0/"
	case "CC0-1.0", "CC0":
		return "https://creativecommons.org/publicdomain/zero/1.0/"
	case "MIT":
		return "https://opensource.org/licenses/MIT"
	case "APACHE-2.0":
		return "https://www.apache.org/licenses/LICENSE-2.0"
	default:
		return v
	}
}

func manuscriptLicense(ms *ledger.Manuscript) string {
	if ms != nil && strings.TrimSpace(ms.EvidenceJSON) != "" {
		ev := parseManuscriptEvidence(ms.EvidenceJSON)
		if scholarly, ok := ev["_scholarly"].(map[string]any); ok {
			if lic, _ := scholarly["license"].(string); strings.TrimSpace(lic) != "" {
				return normalizeLicenseForROCRate(lic)
			}
		}
		if lic, _ := ev["license"].(string); strings.TrimSpace(lic) != "" {
			return normalizeLicenseForROCRate(lic)
		}
	}
	return defaultLicenseURL
}

func rocrateAuthorGraph(bundle prov.Bundle) ([]map[string]any, []map[string]any) {
	refs := make([]map[string]any, 0)
	nodes := make([]map[string]any, 0)
	for _, c := range prov.Contributors(bundle) {
		if c.Type != "declared-author" {
			continue
		}
		refs = append(refs, map[string]any{"@id": c.ID})
		node := map[string]any{
			"@id": c.ID, "@type": "Person", "name": c.Name,
		}
		if strings.TrimSpace(c.Affiliation) != "" {
			node["affiliation"] = c.Affiliation
		}
		if strings.TrimSpace(c.ORCID) != "" {
			orcid := strings.TrimSpace(c.ORCID)
			if !strings.HasPrefix(orcid, "https://orcid.org/") && !strings.HasPrefix(orcid, "http://orcid.org/") {
				orcid = "https://orcid.org/" + orcid
			}
			node["identifier"] = orcid
			node["sameAs"] = orcid
		}
		nodes = append(nodes, node)
	}
	if len(refs) == 0 {
		refs = append(refs, map[string]any{"@id": "#author-operator"})
		nodes = append(nodes, map[string]any{"@id": "#author-operator", "@type": "Person", "name": "Kubona Operator"})
	}
	return refs, nodes
}

// enrichRootDataset adds the RO-Crate 1.2 required FAIR metadata to a root
// Dataset node.
func enrichRootDataset(root map[string]any, ms *ledger.Manuscript, bundle prov.Bundle) {
	if root == nil {
		return
	}
	root["license"] = manuscriptLicense(ms)
	if strings.TrimSpace(fmt.Sprint(root["identifier"])) == "" || root["identifier"] == nil {
		if ms != nil {
			root["identifier"] = ms.ID
		}
	}
	if ms != nil {
		root["cite-as"] = "urn:kubona:manuscript:" + ms.ID
	}
	refs, _ := rocrateAuthorGraph(bundle)
	root["author"] = refs
}

// setFAIRSignpostingHeaders emits Level-1 FAIR Signposting Link relations
// (cite-as, license, describedby, conformsTo) on manuscript/artifact routes.
func (s *Server) setFAIRSignpostingHeaders(w http.ResponseWriter, sessionID string, ms *ledger.Manuscript) {
	if w == nil || ms == nil {
		return
	}
	license := manuscriptLicense(ms)
	citeAs := "urn:kubona:manuscript:" + ms.ID
	w.Header().Add("Link", fmt.Sprintf("<%s>; rel=\"cite-as\"", citeAs))
	w.Header().Add("Link", fmt.Sprintf("<%s>; rel=\"license\"", license))
	w.Header().Add("Link", fmt.Sprintf("</api/sessions/%s/manuscripts/%s/export>; rel=\"describedby\"; type=\"application/json\"", sessionID, ms.ID))
	w.Header().Add("Link", fmt.Sprintf("<%s>; rel=\"conformsTo\"", ROCRateProfile1_2))
	w.Header().Set("X-Kubona-RO-Crate-Profile", ROCRateProfile1_2)
	w.Header().Set("X-Kubona-Cite-As", citeAs)
	w.Header().Set("X-Kubona-License", license)
}
