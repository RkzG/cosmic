package translate

import (
	"fmt"
	"math"

	"github.com/RkzG/cosmic/ai-service/editplan"
)

func (b *builder) stage(i int) error {
	s := b.plan.Stages[i]
	src, ok := b.src[s.Footage.Clip]
	if !ok {
		return fmt.Errorf("stage %s: clip %q was not imported", s.ID, s.Footage.Clip)
	}
	overlap := 0.0 // a crossfade shows this stage's clip before the stage starts
	var prev *editplan.Stage
	if i > 0 {
		prev = &b.plan.Stages[i-1]
		if t := prev.TransitionOut; t != nil && t.Type == "crossfade" {
			overlap = editplan.TransitionDuration(t)
		}
	}
	ramp := speedRamp(s)
	if need := s.Footage.In + sourceSpan(s.Length(), ramp); need > src.Duration+b.frame() {
		return fmt.Errorf("stage %s: needs the clip %q up to %.2f s, but it is %.2f s long", s.ID, s.Footage.Clip, need, src.Duration)
	}
	if s.Locked {
		b.note("stage %s is locked: a new project is built from the whole plan, so locking has no effect yet (it protects a stage from AI changes once stages are edited in place)", s.ID)
	}

	layer := layerName(s.ID, "footage")
	layerStart := b.snap(s.Start - s.Footage.In)
	b.add("layer.addItem", map[string]any{"item": src.Item, "time": layerStart, "in": b.snap(s.Start - overlap), "out": b.snap(s.End), "index": 1})
	b.add("layer.settings", map[string]any{"layer": "#1", "name": layer})
	scale := fitScale(s.Footage.Fit, src, b.plan.Canvas)
	b.set(layer, "transform/scale", []float64{scale, scale})
	b.check(Check{Kind: "layer", Stage: s.ID, What: "the clip is on screen for the stage", Layer: layer, In: s.Start - overlap, Out: s.End})
	b.check(Check{Kind: "frame", Stage: s.ID, What: "the stage shows its clip", Frame: "not_black", Time: s.Start + s.Length()/2})

	fl := footageLayer{name: layer, start: layerStart, scale: scale}
	if overlap > 0 {
		b.crossfadeIn(s, layer, overlap)
	}
	if prev != nil && prev.TransitionOut != nil && prev.TransitionOut.Type == "whip" {
		b.whipIn(s, fl, editplan.TransitionDuration(prev.TransitionOut))
	}
	for n, e := range s.Effects {
		if err := b.effect(s, fl, n, e); err != nil {
			return err
		}
	}
	if s.TransitionOut != nil && s.TransitionOut.Type == "whip" {
		b.whipOut(s, fl, editplan.TransitionDuration(s.TransitionOut))
	}
	for n, t := range s.Text {
		b.text(s, n, t)
	}
	return nil
}

// footageLayer is a stage's clip layer: its name, start (comp time of its layer time 0) and the
// scale that fits it to the canvas.
type footageLayer struct {
	name  string
	start float64
	scale float64
}

func fitScale(fit string, src Source, c editplan.Canvas) float64 {
	if src.Width <= 0 || src.Height <= 0 || fit == "none" {
		return 100
	}
	sx, sy := float64(c.Width)/src.Width, float64(c.Height)/src.Height
	if fit == "contain" {
		return 100 * math.Min(sx, sy)
	}
	return 100 * math.Max(sx, sy) // cover, the default
}

// crossfadeIn fades this stage's clip in over the previous one during the overlap.
func (b *builder) crossfadeIn(s editplan.Stage, layer string, d float64) {
	b.key(layer, "transform/opacity", s.Start-d, 0)
	b.key(layer, "transform/opacity", s.Start, 100)
	b.check(Check{Kind: "property", Stage: s.ID, What: "the crossfade is half way", Layer: layer, Path: "transform/opacity", Time: s.Start - d/2, Want: []float64{50}, Tol: 10})
	b.check(Check{Kind: "property", Stage: s.ID, What: "the clip is fully in after the crossfade", Layer: layer, Path: "transform/opacity", Time: s.Start, Want: []float64{100}, Tol: 0.5})
}

// whipOut slides the clip off to the left with a growing horizontal blur over the last half
// of the transition; whipIn slides the next clip in from the right as the blur clears.
func (b *builder) whipOut(s editplan.Stage, fl footageLayer, d float64) {
	c := b.center()
	w := float64(b.plan.Canvas.Width)
	t0, t1 := s.End-d/2, s.End
	b.key(fl.name, "transform/position", t0, []float64{c[0], c[1]})
	b.key(fl.name, "transform/position", t1, []float64{c[0] - w, c[1]})
	blur := b.applyEffect(fl.name, "Directional Blur")
	b.set(fl.name, blur+"/direction", 90)
	b.key(fl.name, blur+"/length", t0, 0)
	b.key(fl.name, blur+"/length", t1, whipBlur)
	b.check(Check{Kind: "property", Stage: s.ID, What: "the whip has moved the clip out", Layer: fl.name, Path: "transform/position", Time: t1, Want: []float64{c[0] - w, c[1]}, Tol: 1})
}

