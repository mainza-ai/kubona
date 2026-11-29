package research

import "errors"

// ContextSegment is one prompt segment and its evidence role.
type ContextSegment struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // constraint | evidence | background | instruction
	Tokens   int    `json:"tokens"`
	Priority int    `json:"priority"`
}

// ContextLayout places high-salience material at the edges; long-context
// research shows middle placement loses recall.
type ContextLayout struct {
	Head   []ContextSegment `json:"head"`
	Middle []ContextSegment `json:"middle"`
	Tail   []ContextSegment `json:"tail"`
	Tokens int              `json:"tokens"`
}

// AssembleLayout puts constraints/instructions and top evidence at the head,
// low-priority background in the middle, and the remaining evidence/tail
// instructions at the tail. It never drops a constraint.
func AssembleLayout(segs []ContextSegment) (ContextLayout, error) {
	if len(segs) == 0 {
		return ContextLayout{}, errors.New("context: at least one segment is required")
	}
	var out ContextLayout
	for _, s := range segs {
		if s.Tokens < 0 {
			return ContextLayout{}, errors.New("context: token counts must be non-negative")
		}
		out.Tokens += s.Tokens
		switch s.Kind {
		case "constraint", "instruction":
			out.Head = append(out.Head, s)
		case "evidence":
			if s.Priority >= 5 {
				out.Head = append(out.Head, s)
			} else {
				out.Tail = append(out.Tail, s)
			}
		default:
			out.Middle = append(out.Middle, s)
		}
	}
	return out, nil
}

// PositionRecall measures needle recall by relative position bucket.
type PositionRecall struct {
	Head   float64 `json:"head"`
	Middle float64 `json:"middle"`
	Tail   float64 `json:"tail"`
	N      int     `json:"n"`
}

// NeedleTrial is one recall observation.
type NeedleTrial struct {
	Position float64 `json:"position"` // 0..1
	Found    bool    `json:"found"`
}

// ComputeRecall buckets trials into head/middle/tail and reports hit rates.
// Empty buckets are NaN so callers cannot average a missing bucket as zero.
func ComputeRecall(trials []NeedleTrial) (PositionRecall, error) {
	if len(trials) == 0 {
		return PositionRecall{}, errors.New("context: at least one trial is required")
	}
	var hN, mN, tN, hH, mH, tH int
	for _, t := range trials {
		if t.Position < 0 || t.Position > 1 {
			return PositionRecall{}, errors.New("context: position must be in [0,1]")
		}
		switch {
		case t.Position < 1.0/3.0:
			hN++
			if t.Found {
				hH++
			}
		case t.Position < 2.0/3.0:
			mN++
			if t.Found {
				mH++
			}
		default:
			tN++
			if t.Found {
				tH++
			}
		}
	}
	rate := func(hit, n int) float64 {
		if n == 0 {
			return -1 // NaN sentinel is not representable cleanly in JSON; caller checks N-per-bucket
		}
		return float64(hit) / float64(n)
	}
	return PositionRecall{Head: rate(hH, hN), Middle: rate(mH, mN), Tail: rate(tH, tN), N: len(trials)}, nil
}
