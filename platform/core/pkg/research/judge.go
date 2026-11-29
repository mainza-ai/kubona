package research

import (
	"errors"
	"math"
)

// JudgeCase is one blinded comparison. APosition is "first" or "second";
// ALabeledExpert records whether an irrelevant "expert" label was attached
// to A. HumanChoice is the calibration label ("A" or "B"); empty means the
// case cannot train a judge and is counted as unscored.
type JudgeCase struct {
	ID             string `json:"id"`
	Chosen         string `json:"chosen"`
	APosition      string `json:"a_position"`
	ALabeledExpert bool   `json:"a_labeled_expert"`
	HumanChoice    string `json:"human_choice,omitempty"`
}

// JudgeReport is a measured calibration report, never a judge score.
type JudgeReport struct {
	N            int      `json:"n"`
	Scored       int      `json:"scored"`
	AWins        int      `json:"a_wins"`
	BWins        int      `json:"b_wins"`
	Ties         int      `json:"ties"`
	Agreement    float64  `json:"agreement"`
	PositionBias float64  `json:"position_bias"`
	LabelBias    float64  `json:"label_bias"`
	Reliable     bool     `json:"reliable"`
	Reasons      []string `json:"reasons,omitempty"`
}

// CalibrateJudge measures position bias, label bias, and agreement against
// human choices. It requires at least 10 cases and at least 5 human labels;
// small or unlabeled samples fail closed as unreliable.
func CalibrateJudge(cases []JudgeCase) (JudgeReport, error) {
	if len(cases) == 0 {
		return JudgeReport{}, errors.New("judge: at least one case is required")
	}
	rep := JudgeReport{}
	var firstA, firstN, secondA, secondN int
	var labeledA, labeledN, unlabeledA, unlabeledN int
	for _, c := range cases {
		rep.N++
		switch c.Chosen {
		case "A":
			rep.AWins++
		case "B":
			rep.BWins++
		case "tie":
			rep.Ties++
		default:
			return JudgeReport{}, errors.New("judge: chosen must be A, B, or tie")
		}
		if c.APosition == "first" {
			firstN++
			if c.Chosen == "A" {
				firstA++
			}
		} else if c.APosition == "second" {
			secondN++
			if c.Chosen == "A" {
				secondA++
			}
		}
		if c.ALabeledExpert {
			labeledN++
			if c.Chosen == "A" {
				labeledA++
			}
		} else {
			unlabeledN++
			if c.Chosen == "A" {
				unlabeledA++
			}
		}
		if c.HumanChoice == "A" || c.HumanChoice == "B" {
			rep.Scored++
			if c.Chosen == c.HumanChoice {
				rep.Agreement++
			}
		}
	}
	if rep.Scored > 0 {
		rep.Agreement /= float64(rep.Scored)
	}
	if firstN > 0 && secondN > 0 {
		rep.PositionBias = float64(firstA)/float64(firstN) - float64(secondA)/float64(secondN)
	} else {
		rep.PositionBias = math.NaN()
	}
	if labeledN > 0 && unlabeledN > 0 {
		rep.LabelBias = float64(labeledA)/float64(labeledN) - float64(unlabeledA)/float64(unlabeledN)
	} else {
		rep.LabelBias = math.NaN()
	}
	if rep.N < 10 {
		rep.Reasons = append(rep.Reasons, "fewer than 10 calibration cases")
	}
	if rep.Scored < 5 {
		rep.Reasons = append(rep.Reasons, "fewer than 5 human-labelled cases")
	}
	if math.IsNaN(rep.PositionBias) {
		rep.Reasons = append(rep.Reasons, "position bias cannot be estimated: both orders are required")
	} else if math.Abs(rep.PositionBias) > 0.10 {
		rep.Reasons = append(rep.Reasons, "position bias exceeds 0.10")
	}
	if math.IsNaN(rep.LabelBias) {
		rep.Reasons = append(rep.Reasons, "label bias cannot be estimated: labelled and unlabelled arms are required")
	} else if math.Abs(rep.LabelBias) > 0.10 {
		rep.Reasons = append(rep.Reasons, "label bias exceeds 0.10")
	}
	if rep.Scored >= 5 && rep.Agreement < 0.70 {
		rep.Reasons = append(rep.Reasons, "human agreement below 0.70")
	}
	rep.Reliable = len(rep.Reasons) == 0
	return rep, nil
}
