package apply

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"

	"github.com/RkzG/cosmic/ai-service/editor"
	"github.com/RkzG/cosmic/ai-service/translate"
)

// A frame is "black" below this mean luminance (0–1); a flash must raise the mean by at least
// brighterBy.
const (
	blackLuma  = 0.02
	brighterBy = 0.02
)

// verify runs every check against the open project and records the outcomes in r.
func verify(ctx context.Context, ed editor.Editor, checks []translate.Check, workDir string, r *Report) {
	layers, layersErr := compLayers(ctx, ed)
	luma := map[float64]float64{}
	frameLuma := func(t float64) (float64, error) {
		if v, ok := luma[t]; ok {
			return v, nil
		}
		v, err := renderLuma(ctx, ed, workDir, t)
		if err == nil {
			luma[t] = v
		}
		return v, err
	}
	for _, c := range checks {
		res := CheckResult{Stage: c.Stage, What: c.What}
		switch c.Kind {
		case "layer":
			res.Status, res.Detail = checkLayer(c, layers, layersErr)
		case "property":
			res.Status, res.Detail = checkProperty(ctx, ed, c)
		case "frame":
			if workDir == "" {
				res.Status, res.Detail = "skip", "no folder for verification frames"
				break
			}
			res.Status, res.Detail = checkFrame(c, frameLuma)
		default:
			res.Status, res.Detail = "fail", "unknown check kind "+c.Kind
		}
		switch res.Status {
		case "pass":
			r.Passed++
		case "fail":
			r.Failed++
		default:
			r.Skipped++
		}
		r.Checks = append(r.Checks, res)
	}
}

type layerTiming struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

func compLayers(ctx context.Context, ed editor.Editor) (map[string]layerTiming, error) {
	raw, err := ed.Tool(ctx, "get_comp", map[string]any{"comp": translate.CompName})
	if err != nil {
		return nil, err
	}
	var comp struct {
		Layers []struct {
			Name string  `json:"name"`
			In   float64 `json:"in"`
			Out  float64 `json:"out"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(raw, &comp); err != nil {
		return nil, err
	}
	out := map[string]layerTiming{}
	for _, l := range comp.Layers {
		out[l.Name] = layerTiming{In: l.In, Out: l.Out}
	}
	return out, nil
}

// frameTol is how far a layer's in or out point may be from the plan: the editor snaps layer
// times to whole frames.
const frameTol = 1.0 / 24

func checkLayer(c translate.Check, layers map[string]layerTiming, err error) (string, string) {
	if err != nil {
		return "fail", "reading the composition: " + err.Error()
	}
	l, ok := layers[c.Layer]
	if !ok {
		return "fail", fmt.Sprintf("layer %q is missing", c.Layer)
	}
	if math.Abs(l.In-c.In) > frameTol || math.Abs(l.Out-c.Out) > frameTol {
		return "fail", fmt.Sprintf("layer %q runs %.3f–%.3f, the plan says %.3f–%.3f", c.Layer, l.In, l.Out, c.In, c.Out)
	}
	return "pass", ""
}

func checkProperty(ctx context.Context, ed editor.Editor, c translate.Check) (string, string) {
	raw, err := ed.Tool(ctx, "get_property", map[string]any{"comp": translate.CompName, "layer": c.Layer, "path": c.Path, "time": c.Time})
	if err != nil {
		return "fail", err.Error()
	}
	var p struct {
		Value any `json:"value"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "fail", "unreadable property: " + err.Error()
	}
	got := numbers(p.Value)
	if len(got) < len(c.Want) {
		return "fail", fmt.Sprintf("%s %s at %.3f s is %v, the plan expects %v", c.Layer, c.Path, c.Time, p.Value, c.Want)
	}
	for i, w := range c.Want {
		if math.Abs(got[i]-w) > c.Tol {
			return "fail", fmt.Sprintf("%s %s at %.3f s is %v, the plan expects %v", c.Layer, c.Path, c.Time, got[:len(c.Want)], c.Want)
		}
	}
	return "pass", ""
}

// numbers flattens a property value (a number, a bool, or an array of numbers) to floats.
func numbers(v any) []float64 {
	switch x := v.(type) {
	case float64:
		return []float64{x}
	case bool:
		if x {
			return []float64{1}
		}
		return []float64{0}
	case []any:
		var out []float64
		for _, e := range x {
			if f, ok := e.(float64); ok {
				out = append(out, f)
			}
		}
		return out
	}
	return nil
}

func checkFrame(c translate.Check, luma func(float64) (float64, error)) (string, string) {
	at, err := luma(c.Time)
	if err != nil {
		return "fail", err.Error()
	}
	switch c.Frame {
	case "not_black":
		if at < blackLuma {
			return "fail", fmt.Sprintf("the frame at %.3f s is black (mean luminance %.3f)", c.Time, at)
		}
		return "pass", ""
	case "brighter_than":
		ref, err := luma(c.Ref)
		if err != nil {
			return "fail", err.Error()
		}
		if at < ref+brighterBy {
			return "fail", fmt.Sprintf("the frame at %.3f s (%.3f) is not brighter than at %.3f s (%.3f)", c.Time, at, c.Ref, ref)
		}
		return "pass", ""
	}
	return "fail", "unknown frame check " + c.Frame
}

// renderLuma renders the comp at t to a small PNG in workDir and returns its mean luminance.
func renderLuma(ctx context.Context, ed editor.Editor, workDir string, t float64) (float64, error) {
	path := filepath.Join(workDir, fmt.Sprintf("frame-%08.3f.png", t))
	if _, err := ed.Tool(ctx, "render_frame", map[string]any{"comp": translate.CompName, "time": t, "max_side": 256, "path": path, "inline": false}); err != nil {
		return 0, fmt.Errorf("rendering %.3f s: %w", t, err)
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return 0, fmt.Errorf("frame at %.3f s: %w", t, err)
	}
	return meanLuma(img), nil
}

func meanLuma(img image.Image) float64 {
	b := img.Bounds()
	if b.Empty() {
		return 0
	}
	var sum float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			sum += (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(bl)) / 0xffff
		}
	}
	return sum / float64(b.Dx()*b.Dy())
}