func (b *builder) whipIn(s editplan.Stage, fl footageLayer, d float64) {
	c := b.center()
	w := float64(b.plan.Canvas.Width)
	t0, t1 := s.Start, s.Start+d/2
	b.key(fl.name, "transform/position", t0, []float64{c[0] + w, c[1]})
	b.key(fl.name, "transform/position", t1, []float64{c[0], c[1]})
	blur := b.applyEffect(fl.name, "Directional Blur")
	b.set(fl.name, blur+"/direction", 90)
	b.key(fl.name, blur+"/length", t0, whipBlur)
	b.key(fl.name, blur+"/length", t1, 0)
	b.check(Check{Kind: "property", Stage: s.ID, What: "the whip has settled the clip", Layer: fl.name, Path: "transform/position", Time: t1, Want: []float64{c[0], c[1]}, Tol: 1})
}

// whipBlur is the Directional Blur length at the fastest point of a whip.
const whipBlur = 150

// flashOut adds the flash bridging stage i and the next: a full-frame solid that peaks at the
// cut. It runs after every stage so the solid sits above both clips.
func (b *builder) flashOut(i int) {
	s := b.plan.Stages[i]
	t := s.TransitionOut
	if t == nil || t.Type != "flash" {
		return
	}
	d := editplan.TransitionDuration(t)
	in, out := math.Max(0, s.End-d/2), math.Min(b.out.Duration, s.End+d/2)
	layer := layerName(s.ID, "flash-out")
	b.solid(layer, editplan.DefaultFlashColor, in, out)
	b.key(layer, "transform/opacity", in, 0)
	b.key(layer, "transform/opacity", s.End, 100)
	if out > s.End {
		b.key(layer, "transform/opacity", out, 0)
	}
	b.check(Check{Kind: "property", Stage: s.ID, What: "the flash peaks at the cut", Layer: layer, Path: "transform/opacity", Time: s.End, Want: []float64{100}, Tol: 0.5})
	if ref := in - b.frame(); ref >= 0 {
		b.check(Check{Kind: "frame", Stage: s.ID, What: "the flash brightens the cut", Frame: "brighter_than", Time: math.Min(s.End, b.out.Duration-b.frame()), Ref: ref})
	}
}

// solid adds a full-frame solid on top, shown from in to out (comp seconds).
func (b *builder) solid(layer, color string, in, out float64) {
	b.add("layer.newSolid", map[string]any{"name": layer, "color": color})
	b.add("layer.arrange", map[string]any{"layers": []string{layer}, "to": "front"})
	b.add("layer.timing", map[string]any{"layers": []string{layer}, "in": b.snap(in), "out": b.snap(out)})
	b.check(Check{Kind: "layer", What: "the solid is timed", Layer: layer, In: in, Out: out})
}

func (b *builder) text(s editplan.Stage, n int, t editplan.Text) {
	layer := layerName(s.ID, fmt.Sprintf("text-%d", n+1))
	in := s.Start + t.At
	out := s.End
	if t.Until != nil {
		out = s.Start + *t.Until
	}
	size := t.Size
	if size <= 0 {
		size = editplan.DefaultTextSize
	}
	fill := t.Fill
	if fill == "" {
		fill = editplan.DefaultTextFill
	}
	pos := b.center()
	if t.Position != nil {
		pos = *t.Position
	}
	params := map[string]any{"text": t.Content, "name": layer, "size": size, "fill": fill, "justify": "center", "position": []float64{pos[0], pos[1]}}
	if t.Font != "" {
		params["font"] = t.Font
	}
	b.add("layer.newText", params)
	b.add("layer.arrange", map[string]any{"layers": []string{layer}, "to": "front"})
	b.add("layer.timing", map[string]any{"layers": []string{layer}, "in": b.snap(in), "out": b.snap(out)})
	b.check(Check{Kind: "layer", Stage: s.ID, What: fmt.Sprintf("text %q is timed", t.Content), Layer: layer, In: in, Out: out})

	// Text layers start at comp time 0, so their layer time is comp time.
	settle := math.Min(in+0.25, out)
	if t.Style == "pop" {
		b.key(layer, "transform/scale", in, []float64{0, 0})
		b.key(layer, "transform/scale", in+(settle-in)*0.6, []float64{110, 110})
		b.key(layer, "transform/scale", settle, []float64{100, 100})
		b.ease(layer, "transform/scale", settle, 0)
		b.check(Check{Kind: "property", Stage: s.ID, What: fmt.Sprintf("text %q has popped in", t.Content), Layer: layer, Path: "transform/scale", Time: settle, Want: []float64{100, 100}, Tol: 0.5})
	}
	fadeIn := math.Min(in+0.15, out)
	b.key(layer, "transform/opacity", in, 0)
	b.key(layer, "transform/opacity", fadeIn, 100)
	b.check(Check{Kind: "property", Stage: s.ID, What: fmt.Sprintf("text %q is visible", t.Content), Layer: layer, Path: "transform/opacity", Time: fadeIn, Want: []float64{100}, Tol: 0.5})
}
