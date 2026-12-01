// Command cosmic-editplan validates Edit Plans and builds them in the Cosmic editor.
//
//	cosmic-editplan validate PLAN.editplan.json
//	cosmic-editplan schema
//	cosmic-editplan apply PLAN.editplan.json -o OUT.ecproj [--render OUT.mp4] [flags]
//
// apply runs `cosmic-cli mcp` confined to automation roots: by default it may read only the
// folders holding the footage and the output, and write only the output's folder.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/RkzG/cosmic/ai-service/apply"
	"github.com/RkzG/cosmic/ai-service/editor"
	"github.com/RkzG/cosmic/ai-service/editplan"
	"github.com/RkzG/cosmic/ai-service/translate"
)

const usage = `usage:
  cosmic-editplan validate PLAN.editplan.json
  cosmic-editplan schema
  cosmic-editplan apply PLAN.editplan.json -o OUT.ecproj [--render OUT.mp4] [--cli PATH]
      [--footage-dir DIR] [--read-root DIR]... [--write-root DIR]... [--no-verify] [--report FILE]

exit status: 0 done (and every check passed), 1 error, 2 built but a check failed`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 1
	}
	var err error
	code := 0
	switch args[0] {
	case "validate":
		err = validate(args[1:])
	case "schema":
		_, err = os.Stdout.Write(editplan.SchemaJSON())
	case "apply":
		code, err = applyCmd(args[1:])
	case "-h", "--help", "help":
		fmt.Println(usage)
	default:
		err = fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cosmic-editplan:", err)
		return 1
	}
	return code
}

func validate(args []string) error {
	if len(args) != 1 {
		return errors.New("validate takes one plan file")
	}
	p, err := editplan.Load(args[0])
	if err != nil {
		return err
	}
	fmt.Printf("%s: valid (%d stages, %.2f s)\n", args[0], len(p.Stages), translate.Duration(p))
	return nil
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func applyCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	out := fs.String("o", "", "the .ecproj to write (required)")
	render := fs.String("render", "", "also render the composition to this video file")
	cli := fs.String("cli", os.Getenv("COSMIC_CLI"), "cosmic-cli executable (default $COSMIC_CLI, else cosmic-cli on PATH)")
	footageDir := fs.String("footage-dir", "", "folder relative footage paths start from (default: the plan's folder)")
	noVerify := fs.Bool("no-verify", false, "skip the checks after building")
	report := fs.String("report", "", "write the report as JSON to this file")
	timeout := fs.Duration("timeout", 10*time.Minute, "give up after this long")
	var readRoots, writeRoots multi
	fs.Var(&readRoots, "read-root", "folder the editor may read (repeatable; default: footage and output folders)")
	fs.Var(&writeRoots, "write-root", "folder the editor may write (repeatable; default: the output folder)")
	// The plan comes first; flags follow it.
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return 1, errors.New("apply takes the plan file first, then flags")
	}
	planPath := args[0]
	if err := fs.Parse(args[1:]); err != nil {
		return 1, err
	}
	if *out == "" {
		return 1, errors.New("-o OUT.ecproj is required")
	}
	if *cli == "" {
		*cli = "cosmic-cli"
	}
	p, err := editplan.Load(planPath)
	if err != nil {
		return 1, err
	}
	output, err := filepath.Abs(*out)
	if err != nil {
		return 1, err
	}
	base := *footageDir
	if base == "" {
		base = filepath.Dir(planPath)
	}
	files, err := footagePaths(p, base)
	if err != nil {
		return 1, err
	}
	outDir := filepath.Dir(output)
	if len(readRoots) == 0 {
		readRoots = append(readRoots, outDir)
		for _, f := range files {
			readRoots = append(readRoots, filepath.Dir(f))
		}
	}
	if len(writeRoots) == 0 {
		writeRoots = append(writeRoots, outDir)
	}
	workDir := ""
	if !*noVerify {
		workDir = strings.TrimSuffix(output, filepath.Ext(output)) + ".verify"
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return 1, err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	ed, err := editor.StartMCP(ctx, editor.MCPOptions{CLI: *cli, ReadRoots: unique(readRoots), WriteRoots: unique(writeRoots)})
	if err != nil {
		return 1, err
	}
	defer ed.Close()
	r, err := apply.Apply(ctx, ed, p, apply.Options{Files: files, Output: output, WorkDir: workDir, Verify: !*noVerify})
	if err != nil {
		return 1, err
	}
	printReport(r)
	if *report != "" {
		data, _ := json.MarshalIndent(r, "", "  ")
		if err := os.WriteFile(*report, append(data, '\n'), 0o644); err != nil {
			return 1, err
		}
	}
	if *render != "" {
		if err := renderVideo(ctx, *cli, output, *render); err != nil {
			return 1, err
		}
	}
	if r.Failed > 0 {
		return 2, nil
	}
	return 0, nil
}

// footagePaths resolves each clip's file to an absolute path, relative paths from base, and
// checks the file exists.
func footagePaths(p *editplan.Plan, base string) (map[string]string, error) {
	files := map[string]string{}
	for key, f := range p.Footage {
		path := f.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("footage %q: %w (relative paths start from %s; see --footage-dir)", key, err, base)
		}
		files[key] = abs
	}
	return files, nil
}

func unique(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			abs = d
		}
		key := strings.ToLower(abs)
		if !seen[key] {
			seen[key] = true
			out = append(out, abs)
		}
	}
	return out
}

func printReport(r *apply.Report) {
	fmt.Printf("built %s (%d editor steps)\n", r.Output, r.Steps)
	for _, n := range r.Notes {
		fmt.Println("note:", n)
	}
	for _, c := range r.Checks {
		if c.Status == "pass" {
			continue
		}
		stage := ""
		if c.Stage != "" {
			stage = "[" + c.Stage + "] "
		}
		fmt.Printf("%s: %s%s: %s\n", strings.ToUpper(c.Status), stage, c.What, c.Detail)
	}
	if len(r.Checks) > 0 {
		fmt.Printf("checks: %d passed, %d failed, %d skipped\n", r.Passed, r.Failed, r.Skipped)
	}
}

// renderVideo renders the saved project with `cosmic-cli render`.
func renderVideo(ctx context.Context, cli, project, out string) error {
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, cli, "render", "--project", project, "--comp", translate.CompName, "--out", abs)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rendering %s: %w", abs, err)
	}
	return nil
}
