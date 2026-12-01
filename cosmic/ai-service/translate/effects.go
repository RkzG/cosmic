package translate

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"

	"github.com/RkzG/cosmic/ai-service/editplan"
)

// effect adds stage effect n to the stage's clip layer.
func (b *builder) effect(s editplan.Stage, fl footageLayer, n int, e editplan.Effect) error {
	switch e.Type {
	case "zoom_punch":
		b.zoomPunch(s, fl, e)
	case "shake":
		b.shake(s, fl, e)
	case "flash":
		b.flash(s, n, e)
	case "speed_ramp":
		b.speedRampKeys(s, fl)
	case "color_grade":
		b.colorGrade(s, fl, e)
	case "effect":
		b.generic(s, fl, e)
	default:
		return fmt.Errorf("stage %s: effect #%d has unknown type %q", s.ID, n+1, e.Type)
	}
	return nil
}

// zoomPunch scales the clip up quickly and eases back: base, peak at 35% of the duration, base.
func (b *builder) zoomPunch(s editplan.Stage, fl footageLayer, e editplan.Effect) {
	scale := orDefault(e.Scale, editplan.DefaultZoomScale)
	d := orDefault(e.Duration, editplan.DefaultZoomDuration)
	t0 := s.Start + e.At
	peak, t1 := t0+d*0.35, t0+d
	base, top := fl.scale, fl.scale*scale
	b.key(fl.name, "transform/scale", t0, []float64{base, base})
	b.key(fl.name, "transform/scale", peak, []float64{top, top})
	b.key(fl.name, "transform/scale", t1, []float64{base, base})
	b.ease(fl.name, "transform/scale", t1, fl.start)
	b.check(Check{Kind: "property", Stage: s.ID, What: "the zoom punch peaks", Layer: fl.name, Path: "transform/scale", Time: peak, Want: []float64{top, top}, Tol: 0.5})
	b.check(Check{Kind: "property", Stage: s.ID, What: "the zoom punch settles back", Layer: fl.name, Path: "transform/scale", Time: t1, Want: []float64{base, base}, Tol: 0.5})
}

// shake jitters the clip's position around the centre, frequency times a second, from a seeded
// generator so the same plan always shakes the same way; it ends back at the centre.
func (b *builder) shake(s editplan.Stage, fl footageLayer, e editplan.Effect) {
	amount := orDefault(e.Amount, editplan.DefaultShakeAmount)
	freq := orDefault(e.Frequency, editplan.DefaultShakeFrequency)
	c := b.center()
	t0, t1 := s.Start+e.At, s.Start+e.At+e.Duration
	rng := rand.New(rand.NewPCG(uint64(e.Seed), 0x636f736d6963)) // "cosmic"
	b.key(fl.name, "transform/position", t0, []float64{c[0], c[1]})
	step := 1 / freq
	for t := t0 + step; t < t1-step/2; t += step {
		dx, dy := (rng.Float64()*2-1)*amount, (rng.Float64()*2-1)*amount
		b.key(fl.name, "transform/position", t, []float64{c[0] + dx, c[1] + dy})
	}
	b.key(fl.name, "transform/position", t1, []float64{c[0], c[1]})
	b.check(Check{Kind: "property", Stage: s.ID, What: "the shake ends centred", Layer: fl.name, Path: "transform/position", Time: t1, Want: []float64{c[0], c[1]}, Tol: 0.5})
}

// flash brightens the frame with a full-frame solid that peaks at 30% of its duration.
func (b *builder) flash(s editplan.Stage, n int, e editplan.Effect) {
	d := orDefault(e.Duration, editplan.DefaultFlashDuration)
	color := e.Color
	if color == "" {
		color = editplan.DefaultFlashColor
	}
	layer := layerName(s.ID, fmt.Sprintf("flash-%d", n+1))
	t0 := s.Start + e.At
	peak, t1 := t0+d*0.3, math.Min(t0+d, b.out.Duration)
	b.solid(layer, color, t0, t1)
	b.key(layer, "transform/opacity", t0, 0)
	b.key(layer, "transform/opacity", peak, 100)
	b.key(layer, "transform/opacity", t1, 0)
	b.check(Check{Kind: "property", Stage: s.ID, What: "the flash peaks", Layer: layer, Path: "transform/opacity", Time: peak, Want: []float64{100}, Tol: 0.5})
	if ref := t0 - b.frame(); ref >= s.Start {
		b.check(Check{Kind: "frame", Stage: s.ID, What: "the flash brightens the frame", Frame: "brighter_than", Time: peak, Ref: ref})
	}
}

// speedRamp is the stage's speed segments in time order, or nil.
func speedRamp(s editplan.Stage) []editplan.SpeedSegment {
	for _, e := range s.Effects {
		if e.Type == "speed_ramp" {
			segs := append([]editplan.SpeedSegment(nil), e.Segments...)
			sort.Slice(segs, func(a, b int) bool { return segs[a].At < segs[b].At })
			return segs
		}
	}
	return nil
}

