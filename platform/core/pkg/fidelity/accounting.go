package fidelity

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed fidelity-devices.json
var embeddedFidelityContract []byte

type AdmissionDecision string

const (
	DecisionAdmit     AdmissionDecision = "ADMIT"
	DecisionDowngrade AdmissionDecision = "DOWNGRADE_TO_SIMULATOR"
	DecisionMitigate  AdmissionDecision = "APPLY_MITIGATION"
	DecisionRefuse    AdmissionDecision = "REFUSE"
)

type DeviceProfile struct {
	Name           string   `json:"name"`
	Aliases        []string `json:"aliases,omitempty"`
	Qubits         int      `json:"qubits"`
	T1Us           float64  `json:"t1_us"`
	T2Us           float64  `json:"t2_us"`
	SingleQubitErr float64  `json:"single_qubit_error"`
	TwoQubitErr    float64  `json:"two_qubit_error"`
	ReadoutErr     float64  `json:"readout_error"`
	// W2.5 provenance: profiles must say where they came from.
	// A profile without source/version/date refuses to bootstrap.
	Source       string `json:"source"`
	Version      string `json:"version"`
	CalibratedAt string `json:"calibrated_at"`
}

type fidelityContract struct {
	SchemaVersion          string            `json:"schema_version"`
	DefaultFloorGo         float64           `json:"default_floor_go"`
	DriftTolerance         float64           `json:"drift_tolerance"`
	MaxCalibrationAgeHours float64           `json:"max_calibration_age_hours"`
	ProviderDeviceMap      map[string]string `json:"provider_device_map"`
	Devices                []DeviceProfile   `json:"devices"`
}

var (
	contractMu     sync.RWMutex
	contractLoaded bool
	loadedContract fidelityContract
)

func loadFidelityContract() fidelityContract {
	contractMu.RLock()
	if contractLoaded {
		c := loadedContract
		contractMu.RUnlock()
		return c
	}
	contractMu.RUnlock()

	contractMu.Lock()
	defer contractMu.Unlock()
	if contractLoaded {
		return loadedContract
	}
	var candidates []string
	if dir := os.Getenv("KUBONA_CONTRACTS_DIR"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "fidelity-devices.json"))
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok {
		candidates = append(candidates, filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "contracts", "fidelity-devices.json"))
	}
	candidates = append(candidates,
		"../contracts/fidelity-devices.json",
		"../../contracts/fidelity-devices.json",
		"../../../contracts/fidelity-devices.json",
		"platform/contracts/fidelity-devices.json",
	)
	var raw []byte
	var readErr error
	for _, p := range candidates {
		raw, readErr = os.ReadFile(p)
		if readErr == nil {
			break
		}
	}
	if readErr != nil && len(embeddedFidelityContract) > 0 {
		raw = embeddedFidelityContract
		readErr = nil
	}
	if readErr != nil {
		panic(fmt.Sprintf("cannot read fidelity-devices.json contract: %v", readErr))
	}
	if err := json.Unmarshal(raw, &loadedContract); err != nil {
		panic(fmt.Sprintf("cannot parse fidelity-devices.json contract: %v", err))
	}
	contractLoaded = true
	return loadedContract
}

// UpdateContractDevice hot-reloads a refreshed calibration profile into the
// shared fidelity contract in-memory (IBM-16), so StaleCalibrations and
// calibration_watch immediately reflect live IBM calibration without a restart.
func UpdateContractDevice(profile DeviceProfile) {
	_ = loadFidelityContract()
	contractMu.Lock()
	defer contractMu.Unlock()
	nameLower := strings.ToLower(strings.TrimSpace(profile.Name))
	for i := range loadedContract.Devices {
		if strings.ToLower(loadedContract.Devices[i].Name) == nameLower {
			aliases := loadedContract.Devices[i].Aliases
			if len(profile.Aliases) == 0 {
				profile.Aliases = aliases
			}
			loadedContract.Devices[i] = profile
			return
		}
	}
	loadedContract.Devices = append(loadedContract.Devices, profile)
}

