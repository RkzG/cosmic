package translate

import (
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RkzG/cosmic/ai-service/editplan"
)

func loadExample(t *testing.T, name string) *editplan.Plan {
	t.Helper()
	p, err := editplan.Load(filepath.Join("..", "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A 1920×1080 clip of 30 s, like the footage the examples were made with.
var landscape = map[string]Source{"main": {Item: 2, Width: 1920, Height: 1080, Duration: 30}}

func translateExample(t *testing.T, name string) (*editplan.Plan, *Build) {
	t.Helper()
	p := loadExample(t, name)
	b, err := Translate(p, landscape)
	if err != nil {
		t.Fatal(err)
	}
	return p, b
}

// Every layer a plan creates carries its stage's id, so timeline edits map back to stages.
func TestLayersAreNamedAfterTheirStage(t *testing.T) {
	for _, ex := range []string{"hook-vertical.editplan.json", "smooth-landscape.editplan.json"} {
		p, b := translateExample(t, ex)
		ids := map[string]bool{}
		for _, s := range p.Stages {
			ids[s.ID] = true
		}
		named := 0
		for _, st := range b.Steps {
			if st.ID != "layer.settings" && st.ID != "layer.newSolid" && st.ID != "layer.newText" {
				continue
			}
			name, _ := st.Params["name"].(string)
			stage, _, ok := strings.Cut(name, "/")
			if !ok || !ids[stage] {
				t.Errorf("%s: layer %q is not named after a stage", ex, name)
			}
			named++
		}
		if named < len(p.Stages) {
			t.Errorf("%s: %d named layers for %d stages", ex, named, len(p.Stages))
		}
	}
}

// The editor snaps keyframes to frames; the steps must already be on the grid, or the checks
// would read values between keys.
func TestKeysAndChecksAreOnFrames(t *testing.T) {
	p, b := translateExample(t, "hook-vertical.editplan.json")
	onFrame := func(t float64) bool {
		f := t * p.Canvas.FPS
		return math.Abs(f-math.Round(f)) < 1e-6
	}
	for _, st := range b.Steps {
		if st.ID != "prop.addKey" {
			continue
		}
		if tm := st.Params["time"].(float64); !onFrame(tm) {
			t.Errorf("key at %.6f s is between frames: %v", tm, st.Params)
		}
	}
	for _, c := range b.Checks {
		if (c.Kind == "property" || c.Kind == "frame") && !onFrame(c.Time) {
			t.Errorf("check %q at %.6f s is between frames", c.What, c.Time)
		}
	}
}

func TestCoverFillsAndContainFits(t *testing.T) {
	c := editplan.Canvas{Width: 1080, Height: 1920, FPS: 30}
	src := Source{Width: 1920, Height: 1080}
	cover, contain := fitScale("cover", src, c), fitScale("contain", src, c)
	if src.Width*cover/100 < float64(c.Width)-0.5 || src.Height*cover/100 < float64(c.Height)-0.5 {
		t.Errorf("cover %.2f%% leaves the canvas uncovered", cover)
	}
	if src.Width*contain/100 > float64(c.Width)+0.5 || src.Height*contain/100 > float64(c.Height)+0.5 {
		t.Errorf("contain %.2f%% overflows the canvas", contain)
	}
	if fitScale("", src, c) != cover {
		t.Error("cover is not the default fit")
	}
}

func TestZoomPunchPeaksAboveTheFit(t *testing.T) {
	_, b := translateExample(t, "hook-vertical.editplan.json")
	var peak, settle []float64
	for _, c := range b.Checks {
		switch c.What {
		case "the zoom punch peaks":
			peak = c.Want
		case "the zoom punch settles back":
			settle = c.Want
		}
	}
	if len(peak) == 0 || len(settle) == 0 || peak[0] <= settle[0] {
		t.Errorf("peak %v should be above the settled scale %v", peak, settle)
	}
}

// A stage that would play past the end of its clip is refused before anything runs.
func TestTranslateRefusesFootageBeyondTheClip(t *testing.T) {
	p := loadExample(t, "hook-vertical.editplan.json")
	short := map[string]Source{"main": {Item: 2, Width: 1920, Height: 1080, Duration: 10}}
	// The build (in 9 s) and payoff (in 15 s) stages both need more than 10 s of clip.
	if _, err := Translate(p, short); err == nil || !strings.Contains(err.Error(), "needs the clip") {
		t.Errorf("want a stage refused for running past the clip, got %v", err)
	}
}

func TestSlowSegmentsPlayLessOfTheClip(t *testing.T) {
	slow := []editplan.SpeedSegment{{At: 1, Until: 2, Speed: 0.5}}
	if span := sourceSpan(3, slow); span >= 3 {
		t.Errorf("a half-speed second should play less than 3 s of clip, got %g", span)
	}
	// The clip time keeps rising through the slow part, just more slowly.
	prev := sourceAt(0, 0, slow)
	for _, tm := range []float64{0.5, 1, 1.5, 2, 2.5} {
		now := sourceAt(0, tm, slow)
		if now <= prev {
			t.Errorf("clip time does not advance at %g: %g after %g", tm, now, prev)
		}
		prev = now
	}
	if end := sourceAt(4, 3, slow); math.Abs(end-(4+sourceSpan(3, slow))) > 1e-9 {
		t.Errorf("the ramp's last key (%g) disagrees with the span", end)
	}
}

// A flash between stages must sit above both clips: its solid comes after every clip layer.
func TestFlashTransitionIsAboveBothStages(t *testing.T) {
	_, b := translateExample(t, "hook-vertical.editplan.json")
	lastClip, flash := -1, -1
	for i, st := range b.Steps {
		if st.ID == "layer.addItem" {
			lastClip = i
		}
		if st.ID == "layer.newSolid" && st.Params["name"] == "hook/flash-out" {
			flash = i
		}
	}
	if flash < 0 || flash < lastClip {
		t.Errorf("flash solid at step %d, last clip layer at step %d", flash, lastClip)
	}
}

// Locking is accepted but can't act on a new project yet; the build says so instead of
// pretending.
func TestLockedStageIsReported(t *testing.T) {
	p := loadExample(t, "smooth-landscape.editplan.json")
	p.Stages[1].Locked = true
	b, err := Translate(p, landscape)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Notes) == 0 || !strings.Contains(strings.Join(b.Notes, " "), p.Stages[1].ID) {
		t.Errorf("no note about the locked stage: %v", b.Notes)
	}
}
