// Package apply builds an Edit Plan in an editor session and checks the result: it creates the
// composition, imports the footage, runs the translated steps, saves the project and verifies
// every check the translation produced.
package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/RkzG/cosmic/ai-service/editor"
	"github.com/RkzG/cosmic/ai-service/editplan"
	"github.com/RkzG/cosmic/ai-service/translate"
)

// Options for Apply.
type Options struct {
	// Files maps each footage clip key to its absolute path (inside the session's read roots).
	Files map[string]string
	// Output is the .ecproj to save (inside a write root).
	Output string
	// WorkDir holds verification frames (inside a write root). Empty skips frame checks.
	WorkDir string
	// Verify runs the checks after saving.
	Verify bool
}

// Report is what Apply did and found.
type Report struct {
	Plan    string        `json:"plan"`
	Output  string        `json:"output"`
	Steps   int           `json:"steps"`
	Notes   []string      `json:"notes,omitempty"`
	Checks  []CheckResult `json:"checks,omitempty"`
	Passed  int           `json:"passed"`
	Failed  int           `json:"failed"`
	Skipped int           `json:"skipped"`
}

// CheckResult is one verification check's outcome.
type CheckResult struct {
	Stage  string `json:"stage,omitempty"`
	What   string `json:"what"`
	Status string `json:"status"` // pass, fail or skip
	Detail string `json:"detail,omitempty"`
}

// Apply builds p in the session ed.
func Apply(ctx context.Context, ed editor.Editor, p *editplan.Plan, o Options) (*Report, error) {
	setup, keys := translate.Setup(p, o.Files)
	res, err := ed.Batch(ctx, setup)
	if err != nil {
		return nil, fmt.Errorf("creating the composition and importing footage: %w", err)
	}
	sources, err := importedSources(ctx, ed, res[1:], keys)
	if err != nil {
		return nil, err
	}
	b, err := translate.Translate(p, sources)
	if err != nil {
		return nil, err
	}
	if _, err := ed.Batch(ctx, b.Steps); err != nil {
		return nil, explain(ctx, ed, err)
	}
	if _, err := ed.Tool(ctx, "save_project", map[string]any{"path": o.Output}); err != nil {
		return nil, fmt.Errorf("saving %s: %w", o.Output, err)
	}
	r := &Report{Plan: p.Name, Output: o.Output, Steps: len(setup) + len(b.Steps), Notes: b.Notes}
	if o.Verify {
		verify(ctx, ed, b.Checks, o.WorkDir, r)
	}
	return r, nil
}

// importedSources reads each imported clip's item id from its file.import result, then its size
// and duration from the project overview.
func importedSources(ctx context.Context, ed editor.Editor, imports []editor.Result, keys []string) (map[string]translate.Source, error) {
	ids := map[string]int{}
	for i, key := range keys {
		var r struct {
			Items  []int    `json:"items"`
			Errors []string `json:"errors"`
		}
		if i >= len(imports) || json.Unmarshal(imports[i].Result, &r) != nil {
			return nil, fmt.Errorf("footage %q: unreadable import result", key)
		}
		if len(r.Errors) > 0 || len(r.Items) != 1 {
			return nil, fmt.Errorf("footage %q: the editor imported %d items (errors: %s)", key, len(r.Items), strings.Join(r.Errors, "; "))
		}
		ids[key] = r.Items[0]
	}
	raw, err := ed.Tool(ctx, "get_project", nil)
	if err != nil {
		return nil, err
	}
	var proj struct {
		Items []struct {
			ID       int        `json:"id"`
			Size     [2]float64 `json:"size"`
			Duration float64    `json:"duration"`
			Missing  bool       `json:"missing"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &proj); err != nil {
		return nil, fmt.Errorf("project overview: %w", err)
	}
	out := map[string]translate.Source{}
	for key, id := range ids {
		for _, it := range proj.Items {
			if it.ID != id {
				continue
			}
			if it.Missing {
				return nil, fmt.Errorf("footage %q: the editor can't read the file", key)
			}
			out[key] = translate.Source{Item: id, Width: it.Size[0], Height: it.Size[1], Duration: it.Duration}
		}
		if _, ok := out[key]; !ok {
			return nil, fmt.Errorf("footage %q: item %d is not in the project", key, id)
		}
	}
	return out, nil
}

// explain adds what the plan's author needs to an editor refusal: for an effect parameter the
// effect doesn't have, the parameters it does have.
func explain(ctx context.Context, ed editor.Editor, err error) error {
	var se *editor.StepError
	if !errors.As(err, &se) {
		return err
	}
	layer, _ := se.Step.Params["layer"].(string)
	path, _ := se.Step.Params["path"].(string)
	if layer == "" || !strings.HasPrefix(path, "effects/#") {
		return err
	}
	// "effects/#2/blurriness" → "effects/#2/"
	rest := path[len("effects/#"):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return err
	}
	prefix := path[:len("effects/#")+slash+1]
	raw, lerr := ed.Tool(ctx, "get_layer", map[string]any{"layer": layer, "flat": true})
	if lerr != nil {
		return err
	}
	var l struct {
		Properties []struct {
			Path string `json:"path"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &l) != nil {
		return err
	}
	var have []string
	for _, p := range l.Properties {
		if strings.HasPrefix(p.Path, prefix) {
			have = append(have, strings.TrimPrefix(p.Path, prefix))
		}
	}
	if len(have) == 0 {
		return err
	}
	return fmt.Errorf("%w\nthat effect's parameters are: %s", err, strings.Join(have, ", "))
}
