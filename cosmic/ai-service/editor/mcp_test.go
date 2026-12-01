package editor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// startForTest starts a headless session confined to a temporary folder. It needs a built
// cosmic-cli in COSMIC_CLI and is skipped without one.
func startForTest(t *testing.T) (*MCP, string) {
	t.Helper()
	cli := os.Getenv("COSMIC_CLI")
	if cli == "" {
		t.Skip("COSMIC_CLI is not set to a cosmic-cli executable")
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	m, err := StartMCP(ctx, MCPOptions{CLI: cli, ReadRoots: []string{root}, WriteRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m, root
}

func TestMCPBatchRunsCommandsAndSaves(t *testing.T) {
	m, root := startForTest(t)
	ctx := context.Background()
	res, err := m.Batch(ctx, []Step{
		{ID: "comp.new", Params: map[string]any{"name": "Main", "width": 320, "height": 240, "frameRate": 30, "duration": 2}},
		{ID: "layer.newSolid", Params: map[string]any{"name": "bg", "color": "#336699"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("results: %d", len(res))
	}
	out := filepath.Join(root, "probe.ecproj")
	if _, err := m.Tool(ctx, "save_project", map[string]any{"path": out}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("saved project: %v", err)
	}
	raw, err := m.Tool(ctx, "get_comp", map[string]any{"comp": "Main"})
	if err != nil {
		t.Fatal(err)
	}
	var comp struct {
		Layers []struct{ Name string } `json:"layers"`
	}
	if err := json.Unmarshal(raw, &comp); err != nil || len(comp.Layers) != 1 || comp.Layers[0].Name != "bg" {
		t.Fatalf("comp: %s (%v)", raw, err)
	}
}

// A refused step stops the batch and says which step it was.
func TestMCPBatchReportsTheFailingStep(t *testing.T) {
	m, _ := startForTest(t)
	_, err := m.Batch(context.Background(), []Step{
		{ID: "comp.new", Params: map[string]any{"name": "Main", "width": 320, "height": 240, "frameRate": 30, "duration": 2}},
		{ID: "effect.apply", Params: map[string]any{"effect": "No Such Effect", "layers": []string{"nothing"}}},
	})
	var se *StepError
	if !errors.As(err, &se) || se.Index != 1 {
		t.Fatalf("want the second step to fail, got %v", err)
	}
}

// Paths outside the roots are refused by the server, not just by convention.
func TestMCPRefusesPathsOutsideTheRoots(t *testing.T) {
	m, _ := startForTest(t)
	outside := filepath.Join(t.TempDir(), "elsewhere.ecproj")
	if _, err := m.Tool(context.Background(), "save_project", map[string]any{"path": outside}); err == nil {
		t.Fatal("saving outside the write root was allowed")
	}
}
