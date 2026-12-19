// Package chemistryproblem validates the canonical Kubona chemistry problem v1
// contract (platform/contracts/chemistry-problem-v1.schema.json) at the Go API
// boundary. It is deliberately dependency-free and mirrors the bounded schemas
// enforced by kubona.chemistry.problem in the Python bridge.
package chemistryproblem

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

const SchemaVersion = "kubona.chemistry.problem/v1"

var (
	shaRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	formulaRe  = regexp.MustCompile(`^[A-Za-z0-9_+\-().]{1,64}$`)
	BasisAllow = map[string]bool{
		"sto-3g": true, "3-21g": true, "6-31g": true, "6-31g*": true,
		"6-31+g*": true, "cc-pvdz": true, "cc-pvtz": true, "def2-svp": true,
		"plane-wave": true,
	}
	Drivers = map[string]bool{
		"rhf": true, "rohf": true, "uhf": true, "dft": true, "mp2": true,
		"ccsd": true, "ccsd(t)": true, "casci": true, "casscf": true, "fci": true,
		"vqe": true, "sqd": true, "qpe": true, "qse": true,
	}
)

// ValidationError carries a stable refusal code for API/result clients.
type ValidationError struct {
	Code    string
	Message string
	Field   string
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.Message, e.Field)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

type Geometry struct {
	Format               string   `json:"format"`
	Data                 string   `json:"data"`
	Units                string   `json:"units,omitempty"`
	BondDistanceAngstrom *float64 `json:"bond_distance_angstrom,omitempty"`
}

type Periodic struct {
	Cell    [][]float64     `json:"cell,omitempty"`
	PBC     []bool          `json:"pbc,omitempty"`
	KPoints json.RawMessage `json:"kpoints,omitempty"`
}

type System struct {
	Formula  *string   `json:"formula,omitempty"`
	Charge   *int      `json:"charge"`
	Spin     *int      `json:"spin"`
	Geometry *Geometry `json:"geometry"`
	Periodic *Periodic `json:"periodic,omitempty"`
}

type ActiveSpace struct {
	NCAS            *int                   `json:"ncas"`
	NELECAS         *int                   `json:"nelecas"`
	SelectionMethod string                 `json:"selection_method,omitempty"`
	Orbitals        string                 `json:"orbitals,omitempty"`
	Rationale       string                 `json:"rationale,omitempty"`
	Candidates      []map[string]any       `json:"candidates,omitempty"`
	Extra           map[string]interface{} `json:"-"`
}

type Method struct {
	Driver       string       `json:"driver"`
	Basis        string       `json:"basis"`
	Functional   *string      `json:"functional,omitempty"`
	Solvent      any          `json:"solvent,omitempty"`
	Relativity   any          `json:"relativity,omitempty"`
	ActiveSpace  *ActiveSpace `json:"active_space,omitempty"`
	Convergence  any          `json:"convergence,omitempty"`
	MaxIteration *int         `json:"max_iterations,omitempty"`
}

type Artifact struct {
	SHA256    string `json:"sha256"`
	Kind      string `json:"kind"`
	SizeBytes *int64 `json:"size_bytes,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

type Problem struct {
	Schema    string         `json:"schema"`
	System    *System        `json:"system"`
	Method    *Method        `json:"method"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	Artifacts []Artifact     `json:"artifacts,omitempty"`
}

func invalid(field, format string, args ...any) error {
	return &ValidationError{Code: "invalid_problem", Message: fmt.Sprintf(format, args...), Field: field}
}

