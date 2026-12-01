package editor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// MCPOptions start an editor session through `cosmic-cli mcp`.
type MCPOptions struct {
	// CLI is the cosmic-cli executable.
	CLI string
	// ReadRoots and WriteRoots confine the session's file access (required: the MCP server
	// refuses to run without them, and so does this client).
	ReadRoots  []string
	WriteRoots []string
	// Bridge, when non-zero, drives a running editor started with `--control Bridge` instead of
	// a headless session.
	Bridge int
	// AutoSave keeps headless work recoverable (`--autosave`); ignored with Bridge.
	AutoSave bool
	// StartTimeout bounds the start-up handshake (default 60 s).
	StartTimeout time.Duration
}

// maxLine bounds one JSON-RPC message (a layer tree or project overview is far smaller).
const maxLine = 64 << 20

// MCP is an Editor backed by a `cosmic-cli mcp` child process speaking JSON-RPC over stdio.
type MCP struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *bufio.Reader
	stderr *tailBuffer

	mu     sync.Mutex
	nextID int64
	closed bool
}

// StartMCP starts the server and completes the MCP handshake.
func StartMCP(ctx context.Context, o MCPOptions) (*MCP, error) {
	if o.CLI == "" {
		return nil, errors.New("no cosmic-cli path given")
	}
	if len(o.ReadRoots) == 0 || len(o.WriteRoots) == 0 {
		return nil, errors.New("an automation read root and write root are required")
	}
	args := []string{"mcp"}
	if o.Bridge > 0 {
		args = append(args, "--bridge", fmt.Sprint(o.Bridge))
	} else if o.AutoSave {
		args = append(args, "--autosave")
	}
	for _, r := range o.ReadRoots {
		args = append(args, "--automation-read-root", r)
	}
	for _, w := range o.WriteRoots {
		args = append(args, "--automation-write-root", w)
	}
	cmd := exec.Command(o.CLI, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	m := &MCP{cmd: cmd, stdin: stdin, out: bufio.NewReaderSize(stdout, 1<<20), stderr: &tailBuffer{max: 16 << 10}}
	cmd.Stderr = m.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", o.CLI, err)
	}
	timeout := o.StartTimeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err = m.call(hctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "cosmic-ai-service", "version": "0.1"},
	})
	if err == nil {
		err = m.notify("notifications/initialized")
	}
	if err != nil {
		m.Close()
		return nil, fmt.Errorf("MCP handshake: %w", err)
	}
	return m, nil
}

// Batch implements Editor.
func (m *MCP) Batch(ctx context.Context, steps []Step) ([]Result, error) {
	return runBatch(ctx, m.Tool, steps)
}

// Tool implements Editor: tools/call, returning the reply's text content. A tool error (the
// reply's isError) is returned as an error carrying that text.
func (m *MCP) Tool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{} // the server wants an object, not null
	}
	raw, err := m.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s reply: %w", name, err)
	}
	var text string
	for _, c := range r.Content {
		if c.Type == "text" {
			text = c.Text
			break
		}
	}
	if r.IsError {
		return nil, &ToolError{Tool: name, Text: text}
	}
	if text == "" {
		return json.RawMessage("null"), nil
	}
	if !json.Valid([]byte(text)) {
		// Some tools answer in prose; hand it back as a JSON string.
		quoted, _ := json.Marshal(text)
		return quoted, nil
	}
	return json.RawMessage(text), nil
}

// Close ends the session: closing stdin lets the server exit; it is killed if it doesn't.
func (m *MCP) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	_ = m.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- m.cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		_ = m.cmd.Process.Kill()
		return <-done
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	ID     *int64          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// call sends one request and waits for its reply, skipping notifications and replies to
// other ids. A call that outlives ctx kills the server: its reply could still arrive and
// would be read as the answer to a later call.
func (m *MCP) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("the editor session is closed")
	}
	m.nextID++
	id := m.nextID
	msg, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	type outcome struct {
		raw json.RawMessage
		err error
	}
	got := make(chan outcome, 1)
	go func() {
		if _, err := m.stdin.Write(append(msg, '\n')); err != nil {
			got <- outcome{err: m.withStderr(fmt.Errorf("sending %s: %w", method, err))}
			return
		}
		for {
			line, err := readLine(m.out)
			if err != nil {
				got <- outcome{err: m.withStderr(fmt.Errorf("reading the reply to %s: %w", method, err))}
				return
			}
			var r rpcReply
			if json.Unmarshal(line, &r) != nil || r.ID == nil || *r.ID != id {
				continue
			}
			if r.Error != nil {
				got <- outcome{err: fmt.Errorf("%s: %s (code %d)", method, r.Error.Message, r.Error.Code)}
				return
			}
			got <- outcome{raw: r.Result}
			return
		}
	}()
	select {
	case o := <-got:
		return o.raw, o.err
	case <-ctx.Done():
		m.closed = true
		_ = m.cmd.Process.Kill()
		return nil, fmt.Errorf("%s: %w (the editor session was stopped)", method, ctx.Err())
	}
}

func (m *MCP) notify(method string) error {
	msg, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if err != nil {
		return err
	}
	_, err = m.stdin.Write(append(msg, '\n'))
	return err
}

func (m *MCP) withStderr(err error) error {
	if tail := bytes.TrimSpace(m.stderr.Bytes()); len(tail) > 0 {
		return fmt.Errorf("%w; cosmic-cli said: %s", err, tail)
	}
	return err
}

// readLine reads one newline-terminated message, refusing one longer than maxLine.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > maxLine {
			return nil, fmt.Errorf("a message longer than %d bytes", maxLine)
		}
		if err == nil {
			return line, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return bytes.Clone(t.buf)
}
