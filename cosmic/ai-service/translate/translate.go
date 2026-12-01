// Package translate turns an Edit Plan into editor commands, plus the checks that prove the
// editor did what the plan asked.
//
// Every layer a stage creates is named "<stage id>/<role>" (footage, text-1, flash-1,
// flash-out…), so a layer in the timeline can always be traced back to its stage.
package translate

import (
	"fmt"
	"math"
	"sort"

	"github.com/RkzG/cosmic/ai-service/editor"
	"github.com/RkzG/cosmic/ai-service/editplan"
)

// CompName is the composition an Edit Plan builds.
const CompName = "Main"

// Source is an imported footage clip as the editor reports it.
type Source struct {
	Item     int
	Width    float64
	Height   float64
	Duration float64
}

// Check is something the built project must show. Kind "layer" checks a layer's in and out
// points, "property" a value at a comp time, "frame" a rendered frame.
type Check struct {
	Kind  string
	Stage string
	What  string

	Layer string
	// Path and Want: the property value at Time (comp seconds), each component within Tol.
	Path string
	Time float64
	Want []float64
	Tol  float64
	// In and Out: a layer's in and out points (comp seconds).
	In, Out float64

	// Frame: "not_black" (Time), or "brighter_than" (Time brighter than Ref).
	Frame string
	Ref   float64
}

// Build is the translated plan.
type Build struct {
	Steps    []editor.Step
	Checks   []Check
	Duration float64
	// Notes are parts of the plan this build accepts but does not act on (yet); they are
	// reported, not silently dropped.
	Notes []string
}

// Setup returns the steps that create the composition and import each clip, and the clip
// keys in the order of their file.import steps. files maps clip keys to absolute paths.
func Setup(p *editplan.Plan, files map[string]string) ([]editor.Step, []string) {
	steps := []editor.Step{{ID: "comp.new", Params: map[string]any{
		"name": CompName, "width": p.Canvas.Width, "height": p.Canvas.Height,
		"frameRate": p.Canvas.FPS, "duration": Duration(p),
	}}}
	keys := make([]string, 0, len(p.Footage))
	for _, k := range sortedKeys(p.Footage) {
		steps = append(steps, editor.Step{ID: "file.import", Params: map[string]any{"paths": []string{files[k]}}})
		keys = append(keys, k)
	}
	return steps, keys
}

// Duration is the composition's length: the end of the last stage.
func Duration(p *editplan.Plan) float64 {
	end := 0.0
	for _, s := range p.Stages {
		end = max(end, s.End)
	}
	return end
}

// Translate builds the editor steps for every stage. sources maps clip keys to the imported
// clips. It fails when a stage asks for more footage than its clip has.
func Translate(p *editplan.Plan, sources map[string]Source) (*Build, error) {
	b := &builder{plan: p, src: sources, effects: map[string]int{}, out: &Build{Duration: Duration(p)}}
	for i := range p.Stages {
		if err := b.stage(i); err != nil {
			return nil, err
		}
	}
	// Flash transitions go last, so they sit above both stages they bridge.
	for i := range p.Stages {
		b.flashOut(i)
	}
	return b.out, nil
}

type builder struct {
	plan    *editplan.Plan
	src     map[string]Source
	effects map[string]int // effects applied so far per layer, for effects/#n paths
	out     *Build
}

func (b *builder) add(id string, params map[string]any) {
	b.out.Steps = append(b.out.Steps, editor.Step{ID: id, Params: params})
}

// check records c with its times on the frame grid the editor uses.
func (b *builder) check(c Check) {
	c.Time, c.Ref, c.In, c.Out = b.snap(c.Time), b.snap(c.Ref), b.snap(c.In), b.snap(c.Out)
	b.out.Checks = append(b.out.Checks, c)
}

// snap rounds a comp time to a whole frame. The editor snaps layer and keyframe times to frames,
// so steps and checks use the snapped times: a key the plan puts at 0.5575 s lands on 0.5667 s
// at 30 fps, and checking at 0.5575 s would read a value between two keys.
func (b *builder) snap(t float64) float64 {
	f := b.plan.Canvas.FPS
	return math.Round(t*f) / f
}

func (b *builder) note(format string, args ...any) {
	b.out.Notes = append(b.out.Notes, fmt.Sprintf(format, args...))
}

// applyEffect applies an effect to layer and returns its effects/#n path.
func (b *builder) applyEffect(layer, effect string) string {
	b.add("effect.apply", map[string]any{"effect": effect, "layers": []string{layer}})
	b.effects[layer]++
	return fmt.Sprintf("effects/#%d", b.effects[layer])
}

// key adds a keyframe at comp time t (snapped to a frame).
func (b *builder) key(layer, path string, t float64, value any) {
	b.add("prop.addKey", map[string]any{"layer": layer, "path": path, "time": b.snap(t), "timeBase": "comp", "value": value})
}

// ease gives the keyframe at comp time t an ease on both sides. layerStart (a snapped comp time)
// converts to the layer time keys.setEase takes.
func (b *builder) ease(layer, path string, t, layerStart float64) {
	for _, side := range []string{"in", "out"} {
		b.add("keys.setEase", map[string]any{"layer": layer, "path": path, "time": b.snap(t) - layerStart, "side": side, "speed": 0, "influence": 50})
	}
}

func (b *builder) set(layer, path string, value any) {
	b.add("prop.set", map[string]any{"layer": layer, "path": path, "value": value})
}

func (b *builder) center() [2]float64 {
	return [2]float64{float64(b.plan.Canvas.Width) / 2, float64(b.plan.Canvas.Height) / 2}
}

func (b *builder) frame() float64 { return 1 / b.plan.Canvas.FPS }

func layerName(stage, role string) string { return stage + "/" + role }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
