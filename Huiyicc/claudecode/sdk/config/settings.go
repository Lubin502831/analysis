package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/frontmatter"
)

// Setting sources in merge order; later sources override earlier ones
// (src/utils/settings/constants.ts).
const (
	SourceUser    = "userSettings"
	SourceProject = "projectSettings"
	SourceLocal   = "localSettings"
	SourceFlag    = "flagSettings"
	SourcePolicy  = "policySettings"
)

// Permissions mirrors the permissions section of settings.json.
type Permissions struct {
	Allow                        []string
	Deny                         []string
	Ask                          []string
	DefaultMode                  *string
	DisableBypassPermissionsMode *string
	AdditionalDirectories        []string

	additional map[string]any
}

func (p *Permissions) UnmarshalJSON(data []byte) error {
	var raw struct {
		Allow                        []string `json:"allow"`
		Deny                         []string `json:"deny"`
		Ask                          []string `json:"ask"`
		DefaultMode                  *string  `json:"defaultMode"`
		DisableBypassPermissionsMode *string  `json:"disableBypassPermissionsMode"`
		AdditionalDirectories        []string `json:"additionalDirectories"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Allow = raw.Allow
	p.Deny = raw.Deny
	p.Ask = raw.Ask
	p.DefaultMode = raw.DefaultMode
	p.DisableBypassPermissionsMode = raw.DisableBypassPermissionsMode
	p.AdditionalDirectories = raw.AdditionalDirectories

	additional, err := collectAdditionalMap(data, map[string]bool{
		"allow": true, "deny": true, "ask": true, "defaultMode": true,
		"disableBypassPermissionsMode": true, "additionalDirectories": true,
	})
	if err != nil {
		return err
	}
	p.additional = additional
	return nil
}

func (p Permissions) MarshalJSON() ([]byte, error) {
	obj := map[string]any{}
	if p.Allow != nil {
		obj["allow"] = p.Allow
	}
	if p.Deny != nil {
		obj["deny"] = p.Deny
	}
	if p.Ask != nil {
		obj["ask"] = p.Ask
	}
	if p.DefaultMode != nil {
		obj["defaultMode"] = *p.DefaultMode
	}
	if p.DisableBypassPermissionsMode != nil {
		obj["disableBypassPermissionsMode"] = *p.DisableBypassPermissionsMode
	}
	if p.AdditionalDirectories != nil {
		obj["additionalDirectories"] = p.AdditionalDirectories
	}
	for key, value := range p.additional {
		obj[key] = value
	}
	return json.Marshal(obj)
}

// Attribution customizes commit and PR attribution text.
type Attribution struct {
	Commit *string `json:"commit,omitempty"`
	PR     *string `json:"pr,omitempty"`
}

// Settings is the typed view of settings.json. Fields not modeled here ride
// along in additional so files round-trip losslessly.
type Settings struct {
	APIKeyHelper                      *string
	AWSAuthRefresh                    *string
	AWSCredentialExport               *string
	GCPAuthRefresh                    *string
	RespectGitignore                  *bool
	CleanupPeriodDays                 *int
	Env                               map[string]string
	Attribution                       *Attribution
	IncludeCoAuthoredBy               *bool
	IncludeGitInstructions            *bool
	Permissions                       *Permissions
	Model                             *string
	AvailableModels                   []string
	ModelOverrides                    map[string]string
	EnableAllProjectMcpServers        *bool
	EnabledMcpjsonServers             []string
	DisabledMcpjsonServers            []string
	DisableAllHooks                   *bool
	DefaultShell                      *string
	AllowManagedHooksOnly             *bool
	AllowedHttpHookUrls               []string
	HttpHookAllowedEnvVars            []string
	AllowManagedPermissionRulesOnly   *bool
	AllowManagedMcpServersOnly        *bool
	OutputStyle                       *string
	Language                          *string
	SpinnerTipsEnabled                *bool
	SpinnerVerbs                      []string
	SyntaxHighlightingDisabled        *bool
	PrefersReducedMotion              *bool
	AlwaysThinkingEnabled             *bool
	EffortLevel                       *string
	ShowThinkingSummaries             *bool
	SkipDangerousModePermissionPrompt *bool
	ClaudeMdExcludes                  []string
	Agent                             *string
	AutoUpdatesChannel                *string
	MinimumVersion                    *string
	SkipWebFetchPreflight             *bool

	additional map[string]any
}

// Additional returns members without typed fields, surviving round-trips
// through load and save.
func (s *Settings) Additional() map[string]any {
	return s.additional
}

func (s *Settings) UnmarshalJSON(data []byte) error {
	var raw struct {
		APIKeyHelper                      *string           `json:"apiKeyHelper"`
		AWSAuthRefresh                    *string           `json:"awsAuthRefresh"`
		AWSCredentialExport               *string           `json:"awsCredentialExport"`
		GCPAuthRefresh                    *string           `json:"gcpAuthRefresh"`
		RespectGitignore                  *bool             `json:"respectGitignore"`
		CleanupPeriodDays                 *int              `json:"cleanupPeriodDays"`
		Env                               map[string]any    `json:"env"`
		Attribution                       *Attribution      `json:"attribution"`
		IncludeCoAuthoredBy               *bool             `json:"includeCoAuthoredBy"`
		IncludeGitInstructions            *bool             `json:"includeGitInstructions"`
		Permissions                       *Permissions      `json:"permissions"`
		Model                             *string           `json:"model"`
		AvailableModels                   []string          `json:"availableModels"`
		ModelOverrides                    map[string]string `json:"modelOverrides"`
		EnableAllProjectMcpServers        *bool             `json:"enableAllProjectMcpServers"`
		EnabledMcpjsonServers             []string          `json:"enabledMcpjsonServers"`
		DisabledMcpjsonServers            []string          `json:"disabledMcpjsonServers"`
		DisableAllHooks                   *bool             `json:"disableAllHooks"`
		DefaultShell                      *string           `json:"defaultShell"`
		AllowManagedHooksOnly             *bool             `json:"allowManagedHooksOnly"`
		AllowedHttpHookUrls               []string          `json:"allowedHttpHookUrls"`
		HttpHookAllowedEnvVars            []string          `json:"httpHookAllowedEnvVars"`
		AllowManagedPermissionRulesOnly   *bool             `json:"allowManagedPermissionRulesOnly"`
		AllowManagedMcpServersOnly        *bool             `json:"allowManagedMcpServersOnly"`
		OutputStyle                       *string           `json:"outputStyle"`
		Language                          *string           `json:"language"`
		SpinnerTipsEnabled                *bool             `json:"spinnerTipsEnabled"`
		SpinnerVerbs                      []string          `json:"spinnerVerbs"`
		SyntaxHighlightingDisabled        *bool             `json:"syntaxHighlightingDisabled"`
		PrefersReducedMotion              *bool             `json:"prefersReducedMotion"`
		AlwaysThinkingEnabled             *bool             `json:"alwaysThinkingEnabled"`
		EffortLevel                       *string           `json:"effortLevel"`
		ShowThinkingSummaries             *bool             `json:"showThinkingSummaries"`
		SkipDangerousModePermissionPrompt *bool             `json:"skipDangerousModePermissionPrompt"`
		ClaudeMdExcludes                  []string          `json:"claudeMdExcludes"`
		Agent                             *string           `json:"agent"`
		AutoUpdatesChannel                *string           `json:"autoUpdatesChannel"`
		MinimumVersion                    *string           `json:"minimumVersion"`
		SkipWebFetchPreflight             *bool             `json:"skipWebFetchPreflight"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.APIKeyHelper = raw.APIKeyHelper
	s.AWSAuthRefresh = raw.AWSAuthRefresh
	s.AWSCredentialExport = raw.AWSCredentialExport
	s.GCPAuthRefresh = raw.GCPAuthRefresh
	s.RespectGitignore = raw.RespectGitignore
	s.CleanupPeriodDays = raw.CleanupPeriodDays
	s.Env = stringifyEnvValues(raw.Env)
	s.Attribution = raw.Attribution
	s.IncludeCoAuthoredBy = raw.IncludeCoAuthoredBy
	s.IncludeGitInstructions = raw.IncludeGitInstructions
	s.Permissions = raw.Permissions
	s.Model = raw.Model
	s.AvailableModels = raw.AvailableModels
	s.ModelOverrides = raw.ModelOverrides
	s.EnableAllProjectMcpServers = raw.EnableAllProjectMcpServers
	s.EnabledMcpjsonServers = raw.EnabledMcpjsonServers
	s.DisabledMcpjsonServers = raw.DisabledMcpjsonServers
	s.DisableAllHooks = raw.DisableAllHooks
	s.DefaultShell = raw.DefaultShell
	s.AllowManagedHooksOnly = raw.AllowManagedHooksOnly
	s.AllowedHttpHookUrls = raw.AllowedHttpHookUrls
	s.HttpHookAllowedEnvVars = raw.HttpHookAllowedEnvVars
	s.AllowManagedPermissionRulesOnly = raw.AllowManagedPermissionRulesOnly
	s.AllowManagedMcpServersOnly = raw.AllowManagedMcpServersOnly
	s.OutputStyle = raw.OutputStyle
	s.Language = raw.Language
	s.SpinnerTipsEnabled = raw.SpinnerTipsEnabled
	s.SpinnerVerbs = raw.SpinnerVerbs
	s.SyntaxHighlightingDisabled = raw.SyntaxHighlightingDisabled
	s.PrefersReducedMotion = raw.PrefersReducedMotion
	s.AlwaysThinkingEnabled = raw.AlwaysThinkingEnabled
	s.EffortLevel = raw.EffortLevel
	s.ShowThinkingSummaries = raw.ShowThinkingSummaries
	s.SkipDangerousModePermissionPrompt = raw.SkipDangerousModePermissionPrompt
	s.ClaudeMdExcludes = raw.ClaudeMdExcludes
	s.Agent = raw.Agent
	s.AutoUpdatesChannel = raw.AutoUpdatesChannel
	s.MinimumVersion = raw.MinimumVersion
	s.SkipWebFetchPreflight = raw.SkipWebFetchPreflight

	additional, err := collectAdditionalMap(data, map[string]bool{
		"apiKeyHelper": true, "awsAuthRefresh": true, "awsCredentialExport": true,
		"gcpAuthRefresh": true, "respectGitignore": true, "cleanupPeriodDays": true,
		"env": true, "attribution": true, "includeCoAuthoredBy": true,
		"includeGitInstructions": true, "permissions": true, "model": true,
		"modelOverrides": true, "availableModels": true, "enableAllProjectMcpServers": true,
		"enabledMcpjsonServers": true, "disabledMcpjsonServers": true,
		"disableAllHooks": true, "defaultShell": true, "allowManagedHooksOnly": true,
		"allowedHttpHookUrls": true, "httpHookAllowedEnvVars": true,
		"allowManagedPermissionRulesOnly": true, "allowManagedMcpServersOnly": true,
		"outputStyle": true, "language": true, "spinnerTipsEnabled": true,
		"spinnerVerbs": true, "syntaxHighlightingDisabled": true,
		"prefersReducedMotion": true, "alwaysThinkingEnabled": true,
		"effortLevel": true, "showThinkingSummaries": true,
		"skipDangerousModePermissionPrompt": true, "claudeMdExcludes": true,
		"agent": true, "autoUpdatesChannel": true, "minimumVersion": true,
		"skipWebFetchPreflight": true,
	})
	if err != nil {
		return err
	}
	s.additional = additional
	return nil
}

func (s Settings) MarshalJSON() ([]byte, error) {
	obj := map[string]any{}
	assign := func(key string, value any) {
		if value != nil {
			obj[key] = value
		}
	}
	assign("apiKeyHelper", s.APIKeyHelper)
	assign("awsAuthRefresh", s.AWSAuthRefresh)
	assign("awsCredentialExport", s.AWSCredentialExport)
	assign("gcpAuthRefresh", s.GCPAuthRefresh)
	assign("respectGitignore", s.RespectGitignore)
	assign("cleanupPeriodDays", s.CleanupPeriodDays)
	assign("env", s.Env)
	assign("attribution", s.Attribution)
	assign("includeCoAuthoredBy", s.IncludeCoAuthoredBy)
	assign("includeGitInstructions", s.IncludeGitInstructions)
	assign("permissions", s.Permissions)
	assign("model", s.Model)
	if s.AvailableModels != nil {
		obj["availableModels"] = s.AvailableModels
	}
	assign("modelOverrides", s.ModelOverrides)
	assign("enableAllProjectMcpServers", s.EnableAllProjectMcpServers)
	if s.EnabledMcpjsonServers != nil {
		obj["enabledMcpjsonServers"] = s.EnabledMcpjsonServers
	}
	if s.DisabledMcpjsonServers != nil {
		obj["disabledMcpjsonServers"] = s.DisabledMcpjsonServers
	}
	assign("disableAllHooks", s.DisableAllHooks)
	assign("defaultShell", s.DefaultShell)
	assign("allowManagedHooksOnly", s.AllowManagedHooksOnly)
	if s.AllowedHttpHookUrls != nil {
		obj["allowedHttpHookUrls"] = s.AllowedHttpHookUrls
	}
	if s.HttpHookAllowedEnvVars != nil {
		obj["httpHookAllowedEnvVars"] = s.HttpHookAllowedEnvVars
	}
	assign("allowManagedPermissionRulesOnly", s.AllowManagedPermissionRulesOnly)
	assign("allowManagedMcpServersOnly", s.AllowManagedMcpServersOnly)
	assign("outputStyle", s.OutputStyle)
	assign("language", s.Language)
	assign("spinnerTipsEnabled", s.SpinnerTipsEnabled)
	if s.SpinnerVerbs != nil {
		obj["spinnerVerbs"] = s.SpinnerVerbs
	}
	assign("syntaxHighlightingDisabled", s.SyntaxHighlightingDisabled)
	assign("prefersReducedMotion", s.PrefersReducedMotion)
	assign("alwaysThinkingEnabled", s.AlwaysThinkingEnabled)
	assign("effortLevel", s.EffortLevel)
	assign("showThinkingSummaries", s.ShowThinkingSummaries)
	assign("skipDangerousModePermissionPrompt", s.SkipDangerousModePermissionPrompt)
	if s.ClaudeMdExcludes != nil {
		obj["claudeMdExcludes"] = s.ClaudeMdExcludes
	}
	assign("agent", s.Agent)
	assign("autoUpdatesChannel", s.AutoUpdatesChannel)
	assign("minimumVersion", s.MinimumVersion)
	assign("skipWebFetchPreflight", s.SkipWebFetchPreflight)
	for key, value := range s.additional {
		obj[key] = value
	}
	return json.Marshal(obj)
}

func collectAdditionalMap(data []byte, known map[string]bool) (map[string]any, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	var additional map[string]any
	for key, value := range raw {
		if known[key] || key == "$schema" {
			continue
		}
		var v any
		if err := json.Unmarshal(value, &v); err != nil {
			return nil, err
		}
		if additional == nil {
			additional = map[string]any{}
		}
		additional[key] = v
	}
	return additional, nil
}

// ValidationError reports one problem found in a settings file.
type ValidationError struct {
	File    string
	Path    string
	Message string
}

func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s: %s", e.File, e.Path, e.Message)
}

