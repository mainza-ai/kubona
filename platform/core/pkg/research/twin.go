package research

import "time"

// TwinState is one backend's measured calibration snapshot.
type TwinState struct {
	Backend   string             `json:"backend"`
	UpdatedAt time.Time          `json:"updated_at"`
	Metrics   map[string]float64 `json:"metrics"`
}
