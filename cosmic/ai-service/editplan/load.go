package editplan

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed editplan.schema.json
var schemaJSON []byte

// SchemaJSON is the Edit Plan's JSON Schema (draft 2020-12).
func SchemaJSON() []byte { return bytes.Clone(schemaJSON) }

// maxPlanBytes bounds what Load reads: a plan is a few kilobytes of JSON.
const maxPlanBytes = 4 << 20

var (
	compileOnce sync.Once
	compiled    *jsonschema.Schema
	compileErr  error
)

func schema() (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
		if err != nil {
			compileErr = fmt.Errorf("edit plan schema: %w", err)
			return
		}
		c := jsonschema.NewCompiler()
		if err := c.AddResource("editplan.schema.json", doc); err != nil {
			compileErr = fmt.Errorf("edit plan schema: %w", err)
			return
		}
		compiled, compileErr = c.Compile("editplan.schema.json")
	})
	return compiled, compileErr
}

// Load reads, validates and checks an Edit Plan file.
func Load(path string) (*Plan, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var buf bytes.Buffer
	n, err := buf.ReadFrom(io.LimitReader(f, maxPlanBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if n > maxPlanBytes {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, maxPlanBytes)
	}
	p, err := Parse(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// Parse validates data against the schema, decodes it and checks what the schema can't
// express (times inside their stage, stage order, clip references).
func Parse(data []byte) (*Plan, error) {
	s, err := schema()
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if err := s.Validate(doc); err != nil {
		return nil, schemaError(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Plan
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("decoding: %w", err)
	}
	if err := Check(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// schemaError keeps the schema library's message but drops its long first line, which only
// repeats the schema URL.
func schemaError(err error) error {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return fmt.Errorf("does not match the Edit Plan schema: %w", err)
	}
	msg := ve.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[i+1:]
	}
	return fmt.Errorf("does not match the Edit Plan schema:\n%s", msg)
}