// Loader resolves and merges settings files for one working directory.
type Loader struct {
	// Cwd is the project directory used for project/local sources.
	Cwd string
	// FlagSettingsPath is the --settings flag value.
	FlagSettingsPath string
	// SettingSources filters file sources, parsed from --setting-sources
	// ("user,project,local"). Only meaningful when SettingSourcesProvided is
	// true; merge order follows the user-specified order.
	SettingSources []string
	// SettingSourcesProvided reports whether --setting-sources was passed;
	// an explicitly empty value disables all three file sources.
	SettingSourcesProvided bool
	// ConfigDir and Home override the default config/home directories in
	// tests.
	ConfigDir string
	Home      string
	// ManagedDir overrides the managed settings directory in tests.
	ManagedDir     string
	remainingBytes *int
}

func (l *Loader) bounded() *Loader {
	copy := *l
	budget := 32 << 20
	copy.remainingBytes = &budget
	return &copy
}

func (l *Loader) configDir() string {
	if l.ConfigDir != "" {
		return l.ConfigDir
	}
	return ConfigDir()
}

func (l *Loader) managedDir() string {
	if l.ManagedDir != "" {
		return l.ManagedDir
	}
	return ManagedDir()
}

// enabledSources lists the enabled sources in merge order. Without
// --setting-sources the canonical order applies; with it, the user's order
// is preserved (later entries override earlier ones).
func (l *Loader) enabledSources() []string {
	if !l.SettingSourcesProvided {
		return []string{SourceUser, SourceProject, SourceLocal, SourceFlag, SourcePolicy}
	}
	sources := make([]string, 0, len(l.SettingSources)+2)
	for _, name := range l.SettingSources {
		switch name {
		case "user":
			sources = append(sources, SourceUser)
		case "project":
			sources = append(sources, SourceProject)
		case "local":
			sources = append(sources, SourceLocal)
		}
	}
	sources = append(sources, SourceFlag, SourcePolicy)
	return sources
}