// MaxCalibrationAgeHours is the shared freshness budget from the fidelity
// contract. Zero/invalid falls back to the documented 24h v1 budget.
func MaxCalibrationAgeHours() float64 {
	c := loadFidelityContract()
	if c.MaxCalibrationAgeHours <= 0 {
		return 24.0
	}
	return c.MaxCalibrationAgeHours
}

// CalibrationAgeHours returns the age of a profile's calibration timestamp
// using the two accepted contract date forms (RFC3339 or date-only). A
// future timestamp clamps to 0; an absent/unparseable timestamp reports
// ok=false so callers fail closed (stale) instead of treating it as fresh.
func CalibrationAgeHours(profile DeviceProfile, now time.Time) (float64, bool) {
	raw := strings.TrimSpace(profile.CalibratedAt)
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02"} {
		at, err := time.Parse(layout, raw)
		if err != nil {
			continue
		}
		age := now.Sub(at).Hours()
		if age < 0 {
			age = 0
		}
		return age, true
	}
	return 0, false
}

// ProfileCalibrationFresh applies the shared freshness budget to a profile.
// It is the single helper used by both the fidelity estimate endpoint and the
// fleet admission projection so stale calibration cannot read as ready there.
func ProfileCalibrationFresh(profile DeviceProfile, now time.Time) (ageHours float64, fresh bool) {
	age, ok := CalibrationAgeHours(profile, now)
	if !ok {
		return 0, false
	}
	return age, age <= MaxCalibrationAgeHours()
}

// ProviderDeviceMap returns the canonical provider -> device mapping from
// platform/contracts/fidelity-devices.json.
func ProviderDeviceMap() map[string]string {
	c := loadFidelityContract()
	out := make(map[string]string, len(c.ProviderDeviceMap))
	for k, v := range c.ProviderDeviceMap {
		out[k] = v
	}
	return out
}

// ResolveDeviceForBackend maps a requested backend to its calibrated device
// profile in platform/contracts/fidelity-devices.json (supporting exact match
// in provider_device_map or ibm/rigetti/quantinuum vendor prefix). Unknown
// hardware refuses as unpredictable.
// knownIBMBackends enumerates real IBM Quantum processors and catalog aliases
// so fabricated names like "ibm_not_a_real_backend" fail closed at admission
// instead of passing a wildcard "ibm*" prefix check (W5-05).
var knownIBMBackends = map[string]bool{
	"ibm_heron": true, "ibm-heron": true,
	"ibm_qiskit": true, "ibm-qiskit": true,
	"ibm_quantum": true, "ibm-quantum": true,
	"ibm_fez": true, "ibm_kingston": true, "ibm_marrakesh": true,
	"ibm_torino": true, "ibm_brisbane": true, "ibm_kyoto": true,
	"ibm_osaka": true, "ibm_sherbrooke": true, "ibm_kyiv": true,
	"ibm_nazca": true, "ibm_cusco": true, "ibm_strasbourg": true,
	"ibm_brussels": true, "ibm_aachen": true, "ibm_pittsburgh": true,
	"ibm_miami": true, "ibm_boston": true, "ibm_test": true, "ibm_simulator": true,
}

func ResolveDeviceForBackend(backend string) (string, error) {
	low := strings.ToLower(strings.TrimSpace(backend))
	c := loadFidelityContract()
	if dev, ok := c.ProviderDeviceMap[low]; ok && dev != "" {
		return strings.ReplaceAll(dev, "-", "_"), nil
	}
	if knownIBMBackends[low] {
		return "ibm_heron", nil
	}
	switch {
	case strings.HasPrefix(low, "rigetti"):
		return "rigetti_aspen", nil
	case strings.HasPrefix(low, "quantinuum"):
		return "quantinuum_h1", nil
	default:
		return "", fmt.Errorf("no fidelity profile for backend %q: unknown or uncalibrated device — refused at admission", backend)
	}
}

