package llm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAI 兼容实现:接口地址取自配置 api_base,请求 {api_base}/chat/completions、{api_base}/models

type openAIChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   bool      `json:"stream"`
	ResponseFormat *struct {
		Type string `json:"type"`
	} `json:"response_format,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
}

func (c *Client) openAIURL(path string) string { return c.BaseURL + path }

// openAIListModels GET /models;失败时返回空列表(不报错,页面上手动填写模型名)
func (c *Client) openAIListModels() ([]ModelInfo, error) {
	req, _ := http.NewRequest("GET", c.openAIURL("/models"), nil)
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil // 地址为空或不通
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return nil, nil
	}
	var data struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil || len(data.Data) == 0 {
		return nil, nil
	}
	out := make([]ModelInfo, 0, len(data.Data))
	for _, m := range data.Data {
		out = append(out, ModelInfo{Name: m.ID})
	}
	return out, nil
}

// openAIChatStream SSE 流式:data: {"choices":[{"delta":{"content":"..."}}]} ... data: [DONE]
// 思考型模型的 reasoning_content 为独立字段,不影响 content
func (c *Client) openAIChatStream(model string, msgs []Message, opts *Options, onDelta func(string)) (string, error) {
	if onDelta == nil {
		onDelta = func(string) {}
	}
	body, _ := json.Marshal(openAIChatRequest{
		Model: model, Messages: msgs, Stream: true,
		Temperature: optsTemp(opts), MaxTokens: optsPredict(opts),
	})
	req, _ := http.NewRequest("POST", c.openAIURL("/chat/completions"), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("连接 API 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("API 返回 %d: %s", resp.StatusCode, truncStr(string(b), 300))
	}

	var full strings.Builder
	filter := &thinkFilter{}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(line[5:])
		if string(payload) == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(payload, &chunk); err != nil {
			continue
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content == "" {
				continue
			}
			full.WriteString(ch.Delta.Content)
			if clean := filter.Feed(ch.Delta.Content); clean != "" {
				onDelta(clean)
			}
		}
	}
	if clean := filter.Flush(); clean != "" {
		onDelta(clean)
	}
	return full.String(), sc.Err()
}

// openAIChatJSON 非流式结构化输出;JSON 模式失败(部分模型不支持)时退回普通请求
func (c *Client) openAIChatJSON(model string, msgs []Message, opts *Options) (string, error) {
	jf := &struct {
		Type string `json:"type"`
	}{Type: "json_object"}
	body, _ := json.Marshal(openAIChatRequest{
		Model: model, Messages: msgs, Stream: false, ResponseFormat: jf,
		Temperature: optsTemp(opts), MaxTokens: optsPredict(opts),
	})
	req, _ := http.NewRequest("POST", c.openAIURL("/chat/completions"), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("连接 API 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// 部分模型不支持 response_format,去掉重试一次
		body, _ = json.Marshal(openAIChatRequest{
			Model: model, Messages: msgs, Stream: false,
			Temperature: optsTemp(opts), MaxTokens: optsPredict(opts),
		})
		req, _ = http.NewRequest("POST", c.openAIURL("/chat/completions"), bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
		resp2, err2 := c.http.Do(req)
		if err2 != nil {
			return "", err2
		}
		defer resp2.Body.Close()
		if resp2.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp2.Body)
			return "", fmt.Errorf("API 返回 %d: %s", resp2.StatusCode, truncStr(string(b), 300))
		}
		return c.decodeOpenAIContent(resp2.Body)
	}
	return c.decodeOpenAIContent(resp.Body)
}

func (c *Client) decodeOpenAIContent(r io.Reader) (string, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("API 未返回内容")
	}
	return StripThink(out.Choices[0].Message.Content), nil
}

func optsTemp(o *Options) float64 {
	if o != nil && o.Temperature > 0 {
		return o.Temperature
	}
	return 0.4
}

func optsPredict(o *Options) int {
	if o != nil && o.NumPredict > 0 {
		return o.NumPredict
	}
	return 8192
}

func truncStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