func (l *Loader) sourcePath(source string) string {
	switch source {
	case SourceUser:
		return filepath.Join(l.configDir(), "settings.json")
	case SourceProject:
		return ProjectSettingsPath(l.Cwd)
	case SourceLocal:
		return LocalSettingsPath(l.Cwd)
	case SourceFlag:
		return l.FlagSettingsPath
	case SourcePolicy:
		return filepath.Join(l.managedDir(), "managed-settings.json")
	}
	return ""
}

// PermissionSource is one settings source's permissions section, loaded
// individually so permission rules keep their source attribution
// (getPermissionRulesForSource).
type PermissionSource struct {
	Allow                 []string
	Deny                  []string
	Ask                   []string
	AdditionalDirectories []string
	DefaultMode           string
}

// LoadPermissionSources loads each source's permissions section separately.
func (l *Loader) LoadPermissionSources() (map[string]PermissionSource, []ValidationError) {
	l = l.bounded()
	var errs []ValidationError
	out := map[string]PermissionSource{}
	for _, source := range l.enabledSources() {
		path := l.sourcePath(source)
		if path == "" {
			continue
		}
		data, err := l.parseFile(path)
		if err != nil {
			errs = append(errs, *err)
			continue
		}
		if data == nil {
			continue
		}
		rawPerms, ok := data["permissions"].(map[string]any)
		if !ok {
			continue
		}
		perms := PermissionSource{
			Allow:                 stringSliceField(rawPerms, "allow"),
			Deny:                  stringSliceField(rawPerms, "deny"),
			Ask:                   stringSliceField(rawPerms, "ask"),
			AdditionalDirectories: stringSliceField(rawPerms, "additionalDirectories"),
		}
		if mode, ok := rawPerms["defaultMode"].(string); ok {
			perms.DefaultMode = mode
		}
		out[source] = perms
	}
	return out, errs
}