type FidelityAssessment struct {
	DeviceName        string  `json:"device_name"`
	PredictedFidelity float64 `json:"predicted_fidelity"`
	MeasuredClifford  float64 `json:"measured_clifford"`
	// ProbeRun reports whether a Clifford probe measurement actually ran.
	// EvaluateAdmission receives a measurement argument (true); the
	// floor-only path never probes (false) — a zero MeasuredClifford
	// beside probe_run:false reads as "not measured", never as a 0.0
	// probe. T-02: the /api/fidelity handler previously passed a
	// hardcoded 0.94, so ADMIT cited probe alignment no probe performed.
	ProbeRun          bool              `json:"probe_run"`
	Decision          AdmissionDecision `json:"decision"`
	Reason            string            `json:"reason"`
	RecommendedAction string            `json:"recommended_action"`
}

type FidelityGate struct {
	mu             sync.RWMutex
	profiles       map[string]DeviceProfile
	floorThreshold float64
	driftTolerance float64
}

func NewFidelityGate() *FidelityGate {
	c := loadFidelityContract()
	floor := c.DefaultFloorGo
	if floor <= 0 {
		floor = 0.60
	}
	drift := c.DriftTolerance
	if drift <= 0 {
		drift = 0.15
	}
	fg := &FidelityGate{
		profiles:       make(map[string]DeviceProfile),
		floorThreshold: floor, // Minimum acceptable fidelity before hardware spend
		driftTolerance: drift, // Maximum allowed discrepancy between predicted and Clifford probe
	}
	fg.bootstrapProfiles()
	return fg
}

// FloorThreshold exposes the admission floor for ledger sealing (one source:
// the gate's own field, never a copied literal).
func (fg *FidelityGate) FloorThreshold() float64 {
	fg.mu.RLock()
	defer fg.mu.RUnlock()
	return fg.floorThreshold
}

// DriftTolerance exposes the probe-drift tolerance for ledger sealing.
func (fg *FidelityGate) DriftTolerance() float64 {
	fg.mu.RLock()
	defer fg.mu.RUnlock()
	return fg.driftTolerance
}

// Profile returns the registered DeviceProfile for deviceName, if present.
func (fg *FidelityGate) Profile(deviceName string) (DeviceProfile, bool) {
	fg.mu.RLock()
	defer fg.mu.RUnlock()
	p, ok := fg.profiles[deviceName]
	return p, ok
}

// UpdateProfile installs a live calibration profile after validating the
// same physicality/provenance rules used at bootstrap. The zero value or an
// unmeasurable provider snapshot must refuse; a live read never fabricates
// the missing fields.
func (fg *FidelityGate) UpdateProfile(p DeviceProfile) error {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return fmt.Errorf("live calibration profile needs a name")
	}
	if p.Qubits <= 0 || p.T1Us <= 0 || p.T2Us <= 0 {
		return fmt.Errorf("live calibration profile %s has non-positive qubits/T1/T2", name)
	}
	if p.T2Us > 2*p.T1Us {
		return fmt.Errorf("live calibration profile %s violates T2 <= 2*T1", name)
	}
	if p.SingleQubitErr < 0 || p.TwoQubitErr < 0 || p.ReadoutErr < 0 ||
		p.SingleQubitErr > 1 || p.TwoQubitErr > 1 || p.ReadoutErr > 1 {
		return fmt.Errorf("live calibration profile %s has an error outside [0,1]", name)
	}
	if strings.TrimSpace(p.Source) == "" || strings.TrimSpace(p.Version) == "" || strings.TrimSpace(p.CalibratedAt) == "" {
		return fmt.Errorf("live calibration profile %s lacks source/version/calibrated_at provenance", name)
	}
	fg.mu.Lock()
	defer fg.mu.Unlock()
	if fg.profiles == nil {
		fg.profiles = make(map[string]DeviceProfile)
	}
	fg.profiles[name] = p
	for _, alias := range p.Aliases {
		a := p
		a.Name = alias
		fg.profiles[alias] = a
	}
	if hy := strings.ReplaceAll(name, "_", "-"); hy != name {
		alias := p
		alias.Name = hy
		fg.profiles[hy] = alias
	}
	if us := strings.ReplaceAll(name, "-", "_"); us != name {
		alias := p
		alias.Name = us
		fg.profiles[us] = alias
	}
	return nil
}

