package tools

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

// Keep dynamic MCP catalogs from growing a process-wide cache indefinitely.
// Resolved schemas are immutable; each Validate call has its own state.
var inputSchemas = struct {
	sync.Mutex
	entries map[[32]byte]*jsonschema.Resolved
}{entries: make(map[[32]byte]*jsonschema.Resolved)}

// ValidateInput checks the wire contract before tool-specific semantic checks.
// Run it again whenever a hook or permission callback replaces the input.
// Defaults remain the responsibility of the tool: JSON Schema's default is an
// annotation, and validation must not silently rewrite approved arguments.
func ValidateInput(tool Tool, input map[string]any) error {
	if err := ValidateInputSchema(tool, input); err != nil {
		return err
	}
	return tool.ValidateInput(input)
}

// ExecutionInputSchema describes fields a user interaction may supply after
// approval, such as the plan actually shown to the user. It does not change the
// model-facing contract or allow hooks to inject these private fields.
type ExecutionInputSchema interface {
	ExecutionInputSchema() json.RawMessage
}

func ValidateExecutionInput(tool Tool, input map[string]any) error {
	raw := tool.InputSchema()
	if approved, ok := tool.(ExecutionInputSchema); ok {
		raw = approved.ExecutionInputSchema()
	}
	if err := validateInputSchema(tool.Name(), raw, input); err != nil {
		return err
	}
	return tool.ValidateInput(input)
}

// ValidateInputSchema also lets mutating tools protect direct Call callers.
// It never loads remote references or includes argument values in errors (they
// can contain credentials or entire files).
func ValidateInputSchema(tool Tool, input map[string]any) error {
	return validateInputSchema(tool.Name(), tool.InputSchema(), input)
}

func validateInputSchema(name string, raw json.RawMessage, input map[string]any) error {
	if len(raw) == 0 {
		return nil // Base and internal tools may have no wire contract.
	}
	if len(raw) > 1<<20 {
		return fmt.Errorf("Input schema for %s exceeds the 1 MiB limit", name)
	}
	key := sha256.Sum256(raw)
	inputSchemas.Lock()
	resolved := inputSchemas.entries[key]
	inputSchemas.Unlock()
	if resolved == nil {
		var schema jsonschema.Schema
		if err := json.Unmarshal(raw, &schema); err != nil {
			return fmt.Errorf("Invalid input schema for %s", name)
		}
		var err error
		resolved, err = schema.Resolve(nil) // No loader: local references only.
		if err != nil {
			return fmt.Errorf("Invalid or unsupported input schema for %s; remote schema references are not loaded", name)
		}
		inputSchemas.Lock()
		if len(inputSchemas.entries) >= 128 {
			clear(inputSchemas.entries)
		}
		inputSchemas.entries[key] = resolved
		inputSchemas.Unlock()
	}
	if err := resolved.Validate(input); err != nil {
		return fmt.Errorf("Input validation failed for %s: arguments must match the tool's JSON schema (required fields, types and value limits)", name)
	}
	return nil
}