// sourceSpan is how many seconds of the clip a stage of this length plays.
func sourceSpan(length float64, segs []editplan.SpeedSegment) float64 {
	span := length
	for _, g := range segs {
		span += (g.Speed - 1) * (g.Until - g.At)
	}
	return span
}

// sourceAt is the clip time shown at stage time t: the in point plus the speed integrated
// from the stage's start.
func sourceAt(in, t float64, segs []editplan.SpeedSegment) float64 {
	src := in + t
	for _, g := range segs {
		covered := math.Min(t, g.Until) - g.At
		if covered > 0 {
			src += (g.Speed - 1) * covered
		}
	}
	return src
}

// speedRampKeys turns on time remapping and keys the clip time at the stage's start and end and
// at every segment boundary, so the clip plays at each segment's speed in between.
func (b *builder) speedRampKeys(s editplan.Stage, fl footageLayer) {
	segs := speedRamp(s)
	b.add("layer.enableTimeRemap", map[string]any{"layers": []string{fl.name}})
	times := []float64{0, s.Length()}
	for _, g := range segs {
		times = append(times, g.At, g.Until)
	}
	sort.Float64s(times)
	last := math.Inf(-1)
	for _, t := range times {
		if t-last < 1e-6 {
			continue
		}
		last = t
		b.key(fl.name, "timeRemap", s.Start+t, sourceAt(s.Footage.In, t, segs))
	}
	if len(segs) > 0 {
		g := segs[0]
		b.check(Check{Kind: "property", Stage: s.ID, What: "the speed ramp reaches its slow point", Layer: fl.name, Path: "timeRemap", Time: s.Start + g.Until, Want: []float64{sourceAt(s.Footage.In, g.Until, segs)}, Tol: 1e-3})
	}
}

// looks maps the plan's look names to the Color Grading effect's look menu values.
var looks = map[string]int{"none": 0, "warm_film": 2, "cool_night": 3, "bleach_bypass": 4, "teal_orange": 5, "faded_matte": 6, "monochrome": 7}

// colorGrade applies the editor's Color Grading effect with a look and basic corrections.
func (b *builder) colorGrade(s editplan.Stage, fl footageLayer, e editplan.Effect) {
	fx := b.applyEffect(fl.name, "Color Grading")
	if look, ok := looks[e.Look]; ok && e.Look != "" {
		b.set(fl.name, fx+"/creative/look", look)
		b.check(Check{Kind: "property", Stage: s.ID, What: "the color grade uses look " + e.Look, Layer: fl.name, Path: fx + "/creative/look", Time: s.Start, Want: []float64{float64(look)}, Tol: 0})
	}
	for _, v := range []struct {
		val  *float64
		path string
	}{
		{e.Exposure, "/basicCorrection/tone/exposure"},
		{e.Contrast, "/basicCorrection/tone/contrast"},
		{e.Saturation, "/basicCorrection/saturation"},
		{e.Temperature, "/basicCorrection/whiteBalance/temperature"},
		{e.Intensity, "/creative/lookIntensity"},
	} {
		if v.val != nil {
			b.set(fl.name, fx+v.path, *v.val)
			b.check(Check{Kind: "property", Stage: s.ID, What: "the color grade sets " + v.path[1:], Layer: fl.name, Path: fx + v.path, Time: s.Start, Want: []float64{*v.val}, Tol: 1e-3})
		}
	}
}

// generic applies any effect the editor has, by name, with static parameters and keyframes.
// Parameter names are the effect's own property paths (as get_layer lists them, without the
// effects/#n prefix); the editor rejects names it doesn't have.
func (b *builder) generic(s editplan.Stage, fl footageLayer, e editplan.Effect) {
	fx := b.applyEffect(fl.name, e.Name)
	for _, k := range sortedKeys(e.Params) {
		b.set(fl.name, fx+"/"+k, e.Params[k])
		if v, ok := number(e.Params[k]); ok {
			b.check(Check{Kind: "property", Stage: s.ID, What: fmt.Sprintf("%s sets %s", e.Name, k), Layer: fl.name, Path: fx + "/" + k, Time: s.Start, Want: []float64{v}, Tol: 1e-3})
		}
	}
	for _, k := range e.Keys {
		t := s.Start + k.At
		b.key(fl.name, fx+"/"+k.Param, t, k.Value)
		if v, ok := number(k.Value); ok {
			b.check(Check{Kind: "property", Stage: s.ID, What: fmt.Sprintf("%s key on %s", e.Name, k.Param), Layer: fl.name, Path: fx + "/" + k.Param, Time: t, Want: []float64{v}, Tol: 1e-3})
		}
	}
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case bool:
		if n {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func orDefault(v, def float64) float64 {
	if v > 0 {
		return v
	}
	return def
}