func (fg *FidelityGate) bootstrapProfiles() {
	// Loaded from platform/contracts/fidelity-devices.json (Phase 1 drift-proof
	// shared contract across Go and Python). T1/T2 are validated for
	// physicality (T2 <= 2*T1) and provenance at bootstrap.
	c := loadFidelityContract()
	for _, p := range c.Devices {
		if p.T2Us > 2*p.T1Us {
			panic(fmt.Sprintf("device profile %s violates T2 <= 2*T1: refusing to boot on unphysical data", p.Name))
		}
		if p.Source == "" || p.Version == "" || p.CalibratedAt == "" {
			panic(fmt.Sprintf("device profile %s lacks provenance: refusing", p.Name))
		}
		fg.profiles[p.Name] = p
		for _, alias := range p.Aliases {
			a := p
			a.Name = alias
			fg.profiles[alias] = a
		}
		if hy := strings.ReplaceAll(p.Name, "_", "-"); hy != p.Name {
			alias := p
			alias.Name = hy
			fg.profiles[hy] = alias
		}
		if us := strings.ReplaceAll(p.Name, "-", "_"); us != p.Name {
			alias := p
			alias.Name = us
			fg.profiles[us] = alias
		}
	}
}

func (fg *FidelityGate) PredictFidelity(deviceName string, depth, twoQubitGates int) (float64, error) {
	fg.mu.RLock()
	defer fg.mu.RUnlock()

	prof, exists := fg.profiles[deviceName]
	if !exists {
		return 0.0, fmt.Errorf("unknown device: %s", deviceName)
	}

	p1 := math.Pow(1.0-prof.SingleQubitErr, float64(depth))
	p2 := math.Pow(1.0-prof.TwoQubitErr, float64(twoQubitGates))
	return math.Max(0.01, math.Min(1.0, p1*p2)), nil
}

// EvaluateAdmissionFloorOnly applies the floor + known-device rules without a
// Clifford probe result. Used at dispatch admission where no probe has run:
// unknown devices refuse (unpredictable), below-floor refuses or mitigates,
// everything else admits. Probe-gated drift checks belong to paths that
// actually ran a probe (see EvaluateAdmission).
func (fg *FidelityGate) EvaluateAdmissionFloorOnly(deviceName string, depth, twoQubitGates int) FidelityAssessment {
	fPred, err := fg.PredictFidelity(deviceName, depth, twoQubitGates)
	if err != nil {
		return FidelityAssessment{
			DeviceName:        deviceName,
			Decision:          DecisionRefuse,
			Reason:            fmt.Sprintf("no fidelity profile for device: %v (unpredictable — refused, never simulated silently)", err),
			RecommendedAction: "Register a calibrated device profile or route to a simulator backend",
		}
	}
	if fPred < fg.floorThreshold {
		return FidelityAssessment{
			DeviceName:        deviceName,
			PredictedFidelity: fPred,
			Decision:          DecisionMitigate,
			Reason:            fmt.Sprintf("Predicted fidelity %.3f below floor threshold %.3f", fPred, fg.floorThreshold),
			RecommendedAction: "Resubmit explicitly with mitigation (ZNE/cutting) — never applied silently",
		}
	}
	return FidelityAssessment{
		DeviceName:        deviceName,
		PredictedFidelity: fPred,
		Decision:          DecisionAdmit,
		Reason:            "Predicted fidelity meets floor on a calibrated device profile",
		RecommendedAction: "Proceed to spend authorization",
	}
}