func stringSliceField(data map[string]any, key string) []string {
	list, ok := data[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// parseFile reads one settings file; a missing file yields (nil, nil), an
// empty file yields an empty object, invalid JSON yields an error.
func (l *Loader) parseFile(path string) (map[string]any, *ValidationError) {
	if path == "" {
		return nil, nil
	}
	limit := MaxSettingsBytes
	if l.remainingBytes != nil && *l.remainingBytes < limit {
		limit = *l.remainingBytes
	}
	var content []byte
	var err error
	if path == l.FlagSettingsPath && strings.HasPrefix(strings.TrimSpace(path), "{") {
		if len(path) > limit {
			return nil, &ValidationError{File: "--settings", Message: "inline settings exceed the per-file or combined settings limit"}
		}
		content = []byte(path)
		path = "--settings"
	} else {
		content, err = readSettingsFile(path, limit)
	}
	if len(content) > MaxSettingsBytes {
		return nil, &ValidationError{File: path, Message: "settings exceed 8 MiB"}
	}
	if l.remainingBytes != nil {
		*l.remainingBytes -= len(content)
		if *l.remainingBytes < 0 {
			return nil, &ValidationError{File: path, Message: "settings sources exceed 32 MiB combined"}
		}
	}
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, &ValidationError{File: path, Message: err.Error()}
	}
	if len(strings.TrimSpace(string(content))) == 0 {
		return map[string]any{}, nil
	}
	var data map[string]any
	if err := json.Unmarshal(content, &data); err != nil {
		return nil, &ValidationError{File: path, Message: "invalid JSON: " + err.Error()}
	}
	if data == nil {
		data = map[string]any{}
	}
	return data, nil
}

// Load reads every enabled source and merges them in priority order.
func (l *Loader) Load() (*Settings, []ValidationError) {
	l = l.bounded()
	var errs []ValidationError
	merged := map[string]any{}
	seen := map[string]bool{}

	for _, source := range l.enabledSources() {
		if source == SourcePolicy {
			policy, policyErrs := l.loadPolicySettings()
			errs = append(errs, policyErrs...)
			if policy != nil {
				mergeMaps(merged, policy)
			}
			continue
		}
		path := l.sourcePath(source)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		data, err := l.parseFile(path)
		if err != nil {
			errs = append(errs, *err)
			continue
		}
		if data != nil {
			mergeMaps(merged, data)
		}
	}

	var settings Settings
	if len(merged) > 0 {
		encoded, err := json.Marshal(merged)
		if err != nil {
			errs = append(errs, ValidationError{Message: err.Error()})
			return &settings, errs
		}
		if err := json.Unmarshal(encoded, &settings); err != nil {
			errs = append(errs, ValidationError{Message: err.Error()})
		}
	}
	return &settings, errs
}

// LoadPolicy reads the managed source separately, including sorted drop-ins,
// for policy options that must not be enabled by user or project settings.
func (l *Loader) LoadPolicy() (*Settings, []ValidationError) {
	l = l.bounded()
	value, problems := l.loadPolicySettings()
	settings := &Settings{}
	raw, err := json.Marshal(value)
	if err == nil && value != nil {
		err = json.Unmarshal(raw, settings)
	}
	if err != nil {
		problems = append(problems, ValidationError{Message: err.Error()})
	}
	return settings, problems
}

func (l *Loader) loadPolicySettings() (map[string]any, []ValidationError) {
	var errs []ValidationError
	merged := map[string]any{}
	found := false

	base, baseErr := l.parseFile(filepath.Join(l.managedDir(), "managed-settings.json"))
	if baseErr != nil {
		errs = append(errs, *baseErr)
	} else if base != nil {
		mergeMaps(merged, base)
		found = true
	}

	dropInDir := filepath.Join(l.managedDir(), "managed-settings.d")
	entries, err := readManagedEntries(dropInDir)
	if err == nil {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() || entry.Name()[0] == '.' {
				continue
			}
			if filepath.Ext(entry.Name()) == ".json" {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			data, dataErr := l.parseFile(filepath.Join(dropInDir, name))
			if dataErr != nil {
				errs = append(errs, *dataErr)
				continue
			}
			if data != nil {
				mergeMaps(merged, data)
				found = true
			}
		}
	} else if !os.IsNotExist(err) {
		errs = append(errs, ValidationError{File: dropInDir, Message: err.Error()})
	}

	if !found {
		return nil, errs
	}
	return merged, errs
}

// mergeMaps applies lodash mergeWith semantics: nested objects merge
// recursively, arrays concatenate and deduplicate, everything else from src
// overwrites dst.
func mergeMaps(dst, src map[string]any) {
	for key, srcValue := range src {
		if srcValue == nil {
			dst[key] = nil
			continue
		}
		dstValue, exists := dst[key]
		if !exists {
			dst[key] = srcValue
			continue
		}
		srcMap, srcIsMap := srcValue.(map[string]any)
		dstMap, dstIsMap := dstValue.(map[string]any)
		if srcIsMap && dstIsMap {
			mergeMaps(dstMap, srcMap)
			continue
		}
		srcArr, srcIsArr := srcValue.([]any)
		dstArr, dstIsArr := dstValue.([]any)
		if srcIsArr && dstIsArr {
			dst[key] = mergeArrays(dstArr, srcArr)
			continue
		}
		dst[key] = srcValue
	}
}

// mergeArrays concatenates and deduplicates by deep equality.
func mergeArrays(dst, src []any) []any {
	out := make([]any, 0, len(dst)+len(src))
	out = append(out, dst...)
	for _, item := range src {
		duplicate := false
		for _, existing := range out {
			if reflect.DeepEqual(existing, item) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, item)
		}
	}
	return out
}

