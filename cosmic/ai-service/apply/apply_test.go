package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RkzG/cosmic/ai-service/editor"
	"github.com/RkzG/cosmic/ai-service/editplan"
)

// session starts a headless editor confined to a temporary folder and the footage's folder.
// It needs COSMIC_CLI (a built cosmic-cli) and COSMIC_FOOTAGE (a video file, at least ~20 s
// long, to stand in for the examples' "Footage.mp4"); without them the test is skipped.
func session(t *testing.T) (editor.Editor, string, string) {
	t.Helper()
	cli, footage := os.Getenv("COSMIC_CLI"), os.Getenv("COSMIC_FOOTAGE")
	if cli == "" || footage == "" {
		t.Skip("set COSMIC_CLI to a cosmic-cli executable and COSMIC_FOOTAGE to a video file")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	ed, err := editor.StartMCP(ctx, editor.MCPOptions{CLI: cli, ReadRoots: []string{dir, filepath.Dir(footage)}, WriteRoots: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.Close() })
	return ed, dir, footage
}

func TestExamplesBuildAndPassTheirChecks(t *testing.T) {
	for _, ex := range []string{"hook-vertical.editplan.json", "smooth-landscape.editplan.json"} {
		t.Run(ex, func(t *testing.T) {
			ed, dir, footage := session(t)
			p, err := editplan.Load(filepath.Join("..", "examples", ex))
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "out.ecproj")
			r, err := Apply(context.Background(), ed, p, Options{Files: map[string]string{"main": footage}, Output: out, WorkDir: dir, Verify: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range r.Checks {
				if c.Status != "pass" {
					t.Errorf("[%s] %s: %s %s", c.Stage, c.What, c.Status, c.Detail)
				}
			}
			if r.Passed == 0 {
				t.Error("no checks ran")
			}
			if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
				t.Errorf("the project was not saved: %v", err)
			}
		})
	}
}

// A parameter the effect doesn't have fails the build with the parameters it does have.
func TestUnknownEffectParameterListsTheRealOnes(t *testing.T) {
	ed, dir, footage := session(t)
	p, err := editplan.Parse([]byte(`{"version":1,"canvas":{"width":320,"height":240,"fps":30},
		"footage":{"main":{"file":"x"}},
		"stages":[{"id":"a","start":0,"end":1,"footage":{"clip":"main"},
			"effects":[{"type":"effect","name":"Gaussian Blur","params":{"repeatEdgePixels":true}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Apply(context.Background(), ed, p, Options{Files: map[string]string{"main": footage}, Output: filepath.Join(dir, "x.ecproj")})
	if err == nil || !strings.Contains(err.Error(), "repeatEdge") || !strings.Contains(err.Error(), "blurriness") {
		t.Fatalf("want the error to list the effect's parameters, got %v", err)
	}
}
