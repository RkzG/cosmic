package editplan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExamplesLoad(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "examples", "*.editplan.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples found: %v", err)
	}
	for _, f := range files {
		if _, err := Load(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// minimal returns a valid one-stage plan with `stages` replaced, as JSON.
func minimal(stages string) []byte {
	return []byte(`{"version":1,"canvas":{"width":1080,"height":1920,"fps":30},
		"footage":{"main":{"file":"a.mp4"}},"stages":` + stages + `}`)
}

// Problems the schema can't see must name the stage they are in, so a plan's author (or the AI
// writing it) can find them.
func TestCheckNamesTheStage(t *testing.T) {
	cases := map[string]string{
		"end before start":       `[{"id":"a","start":2,"end":1,"footage":{"clip":"main"}}]`,
		"unknown clip":           `[{"id":"a","start":0,"end":1,"footage":{"clip":"other"}}]`,
		"effect after the stage": `[{"id":"a","start":0,"end":1,"footage":{"clip":"main"},"effects":[{"type":"zoom_punch","at":1.5}]}]`,
		"text past the stage":    `[{"id":"a","start":0,"end":1,"footage":{"clip":"main"},"text":[{"content":"x","at":0.5,"until":3}]}]`,
		"overlapping segments":   `[{"id":"a","start":0,"end":3,"footage":{"clip":"main"},"effects":[{"type":"speed_ramp","segments":[{"at":0,"until":2,"speed":0.5},{"at":1,"until":2.5,"speed":2}]}]}]`,
		"crossfade without next": `[{"id":"a","start":0,"end":1,"footage":{"clip":"main"},"transition_out":{"type":"crossfade"}}]`,
		"shake during a whip": `[{"id":"a","start":0,"end":2,"footage":{"clip":"main"},"effects":[{"type":"shake","at":1.7,"duration":0.3}],"transition_out":{"type":"whip","duration":0.4}},
			{"id":"b","start":2,"end":4,"footage":{"clip":"main","in":1}}]`,
	}
	for name, stages := range cases {
		_, err := Parse(minimal(stages))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "stage a") {
			t.Errorf("%s: the error does not name stage a: %v", name, err)
		}
	}
}

func TestCheckRejectsOverlapAndShortCrossfadeSource(t *testing.T) {
	overlap := `[{"id":"a","start":0,"end":2,"footage":{"clip":"main"}},{"id":"b","start":1,"end":3,"footage":{"clip":"main"}}]`
	if _, err := Parse(minimal(overlap)); err == nil || !strings.Contains(err.Error(), "stage b") {
		t.Errorf("overlapping stages: %v", err)
	}
	// The crossfade shows 0.5 s of b's clip before its in point, which starts at 0.2.
	short := `[{"id":"a","start":0,"end":2,"footage":{"clip":"main"},"transition_out":{"type":"crossfade","duration":0.5}},
		{"id":"b","start":2,"end":4,"footage":{"clip":"main","in":0.2}}]`
	if _, err := Parse(minimal(short)); err == nil || !strings.Contains(err.Error(), "stage b") {
		t.Errorf("crossfade before the in point: %v", err)
	}
}

func TestSchemaRejectsUnknownFieldsAndTypes(t *testing.T) {
	for name, stages := range map[string]string{
		"unknown effect type":   `[{"id":"a","start":0,"end":1,"footage":{"clip":"main"},"effects":[{"type":"teleport","at":0}]}]`,
		"field of another type": `[{"id":"a","start":0,"end":1,"footage":{"clip":"main"},"effects":[{"type":"zoom_punch","at":0,"look":"warm_film"}]}]`,
		"bad stage id":          `[{"id":"Stage One","start":0,"end":1,"footage":{"clip":"main"}}]`,
	} {
		if _, err := Parse(minimal(stages)); err == nil || !strings.Contains(err.Error(), "schema") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoadRefusesHugeFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.editplan.json")
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxPlanBytes+10)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("huge file: %v", err)
	}
}