func (fg *FidelityGate) EvaluateAdmission(deviceName string, depth, twoQubitGates int, measuredClifford float64) FidelityAssessment {
	fPred, err := fg.PredictFidelity(deviceName, depth, twoQubitGates)
	if err != nil {
		return FidelityAssessment{
			DeviceName:        deviceName,
			ProbeRun:          true,
			Decision:          DecisionRefuse,
			Reason:            err.Error(),
			RecommendedAction: "Aborting job submission due to invalid device profile",
		}
	}

	drift := math.Abs(fPred - measuredClifford)

	// Case 1: Clifford probe shows massive drift from calibration model
	if drift > fg.driftTolerance {
		return FidelityAssessment{
			DeviceName:        deviceName,
			PredictedFidelity: fPred,
			MeasuredClifford:  measuredClifford,
			ProbeRun:          true,
			Decision:          DecisionDowngrade,
			Reason:            fmt.Sprintf("Calibration drift detected: |F_pred (%.3f) - F_probe (%.3f)| = %.3f > tolerance %.3f", fPred, measuredClifford, drift, fg.driftTolerance),
			RecommendedAction: "Downgrade to Aer simulator with noisy snapshot; do not bill client for uncalibrated hardware run",
		}
	}

	// Case 2: Deep circuit fidelity below floor
	if fPred < fg.floorThreshold {
		return FidelityAssessment{
			DeviceName:        deviceName,
			PredictedFidelity: fPred,
			MeasuredClifford:  measuredClifford,
			ProbeRun:          true,
			Decision:          DecisionMitigate,
			Reason:            fmt.Sprintf("Predicted fidelity %.3f below floor threshold %.3f", fPred, fg.floorThreshold),
			RecommendedAction: "Apply PennyLane circuit cutting or Richardson ZNE mitigation to reduce gate depth before dispatching to QPU",
		}
	}

	// Case 3: Admitted
	return FidelityAssessment{
		DeviceName:        deviceName,
		PredictedFidelity: fPred,
		MeasuredClifford:  measuredClifford,
		ProbeRun:          true,
		Decision:          DecisionAdmit,
		Reason:            "Fidelity exceeds floor and aligns with Clifford probe. Hardware execution authorized.",
		RecommendedAction: "Proceed with cryptographic AP2 spend mandate signing",
	}
}

// StaleProfiles returns live hardware profiles registered on this FidelityGate
// that are older than the shared freshness budget. Unlike package-level
// StaleCalibrations (which inspects the static contract), this honors live
// refreshes applied via UpdateProfile.
func (fg *FidelityGate) StaleProfiles(now time.Time) []DeviceProfile {
	c := loadFidelityContract()
	maxAge := c.MaxCalibrationAgeHours
	if maxAge <= 0 {
		maxAge = 24.0
	}
	fg.mu.RLock()
	defer fg.mu.RUnlock()
	out := []DeviceProfile{}
	for _, p := range fg.profiles {
		if p.Name == "local-simulator" {
			continue
		}
		at, err := time.Parse(time.RFC3339, p.CalibratedAt)
		if err != nil {
			at, err = time.Parse("2006-01-02", p.CalibratedAt)
		}
		if err != nil || now.Sub(at).Hours() > maxAge {
			out = append(out, p)
		}
	}
	return out
}

// StaleCalibrations returns hardware profiles older than the shared
// freshness budget. A missing/unparseable calibrated_at is stale: an unknown
// timestamp must never be treated as fresh. Local simulators are excluded
// (they are not calibrated devices).
func StaleCalibrations(now time.Time) []DeviceProfile {
	c := loadFidelityContract()
	maxAge := c.MaxCalibrationAgeHours
	if maxAge <= 0 {
		maxAge = 24.0
	}
	out := []DeviceProfile{}
	for _, p := range c.Devices {
		if p.Name == "local-simulator" {
			continue
		}
		at, err := time.Parse(time.RFC3339, p.CalibratedAt)
		if err != nil {
			at, err = time.Parse("2006-01-02", p.CalibratedAt)
		}
		if err != nil || now.Sub(at).Hours() > maxAge {
			out = append(out, p)
		}
	}
	return out
}