// ParseSettingSourcesFlag parses the --setting-sources value
// ("user,project,local"). An empty flag yields an empty selection (only
// policy and flag settings remain enabled).
func ParseSettingSourcesFlag(flag string) ([]string, error) {
	if flag == "" {
		return []string{}, nil
	}
	var result []string
	current := ""
	for _, char := range flag {
		if char == ',' {
			result = append(result, strings.TrimSpace(current))
			current = ""
			continue
		}
		current += string(char)
	}
	result = append(result, strings.TrimSpace(current))
	for _, name := range result {
		switch name {
		case "user", "project", "local":
		default:
			return nil, fmt.Errorf("Invalid setting source: %s. Valid options are: user, project, local", name)
		}
	}
	return result, nil
}

// ParsePathsField decodes a frontmatter paths value into glob patterns,
// stripping trailing /** and treating all-** as no restriction
// (src/utils/claudemd.ts parseFrontmatterPaths).
func ParsePathsField(raw any) []string {
	patterns := frontmatter.SplitPaths(raw)
	return normalizeMemoryPatterns(patterns)
}

func normalizeMemoryPatterns(patterns []string) []string {
	var out []string
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		if strings.HasSuffix(pattern, "/**") {
			pattern = pattern[:len(pattern)-3]
		}
		if pattern == "" {
			continue
		}
		out = append(out, pattern)
	}
	if len(out) == 0 {
		return nil
	}
	allMatchAll := true
	for _, pattern := range out {
		if pattern != "**" {
			allMatchAll = false
			break
		}
	}
	if allMatchAll {
		return nil
	}
	return out
}

// stringifyEnvValues tolerates non-string env values (settings files in the
// wild use JSON numbers); child-process environments stringify them.
func stringifyEnvValues(env map[string]any) map[string]string {
	if env == nil {
		return nil
	}
	out := make(map[string]string, len(env))
	for key, value := range env {
		switch typed := value.(type) {
		case string:
			out[key] = typed
		case bool:
			out[key] = fmt.Sprintf("%t", typed)
		case float64:
			if typed == float64(int64(typed)) {
				out[key] = fmt.Sprintf("%d", int64(typed))
			} else {
				out[key] = fmt.Sprintf("%g", typed)
			}
		case nil:
			continue
		default:
			encoded, err := json.Marshal(typed)
			if err == nil {
				out[key] = string(encoded)
			}
		}
	}
	return out
}
