package llm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Huiyicc/claudecode/sdk/auth"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/google/uuid"
	"github.com/zendev-sh/goai/provider"
	anthropic "github.com/zendev-sh/goai/provider/anthropic"
)

const defaultAPITimeout = 600 * time.Second

// ClientOptions configures authentication, endpoints, and headers
// (src/services/api/client.ts).
type ClientOptions struct {
	Environment    *runtimeenv.Environment
	APIKey         string
	AuthToken      string
	APIKeyHelper   *APIKeyHelper
	BaseURL        string
	SessionID      string
	Version        string
	HTTPClient     *http.Client
	CredentialDir  string
	ModelOverrides map[string]string
	// MaxBudgetUSD stops new requests once recorded estimated cost reaches
	// this amount. Zero disables the limit; in-flight requests may exceed it.
	MaxBudgetUSD float64
}

// Client builds per-request model handles and executes streaming calls.
type Client struct {
	opts      ClientOptions
	configErr error

	apiDurationMS atomic.Int64

	usageMu            sync.Mutex
	modelUsage         map[string]ModelUsage
	incompleteRequests int64
}

func NewClient(opts ClientOptions) *Client {
	opts.ModelOverrides = maps.Clone(opts.ModelOverrides)
	if opts.HTTPClient == nil {
		timeout := defaultAPITimeout
		if v := opts.Environment.Get("API_TIMEOUT_MS"); v != "" {
			if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
				timeout = time.Duration(parsed) * time.Millisecond
			}
		}
		opts.HTTPClient = &http.Client{Timeout: timeout}
	}
	if opts.BaseURL == "" {
		opts.BaseURL = opts.Environment.Get("ANTHROPIC_BASE_URL")
	}
	_, origin, err := auth.Endpoint(opts.BaseURL)
	if err == nil {
		opts.HTTPClient = auth.BindHTTPClient(opts.HTTPClient, origin)
	}
	return &Client{opts: opts, configErr: err}
}

func (c *Client) ModelForCapabilities(model string) string {
	return CapabilityModel(ResolveModel(model, c.opts.ModelOverrides, c.opts.Environment), c.opts.ModelOverrides, c.opts.Environment)
}

type resolvedAuth struct {
	APIKey, Bearer string
	Helper         bool
}
type resolvedAuthKey struct{}

func (c *Client) resolveAuth(ctx context.Context) (apiKey string, bearerToken string, err error) {
	if c.configErr != nil {
		return "", "", c.configErr
	}
	helperUsed := false
	bearerToken = c.opts.Environment.Get("ANTHROPIC_AUTH_TOKEN")
	if bearerToken == "" && c.opts.AuthToken != "" {
		bearerToken = c.opts.AuthToken
	}
	if bearerToken == "" && c.opts.APIKeyHelper != nil {
		value, err := c.opts.APIKeyHelper.Get(ctx)
		if err != nil {
			return "", "", err
		}
		bearerToken = value
		helperUsed = true
	}
	apiKey = c.opts.APIKey
	if apiKey == "" {
		apiKey = c.opts.Environment.Get("ANTHROPIC_API_KEY")
	}
	// TS getAnthropicApiKeyWithSource uses the helper's synchronous cache
	// after configureApiKeyHeaders has awaited the cold execution.
	if apiKey == "" && c.opts.APIKeyHelper != nil {
		apiKey = c.opts.APIKeyHelper.Cached()
		helperUsed = helperUsed || apiKey != ""
	}
	if apiKey == "" && c.opts.APIKeyHelper == nil && c.opts.CredentialDir != "" {
		cred, loadErr := (auth.Store{Dir: c.opts.CredentialDir}).Load(ctx, c.opts.BaseURL)
		if loadErr != nil && !errors.Is(loadErr, auth.ErrNotFound) {
			return "", "", loadErr
		}
		if loadErr == nil {
			if cred.Kind == auth.APIKey {
				apiKey = cred.Secret
			} else if bearerToken == "" {
				bearerToken = cred.Secret
			}
		}
	}
	if used, ok := ctx.Value(resolvedAuthKey{}).(*resolvedAuth); ok {
		*used = resolvedAuth{APIKey: apiKey, Bearer: bearerToken, Helper: helperUsed}
	}
	return apiKey, bearerToken, nil
}

func (c *Client) Validate() error {
	if c.configErr != nil {
		return c.configErr
	}
	if err := ValidateModelOverrides(c.opts.ModelOverrides); err != nil {
		return err
	}
	if c.opts.APIKey != "" && strings.ContainsAny(c.opts.APIKey, "\r\n") || c.opts.AuthToken != "" && strings.ContainsAny(c.opts.AuthToken, "\r\n") {
		return fmt.Errorf("credential contains an invalid HTTP header character")
	}
	return c.CheckBudget()
}

// defaultHeaders builds the per-client header set: x-app, User-Agent,
// session id, ANTHROPIC_CUSTOM_HEADERS entries.
func (c *Client) defaultHeaders() map[string]string {
	headers := map[string]string{
		"x-app": "cli",
	}
	if c.opts.Version != "" {
		headers["User-Agent"] = "claude-cli/" + c.opts.Version + " (external, cli)"
	}
	if c.opts.SessionID != "" {
		headers["X-Claude-Code-Session-Id"] = c.opts.SessionID
	}
	for name, value := range parseCustomHeaders(c.opts.Environment.Get("ANTHROPIC_CUSTOM_HEADERS")) {
		headers[name] = value
	}
	return headers
}

