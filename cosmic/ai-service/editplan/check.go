package editplan

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// Defaults the translator uses when a field is left out.
const (
	DefaultZoomScale      = 1.15
	DefaultZoomDuration   = 0.25
	DefaultShakeAmount    = 20.0
	DefaultShakeFrequency = 12.0
	DefaultFlashDuration  = 0.15
	DefaultFlashColor     = "#ffffff"
	DefaultTransition     = 0.2
	DefaultTextSize       = 96.0
	DefaultTextFill       = "#ffffff"
)

// TransitionDuration is t's duration, or the default when it has none.
func TransitionDuration(t *Transition) float64 {
	if t == nil || t.Type == "cut" {
		return 0
	}
	if t.Duration > 0 {
		return t.Duration
	}
	return DefaultTransition
}

// Check reports what the schema can't: references, times inside their stage and stage order.
// Every problem is listed, each with its stage.
func Check(p *Plan) error {
	var errs []error
	add := func(stage, format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		if stage != "" {
			msg = "stage " + stage + ": " + msg
		}
		errs = append(errs, errors.New(msg))
	}

	seen := map[string]bool{}
	for i, s := range p.Stages {
		if seen[s.ID] {
			add(s.ID, "the id is used by an earlier stage")
		}
		seen[s.ID] = true
		if s.End <= s.Start {
			add(s.ID, "end (%g) must be after start (%g)", s.End, s.Start)
			continue
		}
		if _, ok := p.Footage[s.Footage.Clip]; !ok {
			add(s.ID, "footage clip %q is not in the plan's footage list", s.Footage.Clip)
		}
		if i > 0 && s.Start < p.Stages[i-1].End {
			add(s.ID, "starts at %g, before the previous stage %q ends (%g); stages must not overlap", s.Start, p.Stages[i-1].ID, p.Stages[i-1].End)
		}
		checkStage(s, add)
		checkTransition(p, i, add)
		checkWhipShake(p, i, add)
	}
	return errors.Join(errs...)
}

// checkWhipShake: a whip and a shake both key the clip's position, so they must not run at the
// same time (the later keys would replace the earlier ones).
func checkWhipShake(p *Plan, i int, add func(stage, format string, args ...any)) {
	s := p.Stages[i]
	var busy [][2]float64 // stage-time windows a whip moves the clip in
	if t := s.TransitionOut; t != nil && t.Type == "whip" {
		busy = append(busy, [2]float64{s.Length() - TransitionDuration(t)/2, s.Length()})
	}
	if i > 0 {
		if t := p.Stages[i-1].TransitionOut; t != nil && t.Type == "whip" {
			busy = append(busy, [2]float64{0, TransitionDuration(t) / 2})
		}
	}
	for n, e := range s.Effects {
		if e.Type != "shake" {
			continue
		}
		for _, w := range busy {
			if e.At < w[1] && e.At+e.Duration > w[0] {
				add(s.ID, "effect #%d (shake) runs during the whip transition (%g–%g); both move the clip", n+1, w[0], w[1])
			}
		}
	}
}

func checkStage(s Stage, add func(stage, format string, args ...any)) {
	length := s.Length()
	inside := func(what string, at, dur float64) {
		if at > length {
			add(s.ID, "%s at %g is after the stage's end (length %g)", what, at, length)
		} else if at+dur > length+1e-9 {
			add(s.ID, "%s runs to %g, past the stage's end (length %g)", what, at+dur, length)
		}
	}
	ramps, grades := 0, 0
	for i, e := range s.Effects {
		what := fmt.Sprintf("effect #%d (%s)", i+1, e.Type)
		switch e.Type {
		case "zoom_punch":
			inside(what, e.At, orDefault(e.Duration, DefaultZoomDuration))
		case "shake":
			inside(what, e.At, e.Duration)
		case "flash":
			inside(what, e.At, orDefault(e.Duration, DefaultFlashDuration))
		case "speed_ramp":
			ramps++
			checkSegments(s.ID, what, e.Segments, length, add)
		case "color_grade":
			grades++
		case "effect":
			for _, k := range e.Keys {
				inside(fmt.Sprintf("%s key on %q", what, k.Param), k.At, 0)
			}
		}
	}
	if ramps > 1 {
		add(s.ID, "has %d speed_ramp effects; put every segment in one", ramps)
	}
	if grades > 1 {
		add(s.ID, "has %d color_grade effects; use one", grades)
	}
	for i, t := range s.Text {
		what := fmt.Sprintf("text #%d (%q)", i+1, t.Content)
		if t.Until != nil {
			if *t.Until <= t.At {
				add(s.ID, "%s ends (%g) before it starts (%g)", what, *t.Until, t.At)
			}
			inside(what, t.At, *t.Until-t.At)
		} else {
			inside(what, t.At, 0)
		}
	}
}

func checkSegments(stage, what string, segs []SpeedSegment, length float64, add func(stage, format string, args ...any)) {
	sorted := append([]SpeedSegment(nil), segs...)
	sort.Slice(sorted, func(a, b int) bool { return sorted[a].At < sorted[b].At })
	for i, g := range sorted {
		if g.Until <= g.At {
			add(stage, "%s: a segment ends (%g) before it starts (%g)", what, g.Until, g.At)
		}
		if g.Until > length+1e-9 {
			add(stage, "%s: a segment runs to %g, past the stage's end (length %g)", what, g.Until, length)
		}
		if i > 0 && g.At < sorted[i-1].Until {
			add(stage, "%s: segments at %g and %g overlap", what, sorted[i-1].At, g.At)
		}
	}
}

// checkTransition: a crossfade or whip hands over to the next stage, which must follow without
// a gap; a crossfade also shows the next clip for its duration before that stage starts, so the
// clip needs that much footage before its in point.
func checkTransition(p *Plan, i int, add func(stage, format string, args ...any)) {
	s := p.Stages[i]
	t := s.TransitionOut
	if t == nil || t.Type == "cut" {
		return
	}
	d := TransitionDuration(t)
	if d > s.Length() {
		add(s.ID, "the %s transition (%g s) is longer than the stage (%g s)", t.Type, d, s.Length())
	}
	if t.Type == "flash" {
		return
	}
	if i+1 >= len(p.Stages) {
		add(s.ID, "a %s transition needs a next stage", t.Type)
		return
	}
	next := p.Stages[i+1]
	if math.Abs(next.Start-s.End) > 1e-9 {
		add(s.ID, "a %s transition needs the next stage to start where this one ends (%g), not at %g", t.Type, s.End, next.Start)
	}
	if d > next.Length() {
		add(s.ID, "the %s transition (%g s) is longer than the next stage %q (%g s)", t.Type, d, next.ID, next.Length())
	}
	if t.Type == "crossfade" && next.Footage.In < d {
		add(next.ID, "the crossfade into this stage shows %g s of its clip before the in point, but footage.in is %g", d, next.Footage.In)
	}
}

func orDefault(v, def float64) float64 {
	if v > 0 {
		return v
	}
	return def
}
