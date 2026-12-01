// Package editplan defines the Edit Plan: the high-level plan for one video (which clip, which
// effects and text, at which times, per stage) that the translator turns into editor commands.
// The .ecproj the editor saves stays the source of truth; the plan is the intent behind it.
//
// Times inside a stage (effect, text and speed-ramp times) are seconds from the stage's start,
// so a stage can move without rewriting its contents. Stage start and end are composition
// seconds.
package editplan

// Version is the Edit Plan format this package reads.
const Version = 1

// Plan is one Edit Plan file (*.editplan.json).
type Plan struct {
	Version      int                `json:"version"`
	Name         string             `json:"name,omitempty"`
	Canvas       Canvas             `json:"canvas"`
	Footage      map[string]Footage `json:"footage"`
	Music        *Music             `json:"music,omitempty"`
	Requirements []Requirement      `json:"requirements,omitempty"`
	Stages       []Stage            `json:"stages"`
}

// Canvas is the composition the plan builds.
type Canvas struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	FPS    float64 `json:"fps"`
}

// Footage is one source clip, referred to by its key in Plan.Footage.
type Footage struct {
	File string `json:"file"`
}

// Music is the soundtrack's timing. Phase 1 reads the beats for planning only; the audio file
// is not placed in the composition yet.
type Music struct {
	File  string    `json:"file,omitempty"`
	BPM   float64   `json:"bpm,omitempty"`
	Beats []float64 `json:"beats,omitempty"`
}

// Requirement is something the plan needs on this machine (a font, effect, plugin…) and whether
// it is available. Phase 2 fills these in; Phase 1 passes them through.
type Requirement struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Via    string `json:"via,omitempty"`
}

// Stage is the unit the user sees and prompts: a span of the video with its clip, effects,
// text and the transition into the next stage.
type Stage struct {
	ID            string      `json:"id"`
	Start         float64     `json:"start"`
	End           float64     `json:"end"`
	Intent        string      `json:"intent,omitempty"`
	Locked        bool        `json:"locked,omitempty"`
	Footage       StageClip   `json:"footage"`
	Effects       []Effect    `json:"effects,omitempty"`
	Text          []Text      `json:"text,omitempty"`
	TransitionOut *Transition `json:"transition_out,omitempty"`
}

// Length is the stage's duration in seconds.
func (s Stage) Length() float64 { return s.End - s.Start }

// StageClip is the part of a footage clip a stage shows.
type StageClip struct {
	Clip string  `json:"clip"`
	In   float64 `json:"in"`
	// Fit scales the clip to the canvas: "cover" (default: fill, cropping the overflow),
	// "contain" (whole clip visible) or "none" (original size).
	Fit string `json:"fit,omitempty"`
}

// Effect is one entry of a stage's effect list. Type selects which fields apply:
//
//   - zoom_punch: At, Scale, Duration
//   - shake: At, Duration, Amount, Frequency, Seed
//   - flash: At, Duration, Color
//   - speed_ramp: Segments
//   - color_grade: Look, Exposure, Contrast, Saturation, Temperature, Intensity
//   - effect: Name, Params, Keys (any effect the editor has, by name)
type Effect struct {
	Type string `json:"type"`

	At       float64 `json:"at,omitempty"`
	Duration float64 `json:"duration,omitempty"`

	Scale     float64 `json:"scale,omitempty"`
	Amount    float64 `json:"amount,omitempty"`
	Frequency float64 `json:"frequency,omitempty"`
	Seed      int64   `json:"seed,omitempty"`
	Color     string  `json:"color,omitempty"`

	Segments []SpeedSegment `json:"segments,omitempty"`

	Look        string   `json:"look,omitempty"`
	Exposure    *float64 `json:"exposure,omitempty"`
	Contrast    *float64 `json:"contrast,omitempty"`
	Saturation  *float64 `json:"saturation,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	Intensity   *float64 `json:"intensity,omitempty"`

	Name   string         `json:"name,omitempty"`
	Params map[string]any `json:"params,omitempty"`
	Keys   []ParamKey     `json:"keys,omitempty"`
}

// SpeedSegment plays the clip at Speed between At and Until (stage seconds); speed is 1
// elsewhere.
type SpeedSegment struct {
	At    float64 `json:"at"`
	Until float64 `json:"until"`
	Speed float64 `json:"speed"`
}

// ParamKey is a keyframe on one parameter of a generic effect.
type ParamKey struct {
	Param string  `json:"param"`
	At    float64 `json:"at"`
	Value any     `json:"value"`
}

// Text is a text layer shown in a stage.
type Text struct {
	Content  string      `json:"content"`
	At       float64     `json:"at"`
	Until    *float64    `json:"until,omitempty"`
	Style    string      `json:"style,omitempty"`
	Size     float64     `json:"size,omitempty"`
	Fill     string      `json:"fill,omitempty"`
	Font     string      `json:"font,omitempty"`
	Position *[2]float64 `json:"position,omitempty"`
}

// Transition is how a stage hands over to the next one.
type Transition struct {
	Type     string  `json:"type"`
	Duration float64 `json:"duration,omitempty"`
}