// parseCustomHeaders parses newline-separated "Name: Value" pairs.
func parseCustomHeaders(env string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(env, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		idx := strings.Index(line, ":")
		if idx == -1 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		if name == "" {
			continue
		}
		out[name] = strings.TrimSpace(line[idx+1:])
	}
	return out
}

// newModel constructs the goai model handle for one request. errorToolUseIDs
// lists tool_use ids whose results carry is_error; the body transformer
// re-attaches the flag because goai's message conversion drops it.
// serverTools are API-executed tool schemas spliced into the tools array
// (goai's ToolDefinition only models client tools).
func (c *Client) newModel(ctx context.Context, modelID string, errorToolUseIDs map[string]bool, serverTools []map[string]any, structuredResults ...map[string][]message.ContentBlock) (provider.LanguageModel, error) {
	apiKey, bearerToken, err := c.resolveAuth(ctx)
	if err != nil {
		return nil, err
	}

	headers := c.defaultHeaders()
	// Strict proxies reject unknown headers, so the request id is only sent
	// to the first-party API (no custom base URL).
	if c.opts.BaseURL == "" && c.opts.Environment.Get("ANTHROPIC_BASE_URL") == "" {
		headers["x-client-request-id"] = uuid.NewString()
	}

	httpClient := c.opts.HTTPClient
	if meter, ok := ctx.Value(requestMeterKey{}).(*requestMeter); ok {
		copy := *httpClient
		copy.Transport = meteredTransport{base: httpClient.Transport, meter: meter}
		httpClient = &copy
	}
	opts := []anthropic.Option{
		anthropic.WithHTTPClient(httpClient),
		anthropic.WithHeaders(headers),
		anthropic.WithSkipEnvResolve(),
		anthropic.WithBodyTransformer(func(body map[string]any) map[string]any {
			applyURLMedia(body)
			applyErrorToolResults(body, errorToolUseIDs)
			if len(structuredResults) > 0 {
				applyStructuredToolResults(body, structuredResults[0])
			}
			appendServerTools(body, serverTools)
			return body
		}),
	}
	if c.opts.BaseURL != "" {
		opts = append(opts, anthropic.WithBaseURL(c.opts.BaseURL))
	}
	// Both credential kinds may be configured simultaneously: x-api-key
	// plus an Authorization bearer (ANTHROPIC_AUTH_TOKEN / apiKeyHelper).
	switch {
	case bearerToken != "" && apiKey != "":
		opts = append(opts, anthropic.WithAPIKey(apiKey))
		headers["Authorization"] = "Bearer " + bearerToken
	case bearerToken != "":
		opts = append(opts, anthropic.WithAPIKey(bearerToken), anthropic.WithAuthMode(anthropic.AuthBearer))
	case apiKey != "":
		opts = append(opts, anthropic.WithAPIKey(apiKey))
	}
	return anthropic.Chat(modelID, opts...), nil
}

func applyStructuredToolResults(body map[string]any, results map[string][]message.ContentBlock) {
	if len(results) == 0 {
		return
	}
	for _, msg := range objectSlice(body["messages"]) {
		for _, block := range objectSlice(msg["content"]) {
			id, _ := block["tool_use_id"].(string)
			if block["type"] == message.BlockToolResult && len(results[id]) > 0 {
				block["content"] = results[id]
			}
		}
	}
}

// appendServerTools splices API-executed tool schemas into the serialized
// tools array, tolerating both pre- and post-marshal element shapes.
func appendServerTools(body map[string]any, serverTools []map[string]any) {
	if len(serverTools) == 0 {
		return
	}
	existing, ok := body["tools"].([]any)
	if !ok {
		if typed, ok := body["tools"].([]map[string]any); ok {
			existing = make([]any, len(typed))
			for i, tool := range typed {
				existing[i] = tool
			}
		} else {
			existing = []any{}
		}
	}
	for _, tool := range serverTools {
		existing = append(existing, tool)
	}
	body["tools"] = existing
}

// applyErrorToolResults walks the serialized body and marks tool_result
// blocks whose tool_use_id is in errorToolUseIDs.
func applyErrorToolResults(body map[string]any, errorToolUseIDs map[string]bool) {
	if len(errorToolUseIDs) == 0 {
		return
	}
	for _, msg := range objectSlice(body["messages"]) {
		for _, block := range objectSlice(msg["content"]) {
			if block["type"] != "tool_result" {
				continue
			}
			id, _ := block["tool_use_id"].(string)
			if errorToolUseIDs[id] {
				block["is_error"] = true
			}
		}
	}
}

// goai builds typed slices before JSON encoding; decoded fixtures use []any.
func objectSlice(value any) []map[string]any {
	switch value := value.(type) {
	case []map[string]any:
		return value
	case []any:
		out := make([]map[string]any, 0, len(value))
		for _, item := range value {
			if object, ok := item.(map[string]any); ok {
				out = append(out, object)
			}
		}
		return out
	default:
		return nil
	}
}
