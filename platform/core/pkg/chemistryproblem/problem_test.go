package chemistryproblem

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validProblem() []byte {
	return []byte(`{
		"schema":"kubona.chemistry.problem/v1",
		"system":{
			"formula":"H2","charge":0,"spin":0,
			"geometry":{"format":"atom","data":"H 0 0 0; H 0 0 0.7414","units":"angstrom"}
		},
		"method":{
			"driver":"rhf","basis":"sto-3g",
			"active_space":{"ncas":2,"nelecas":2,"selection_method":"manual"}
		}
	}`)
}

func TestValidateValidAndSupported(t *testing.T) {
	p, err := Validate(validProblem())
	if err != nil {
		t.Fatalf("valid problem refused: %v", err)
	}
	if err := RequireSupported(p); err != nil {
		t.Fatalf("non-periodic problem should be supported: %v", err)
	}
	if p.Method.Driver != "rhf" || p.Method.Basis != "sto-3g" {
		t.Fatalf("normalization unexpected: %+v", p.Method)
	}
}

func TestValidateRejectsBadInputs(t *testing.T) {
	cases := map[string]string{
		"bad schema":        `{"schema":"wrong","system":{},"method":{}}`,
		"missing geometry":  `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0},"method":{"driver":"rhf","basis":"sto-3g"}}`,
		"bad basis":         `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0,"geometry":{"format":"atom","data":"H 0 0 0; H 0 0 1"}},"method":{"driver":"rhf","basis":"made-up"}}`,
		"bad driver":        `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0,"geometry":{"format":"atom","data":"H 0 0 0; H 0 0 1"}},"method":{"driver":"magic","basis":"sto-3g"}}`,
		"bad active space":  `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0,"geometry":{"format":"atom","data":"H 0 0 0; H 0 0 1"}},"method":{"driver":"rhf","basis":"sto-3g","active_space":{"ncas":1,"nelecas":3}}}`,
		"atom no semicolon": `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0,"geometry":{"format":"atom","data":"H 0 0 0"}},"method":{"driver":"rhf","basis":"sto-3g"}}`,
		"bad artifact":      `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0,"geometry":{"format":"atom","data":"H 0 0 0; H 0 0 1"}},"method":{"driver":"rhf","basis":"sto-3g"},"artifacts":[{"sha256":"abc","kind":"problem"}]}`,
	}
	for name, raw := range cases {
		if _, err := Validate([]byte(raw)); err == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}
}

func TestPeriodicStructurallyValidButUnsupported(t *testing.T) {
	raw := `{"schema":"kubona.chemistry.problem/v1","system":{"charge":0,"spin":0,"geometry":{"format":"atom","data":"Li 0 0 0; H 0 0 1.6"},"periodic":{"cell":[[4,0,0],[0,4,0],[0,0,4]],"pbc":[true,true,true]}},"method":{"driver":"rhf","basis":"sto-3g"}}`
	p, err := Validate([]byte(raw))
	if err != nil {
		t.Fatalf("structurally valid periodic problem should parse: %v", err)
	}
	if err := RequireSupported(p); err == nil || !strings.Contains(err.Error(), "unsupported_periodic") {
		t.Fatalf("expected unsupported_periodic refusal, got %v", err)
	}
}

func TestBasisAndDriverAllowlistsMatchSchemaContract(t *testing.T) {
	schemaPath := filepath.Join("..", "..", "..", "contracts", "chemistry-problem-v1.schema.json")
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var doc struct {
		Properties struct {
			Method struct {
				Properties struct {
					Driver struct {
						Enum []string `json:"enum"`
					} `json:"driver"`
					Basis struct {
						Enum []string `json:"enum"`
					} `json:"basis"`
				} `json:"properties"`
			} `json:"method"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	if len(doc.Properties.Method.Properties.Driver.Enum) != len(Drivers) {
		t.Fatalf("driver enum drift: schema=%v Go=%v", doc.Properties.Method.Properties.Driver.Enum, Drivers)
	}
	for _, v := range doc.Properties.Method.Properties.Driver.Enum {
		if !Drivers[v] {
			t.Fatalf("schema driver %q missing from Go allowlist", v)
		}
	}
	if len(doc.Properties.Method.Properties.Basis.Enum) != len(BasisAllow) {
		t.Fatalf("basis enum drift: schema=%v Go=%v", doc.Properties.Method.Properties.Basis.Enum, BasisAllow)
	}
	for _, v := range doc.Properties.Method.Properties.Basis.Enum {
		if !BasisAllow[v] {
			t.Fatalf("schema basis %q missing from Go allowlist", v)
		}
	}
}
