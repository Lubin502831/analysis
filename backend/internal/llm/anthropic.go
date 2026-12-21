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

// Anthropic 协议实现:接口地址取自配置 api_base,请求 {api_base}/v1/messages、{api_base}/v1/models

type anthropicRequest struct {
	Model       string    `json:"model"`
	System      string    `json:"system,omitempty"`
	Messages    []Message `json:"messages"`
	MaxTokens   int       `json:"max_tokens"`
	Temperature float64   `json:"temperature,omitempty"`
	Stream      bool      `json:"stream,omitempty"`
}

// anthropicPrep 抽出 system 消息、合并连续同角色消息(Anthropic 要求交替)
func anthropicPrep(msgs []Message) (system string, out []Message) {
	var body []Message
	for _, m := range msgs {
		if m.Role == "system" {
			if system != "" {
				system += "\n\n"
			}
			system += m.Content
			continue
		}
		if len(body) > 0 && body[len(body)-1].Role == m.Role {
			body[len(body)-1].Content += "\n\n" + m.Content
			continue
		}
		body = append(body, m)
	}
	return system, body
}

func (c *Client) anthropicNewReq(method, path string, body []byte) (*http.Request, error) {
	req, err := http.NewRequest(method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	return req, nil
}

// anthropicListModels GET /v1/models;失败时返回空列表(不报错,页面上手动填写模型名)
func (c *Client) anthropicListModels() ([]ModelInfo, error) {
	req, err := c.anthropicNewReq("GET", "/v1/models?limit=100", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		return nil, nil
	}
	defer resp.Body.Close()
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

// anthropicChatStream SSE 流式:
// event: content_block_delta / data: {"delta":{"type":"text_delta","text":"..."}}
// 思考过程是独立的 thinking_delta 事件,天然与正文分离,直接跳过即可
func (c *Client) anthropicChatStream(model string, msgs []Message, opts *Options, onDelta func(string)) (string, error) {
	if onDelta == nil {
		onDelta = func(string) {}
	}
	system, body := anthropicPrep(msgs)
	payload, _ := json.Marshal(anthropicRequest{
		Model: model, System: system, Messages: body, Stream: true,
		MaxTokens: optsPredict(opts), Temperature: optsTemp(opts),
	})
	req, err := c.anthropicNewReq("POST", "/v1/messages", payload)
	if err != nil {
		return "", err
	}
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
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		raw := bytes.TrimSpace(line[5:])
		var ev struct {
			Type  string `json:"type"`
			Delta *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue
		}
		switch {
		case ev.Error != nil:
			return full.String(), fmt.Errorf("API 错误: %s", ev.Error.Message)
		case ev.Type == "message_stop":
			return full.String(), sc.Err()
		case ev.Type == "content_block_delta" && ev.Delta != nil && ev.Delta.Type == "text_delta":
			if ev.Delta.Text == "" {
				continue
			}
			full.WriteString(ev.Delta.Text)
			onDelta(ev.Delta.Text)
		}
	}
	return full.String(), sc.Err()
}

// anthropicChatJSON 非流式:content 是块数组,只取 type=="text" 的块(thinking 块跳过)
func (c *Client) anthropicChatJSON(model string, msgs []Message, opts *Options) (string, error) {
	system, body := anthropicPrep(msgs)
	payload, _ := json.Marshal(anthropicRequest{
		Model: model, System: system, Messages: body,
		MaxTokens: optsPredict(opts), Temperature: optsTemp(opts),
	})
	req, err := c.anthropicNewReq("POST", "/v1/messages", payload)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("连接 API 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("API 返回 %d: %s", resp.StatusCode, truncStr(string(b), 300))
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Error != nil {
		return "", fmt.Errorf("API 错误: %s", out.Error.Message)
	}
	var sb strings.Builder
	for _, blk := range out.Content {
		if blk.Type == "text" {
			sb.WriteString(blk.Text)
		}
	}
	text := strings.TrimSpace(sb.String())
	if text == "" {
		return "", fmt.Errorf("API 未返回正文(可能 max_tokens 过小,被思考过程耗尽)")
	}
	return text, nil
}