// Validate parses and validates a canonical chemistry problem v1 payload.
func Validate(raw []byte) (*Problem, error) {
	if len(raw) == 0 {
		return nil, invalid("", "chemistry problem is empty")
	}
	var p Problem
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, invalid("", "chemistry problem is not valid JSON: %v", err)
	}
	if p.Schema != SchemaVersion {
		return nil, invalid("schema", "schema must be %q, got %q", SchemaVersion, p.Schema)
	}
	if p.System == nil {
		return nil, invalid("system", "system is required")
	}
	if p.Method == nil {
		return nil, invalid("method", "method is required")
	}
	if p.System.Charge == nil {
		return nil, invalid("system.charge", "charge is required")
	}
	if p.System.Spin == nil {
		return nil, invalid("system.spin", "spin is required")
	}
	if *p.System.Charge < -10 || *p.System.Charge > 10 {
		return nil, invalid("system.charge", "charge must be in [-10,10]")
	}
	if *p.System.Spin < 0 || *p.System.Spin > 20 {
		return nil, invalid("system.spin", "spin must be in [0,20]")
	}
	if p.System.Formula != nil && len(*p.System.Formula) > 64 {
		return nil, invalid("system.formula", "formula exceeds 64 characters")
	}
	if err := validateGeometry(p.System.Geometry); err != nil {
		return nil, err
	}
	if p.System.Periodic != nil {
		if len(p.System.Periodic.Cell) > 0 {
			if len(p.System.Periodic.Cell) != 3 {
				return nil, invalid("system.periodic.cell", "cell must be a 3x3 matrix")
			}
			for _, row := range p.System.Periodic.Cell {
				if len(row) != 3 {
					return nil, invalid("system.periodic.cell", "cell must be a 3x3 matrix")
				}
				for _, v := range row {
					if math.IsNaN(v) || math.IsInf(v, 0) {
						return nil, invalid("system.periodic.cell", "cell values must be finite")
					}
				}
			}
		}
		if len(p.System.Periodic.PBC) > 0 && len(p.System.Periodic.PBC) != 3 {
			return nil, invalid("system.periodic.pbc", "pbc must have length 3")
		}
	}
	driver := strings.ToLower(strings.TrimSpace(p.Method.Driver))
	if driver == "" {
		return nil, invalid("method.driver", "driver is required")
	}
	if !Drivers[driver] {
		return nil, &ValidationError{Code: "unsupported_method", Message: fmt.Sprintf("unknown method driver %q", p.Method.Driver), Field: "method.driver"}
	}
	p.Method.Driver = driver
	basis := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p.Method.Basis), " ", ""))
	if basis == "" {
		return nil, invalid("method.basis", "basis is required")
	}
	if !BasisAllow[basis] {
		return nil, &ValidationError{Code: "unsupported_basis", Message: fmt.Sprintf("basis %q not in allowlist", p.Method.Basis), Field: "method.basis"}
	}
	p.Method.Basis = basis
	if a := p.Method.ActiveSpace; a != nil {
		if a.NCAS == nil || a.NELECAS == nil {
			return nil, invalid("method.active_space", "ncas and nelecas are required")
		}
		if *a.NCAS < 1 || *a.NCAS > 1000 {
			return nil, &ValidationError{Code: "unsupported_active_space", Message: "ncas must be in [1,1000]", Field: "method.active_space.ncas"}
		}
		if *a.NELECAS < 1 || *a.NELECAS > 2*(*a.NCAS) {
			return nil, &ValidationError{Code: "unsupported_active_space", Message: "nelecas must be in [1, 2*ncas]", Field: "method.active_space.nelecas"}
		}
	}
	for i, art := range p.Artifacts {
		if !shaRe.MatchString(art.SHA256) {
			return nil, invalid(fmt.Sprintf("artifacts[%d].sha256", i), "sha256 must be 64 lowercase hex chars")
		}
		if strings.TrimSpace(art.Kind) == "" {
			return nil, invalid(fmt.Sprintf("artifacts[%d].kind", i), "kind is required")
		}
	}
	return &p, nil
}

func validateGeometry(g *Geometry) error {
	if g == nil {
		return invalid("system.geometry", "geometry is required")
	}
	fmtName := strings.ToLower(strings.TrimSpace(g.Format))
	switch fmtName {
	case "atom", "smiles", "xyz", "named":
	default:
		return &ValidationError{Code: "unsupported_input", Message: fmt.Sprintf("geometry format %q must be atom|smiles|xyz|named", g.Format), Field: "system.geometry.format"}
	}
	data := strings.TrimSpace(g.Data)
	if data == "" {
		return invalid("system.geometry.data", "geometry data must be non-empty")
	}
	limits := map[string]int{"atom": 2000, "smiles": 512, "xyz": 20000, "named": 64}
	if len(data) > limits[fmtName] {
		return invalid("system.geometry.data", "geometry data exceeds %d chars for %s", limits[fmtName], fmtName)
	}
	if fmtName == "atom" && !strings.Contains(data, ";") {
		return invalid("system.geometry.data", "atom geometry requires semicolon-separated atoms")
	}
	if fmtName == "named" && !formulaRe.MatchString(data) {
		return invalid("system.geometry.data", "named formula contains unsupported characters")
	}
	if g.Units != "" && g.Units != "angstrom" && g.Units != "a" && g.Units != "bohr" {
		return invalid("system.geometry.units", "units must be angstrom or bohr")
	}
	if g.BondDistanceAngstrom != nil {
		bd := *g.BondDistanceAngstrom
		if math.IsNaN(bd) || math.IsInf(bd, 0) || bd <= 0 {
			return invalid("system.geometry.bond_distance_angstrom", "bond distance must be positive and finite")
		}
	}
	return nil
}

// RequireSupported refuses periodic chemistry that the current solvers do not
// execute yet; structural validation above still accepts the schema for future
// use.
func RequireSupported(p *Problem) error {
	if p == nil || p.System == nil {
		return errors.New("invalid_problem: nil problem")
	}
	if p.System.Periodic != nil {
		pbc := p.System.Periodic.PBC
		if len(pbc) == 0 {
			return &ValidationError{Code: "unsupported_periodic", Message: "periodic/crystal chemistry is not implemented in this phase", Field: "system.periodic"}
		}
		for _, on := range pbc {
			if on {
				return &ValidationError{Code: "unsupported_periodic", Message: "periodic/crystal chemistry is not implemented in this phase", Field: "system.periodic"}
			}
		}
	}
	return nil
}
