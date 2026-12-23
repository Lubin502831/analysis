package llm

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

// Canonical IDs mirror utils/model/configs.ts, not aliases or provider routes.
var canonicalModelIDs = []string{ModelHaiku35, ModelHaiku45, ModelSonnet35V2,
	ModelSonnet37, ModelSonnet4, ModelSonnet45, ModelSonnet46,
	ModelOpus40, ModelOpus41, ModelOpus45, ModelOpus46}

func ValidateModelID(id string) error {
	if id == "" || len(id) > 512 || strings.IndexFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return fmt.Errorf("model must be a nonempty ID or alias without whitespace (up to 512 bytes)")
	}
	return nil
}

func ValidateModelOverrides(overrides map[string]string) error {
	seen := map[string]string{}
	for _, canonical := range canonicalModelIDs {
		value := overrides[canonical]
		if value == "" {
			continue
		} // TS ignores unknown keys and empty values.
		if err := ValidateModelID(value); err != nil {
			return fmt.Errorf("modelOverrides for %s: %w", canonical, err)
		}
		if prior := seen[value]; prior != "" && prior != canonical {
			return fmt.Errorf("modelOverrides maps multiple model capabilities to the same deployment")
		}
		seen[value] = canonical
	}
	return nil
}

// ResolveModel mirrors applyModelOverrides/parseUserSpecifiedModel. Settings
// map a canonical first-party ID to a deployment ID on the current endpoint.
// It is deliberately one lookup, not a chain of provider routes.
func ResolveModel(model string, overrides map[string]string, envs ...*runtimeenv.Environment) string {
	base := NormalizeModelStringForAPI(model)
	for _, canonical := range canonicalModelIDs {
		if overrides[canonical] != "" && base == overrides[canonical] {
			return model
		}
	}
	resolved := ParseUserSpecifiedModel(model, envs...)
	base = NormalizeModelStringForAPI(resolved)
	for _, canonical := range canonicalModelIDs {
		if base == canonical && overrides[canonical] != "" {
			return overrides[canonical] + oneMSuffixFor(Has1MContext(resolved, envs...))
		}
	}
	return resolved
}

// CapabilityModel is TS resolveOverriddenModel, preserving the context suffix.
func CapabilityModel(model string, overrides map[string]string, envs ...*runtimeenv.Environment) string {
	base := NormalizeModelStringForAPI(model)
	for _, canonical := range canonicalModelIDs {
		if overrides[canonical] != "" && base == overrides[canonical] {
			return canonical + oneMSuffixFor(Has1MContext(model, envs...))
		}
	}
	return model
}

// These are the firstParty branches of utils/thinking.ts. Unknown deployment
// IDs retain TS defaults; configured overrides recover their known family.
func ModelSupportsThinking(model string) bool {
	return !strings.Contains(CanonicalName(model), "claude-3-")
}
func ModelSupportsAdaptiveThinking(model string) bool {
	canonical := CanonicalName(model)
	if strings.Contains(canonical, "opus-4-6") || strings.Contains(canonical, "sonnet-4-6") {
		return true
	}
	return !strings.Contains(canonical, "opus") && !strings.Contains(canonical, "sonnet") && !strings.Contains(canonical, "haiku")
}

func RuntimeMainLoopModel(setting, model, permissionMode string, exceeds200k bool, overrides map[string]string, envs ...*runtimeenv.Environment) string {
	if setting == "opusplan" && permissionMode == "plan" && !exceeds200k {
		return ResolveModel(DefaultOpusModel(envs...), overrides, envs...)
	}
	if setting == "haiku" && permissionMode == "plan" {
		return ResolveModel(DefaultSonnetModel(envs...), overrides, envs...)
	}
	return model
}
