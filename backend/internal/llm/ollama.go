package llm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Provider 服务商
const (
	ProviderOllama    = "ollama"    // 本地 Ollama(/api/chat)
	ProviderOpenAI    = "openai"    // OpenAI 兼容 API(/chat/completions、/models)
	ProviderAnthropic = "anthropic" // Anthropic 兼容 API(/v1/messages、/v1/models)
)

// Client LLM 客户端:按 provider 分发到 Ollama 或 OpenAI 兼容实现
type Client struct {
	Provider string
	BaseURL  string
	APIKey   string
	http     *http.Client
}

// New provider: ollama | openai(兼容);apiKey 仅 openai 类需要
func New(provider, baseURL, apiKey string) *Client {
	if provider == "" {
		provider = ProviderOllama
	}
	return &Client{
		Provider: provider,
		BaseURL:  strings.TrimRight(baseURL, "/"),
		APIKey:   apiKey,
		http:     &http.Client{Timeout: 10 * time.Minute},
	}
}

// Message 对话消息
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   bool      `json:"stream"`
	Format   string    `json:"format,omitempty"`
	Options  *Options  `json:"options,omitempty"`
}

// Options Ollama 模型参数
type Options struct {
	Temperature float64 `json:"temperature,omitempty"`
	NumCtx      int     `json:"num_ctx,omitempty"`
	NumPredict  int     `json:"num_predict,omitempty"` // 输出 token 上限,防长列表被默认值截断
}

// ModelInfo /api/tags 返回的模型条目
type ModelInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ListModels 列出可用模型
func (c *Client) ListModels() ([]ModelInfo, error) {
	switch c.Provider {
	case ProviderOpenAI:
		return c.openAIListModels()
	case ProviderAnthropic:
		return c.anthropicListModels()
	}
	return c.ollamaListModels()
}

// ollamaListModels 列出 Ollama 上可用模型
func (c *Client) ollamaListModels() ([]ModelInfo, error) {
	resp, err := c.http.Get(c.BaseURL + "/api/tags")
	if err != nil {
		return nil, fmt.Errorf("无法连接 Ollama(%s): %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	var out struct {
		Models []ModelInfo `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

// ChatStream 流式对话:按服务商分发
func (c *Client) ChatStream(model string, msgs []Message, opts *Options, onDelta func(string)) (string, error) {
	switch c.Provider {
	case ProviderOpenAI:
		return c.openAIChatStream(model, msgs, opts, onDelta)
	case ProviderAnthropic:
		return c.anthropicChatStream(model, msgs, opts, onDelta)
	}
	return c.ollamaChatStream(model, msgs, opts, onDelta)
}

// ollamaChatStream 流式对话:每个增量回调 onDelta(已剥离 qwen3 的 <think> 思考过程)
func (c *Client) ollamaChatStream(model string, msgs []Message, opts *Options, onDelta func(string)) (string, error) {
	if onDelta == nil {
		onDelta = func(string) {}
	}
	body, _ := json.Marshal(chatRequest{Model: model, Messages: msgs, Stream: true, Options: opts})
	resp, err := c.http.Post(c.BaseURL+"/api/chat", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("连接 Ollama 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("Ollama 返回 %d: %s", resp.StatusCode, string(b))
	}

	var full strings.Builder
	filter := &thinkFilter{}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var chunk struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Done bool `json:"done"`
		}
		if err := json.Unmarshal(line, &chunk); err != nil {
			continue
		}
		if chunk.Message.Content == "" {
			continue
		}
		full.WriteString(chunk.Message.Content)
		if clean := filter.Feed(chunk.Message.Content); clean != "" {
			onDelta(clean)
		}
	}
	if clean := filter.Flush(); clean != "" {
		onDelta(clean)
	}
	if err := sc.Err(); err != nil {
		return full.String(), err
	}
	return full.String(), nil
}

// ChatJSON 结构化输出(非流式),用于 AI 兜底解析
func (c *Client) ChatJSON(model string, msgs []Message, opts *Options) (string, error) {
	switch c.Provider {
	case ProviderOpenAI:
		return c.openAIChatJSON(model, msgs, opts)
	case ProviderAnthropic:
		return c.anthropicChatJSON(model, msgs, opts)
	}
	return c.ollamaChatJSON(model, msgs, opts)
}

// ollamaChatJSON 结构化输出(非流式,format=json)
func (c *Client) ollamaChatJSON(model string, msgs []Message, opts *Options) (string, error) {
	body, _ := json.Marshal(chatRequest{Model: model, Messages: msgs, Stream: false, Format: "json", Options: opts})
	resp, err := c.http.Post(c.BaseURL+"/api/chat", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("连接 Ollama 失败: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Ollama 返回 %d: %s", resp.StatusCode, string(b))
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return "", err
	}
	return StripThink(out.Message.Content), nil
}

// StripThink 去掉文本中的 <think>...</think> 段(qwen3 思考过程)
func StripThink(s string) string {
	for {
		i := strings.Index(s, "<think>")
		if i < 0 {
			break
		}
		j := strings.Index(s[i:], "</think>")
		if j < 0 {
			s = s[:i]
			break
		}
		s = s[:i] + s[i+j+len("</think>"):]
	}
	return strings.TrimSpace(s)
}

// thinkFilter 流式 <think> 剥离器:缓冲可能被截断的标签,并保证输出不切断多字节中文
type thinkFilter struct {
	inThink bool
	buf     string
}

func (f *thinkFilter) Feed(s string) string {
	f.buf += s
	var out strings.Builder
	for len(f.buf) > 0 {
		if !f.inThink {
			idx := strings.Index(f.buf, "<think>")
			if idx < 0 {
				keep := len("<think>") - 1 // 保留可能是残缺开标签的尾部
				out.WriteString(f.safeCutKeep(keep))
				break
			}
			out.WriteString(f.buf[:idx])
			f.buf = f.buf[idx+len("<think>"):]
			f.inThink = true
		} else {
			idx := strings.Index(f.buf, "</think>")
			if idx < 0 {
				keep := len("</think>") - 1
				f.safeDropHead(keep)
				break
			}
			f.buf = f.buf[idx+len("</think>"):]
			f.inThink = false
		}
	}
	return out.String()
}

// Flush 输出残余(不在思考块内才输出)
func (f *thinkFilter) Flush() string {
	if f.inThink {
		f.buf = ""
		return ""
	}
	s := f.buf
	f.buf = ""
	return s
}

// safeCutKeep 输出 buf 头部、仅保留尾部 keep 字节;切割点回退到 UTF-8 边界
func (f *thinkFilter) safeCutKeep(keep int) string {
	cut := len(f.buf) - keep
	if cut <= 0 {
		return ""
	}
	for cut > 0 && !utf8.RuneStart(f.buf[cut]) {
		cut--
	}
	if cut <= 0 {
		return ""
	}
	out := f.buf[:cut]
	f.buf = f.buf[cut:]
	return out
}

// safeDropHead 丢弃 buf 头部、仅保留尾部 keep 字节(思考块内,无需 UTF-8 边界)
func (f *thinkFilter) safeDropHead(keep int) {
	if len(f.buf) > keep {
		f.buf = f.buf[len(f.buf)-keep:]
	}
}
