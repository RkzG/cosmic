// Package editor talks to the Cosmic editor. Commands are the editor's own engine commands
// (the ones its menus, CLI, control channel and MCP server run), sent through the MCP server
// of `cosmic-cli mcp`.
package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Step is one engine command with its parameters.
type Step struct {
	ID     string         `json:"id"`
	Params map[string]any `json:"params,omitempty"`
}

// Result is what one step of a batch returned.
type Result struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Editor runs commands and tools in one editor session.
type Editor interface {
	// Batch runs steps in order and stops at the first one that fails. The results cover every
	// step that ran; a step that failed is returned as a *StepError.
	Batch(ctx context.Context, steps []Step) ([]Result, error)
	// Tool calls an MCP tool and returns its JSON text reply.
	Tool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error)
	Close() error
}

// StepError is a batch step the editor refused.
type StepError struct {
	Index int
	Step  Step
	Msg   string
}

func (e *StepError) Error() string {
	params, _ := json.Marshal(e.Step.Params)
	return fmt.Sprintf("step %d (%s %s): %s", e.Index+1, e.Step.ID, params, e.Msg)
}

// ToolError is a tool call the editor answered with an error (MCP's isError). Text is its
// reply, which for command_batch still lists every step's result.
type ToolError struct {
	Tool string
	Text string
}

func (e *ToolError) Error() string { return e.Tool + ": " + e.Text }

// batchReply is command_batch's reply.
type batchReply struct {
	Completed int      `json:"completed"`
	Failed    int      `json:"failed"`
	Results   []Result `json:"results"`
}

// runBatch sends steps through the command_batch tool and turns the first failed step into a
// *StepError.
func runBatch(ctx context.Context, tool func(context.Context, string, map[string]any) (json.RawMessage, error), steps []Step) ([]Result, error) {
	if len(steps) == 0 {
		return nil, nil
	}
	raw, err := tool(ctx, "command_batch", map[string]any{"steps": steps})
	if err != nil {
		// A failed step marks the whole reply as an error, but the reply still lists each
		// step's result: read it to name the step.
		var te *ToolError
		if !errors.As(err, &te) || !json.Valid([]byte(te.Text)) {
			return nil, err
		}
		raw = json.RawMessage(te.Text)
	}
	var r batchReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("command_batch reply: %w", err)
	}
	for i, res := range r.Results {
		if !res.OK {
			if i >= len(steps) {
				return r.Results, fmt.Errorf("command_batch: step %d failed: %s", i+1, res.Error)
			}
			return r.Results, &StepError{Index: i, Step: steps[i], Msg: strings.TrimSpace(res.Error)}
		}
	}
	if len(r.Results) != len(steps) {
		return r.Results, fmt.Errorf("command_batch ran %d of %d steps", len(r.Results), len(steps))
	}
	return r.Results, nil
}
