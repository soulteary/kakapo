// Copyright 2026 Su Yang (soulteary)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ChatCompletionsRequest / Response match OpenAI API shape for parsing.
type (
	ChatCompletionsRequest struct {
		Model    string    `json:"model"`
		Messages []Message `json:"messages"`
		// Temperature is a pointer so it can be omitted entirely (some models,
		// e.g. kimi-k2.6 / deepseek reasoning models, do not allow modifying it
		// and require the cloud default).
		Temperature     *float64        `json:"temperature,omitempty"`
		MaxTokens       int             `json:"max_tokens,omitempty"`
		ReasoningEffort string          `json:"reasoning_effort,omitempty"`
		Thinking        *ThinkingOption `json:"thinking,omitempty"`
	}
	// ThinkingOption mirrors the extra_body {"thinking": {"type": ...}} used by
	// Moonshot and DeepSeek.
	ThinkingOption struct {
		Type string `json:"type"`
	}
	Message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	ChatCompletionsResponse struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
)

// EndpointMode controls how the request URL is derived from BaseURL.
type EndpointMode string

const (
	// EndpointModeBaseURL treats BaseURL as an OpenAI-style base URL: the client
	// appends /chat/completions when BaseURL already ends with /v1, otherwise
	// /v1/chat/completions. This is the default (the empty zero value).
	EndpointModeBaseURL EndpointMode = ""
	// EndpointModeFull treats BaseURL as the complete Chat Completions endpoint
	// and uses it verbatim (only a trailing slash is trimmed). Use this when the
	// configured URL already includes the full path (e.g. a proxy/gateway, or a
	// non-/v1 deployment).
	EndpointModeFull EndpointMode = "full"
)

// NormalizeEndpointMode maps an arbitrary/legacy string to a known EndpointMode,
// defaulting to EndpointModeBaseURL for empty or unrecognized values.
func NormalizeEndpointMode(s string) EndpointMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(EndpointModeFull), "endpoint", "full_endpoint":
		return EndpointModeFull
	default:
		return EndpointModeBaseURL
	}
}

// Client is an OpenAI-compatible Chat Completions client.
type Client struct {
	BaseURL string
	// EndpointMode selects how BaseURL is turned into the request URL. The zero
	// value (EndpointModeBaseURL) auto-appends /v1/chat/completions.
	EndpointMode EndpointMode
	APIKey       string
	Model        string
	// Temperature controls generation randomness.
	Temperature float64
	Timeout     time.Duration
	Client      *http.Client
}

// NewClient creates a client. BaseURL is normalized (trailing slash trimmed).
// The returned client uses EndpointModeBaseURL (auto-append /v1/chat/completions);
// set EndpointMode on the result to switch to a full, verbatim endpoint.
func NewClient(baseURL, apiKey, model string, timeoutSec int, temperature float64) *Client {
	baseURL = strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if temperature < 0 {
		temperature = 0
	}
	return &Client{
		BaseURL:     baseURL,
		APIKey:      strings.TrimSpace(apiKey),
		Model:       strings.TrimSpace(model),
		Temperature: temperature,
		Timeout:     time.Duration(timeoutSec) * time.Second,
		Client:      &http.Client{Transport: http.DefaultTransport},
	}
}

// kimiK2MaxTokens is the output token budget used for kimi-k2 family models
// (1024 * 32), matching Moonshot's reference usage.
const kimiK2MaxTokens = 1024 * 32

// modelProfile describes provider/model-specific Chat Completions parameters.
// Zero values mean "omit the parameter".
type modelProfile struct {
	sendTemperature bool   // when false, omit temperature -> use cloud default
	maxTokens       int    // 0 = omit
	thinking        string // "" = omit, otherwise "enabled" / "disabled"
	reasoningEffort string // "" = omit, otherwise "low" / "medium" / "high"
}

// isDeepSeekReasoner reports whether a deepseek-* model is a reasoning model
// (deepseek-reasoner / deepseek-r1) rather than a chat model (deepseek-chat /
// deepseek-v3). Reasoning models reject temperature and accept reasoning_effort/
// thinking; chat models behave like a standard Chat Completions model.
func isDeepSeekReasoner(m string) bool {
	return strings.HasPrefix(m, "deepseek-reasoner") || strings.HasPrefix(m, "deepseek-r1")
}

// profileForModel returns request parameters tuned for the given model family.
// Supported providers (selected by model-name prefix, base URL is configured
// separately in settings):
//   - Moonshot kimi-k2*           : cloud-default temperature, thinking disabled, large max_tokens
//   - DeepSeek reasoning (r1)     : cloud-default temperature, reasoning_effort=high, thinking enabled
//   - DeepSeek chat (deepseek-chat/v3), OpenAI gpt-*, Moonshot moonshot-v1-*, others: standard shape with temperature
func profileForModel(model string) modelProfile {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "kimi-k2"):
		return modelProfile{sendTemperature: false, maxTokens: kimiK2MaxTokens, thinking: "disabled"}
	case strings.HasPrefix(m, "deepseek"):
		if isDeepSeekReasoner(m) {
			return modelProfile{sendTemperature: false, reasoningEffort: "high", thinking: "enabled"}
		}
		// deepseek-chat / deepseek-v3 and other non-reasoning models accept temperature.
		return modelProfile{sendTemperature: true}
	default:
		return modelProfile{sendTemperature: true}
	}
}

// chatCompletionsURL returns the full URL for the Chat Completions request,
// honoring the client's EndpointMode.
func (c *Client) chatCompletionsURL() string {
	return chatCompletionsURL(c.BaseURL, c.EndpointMode)
}

// chatCompletionsURL builds the request URL from a base URL and an endpoint
// mode. It is a pure function so the URL-shaping rules can be tested directly.
//
//   - EndpointModeBaseURL (default): append /chat/completions when baseURL ends
//     with /v1, otherwise /v1/chat/completions. This accommodates common base
//     URLs like "https://api.openai.com", "https://api.deepseek.com" and
//     "https://api.moonshot.cn/v1", all resolving to .../v1/chat/completions.
//   - EndpointModeFull: use baseURL verbatim (trailing slash trimmed), for users
//     who configure the complete endpoint (e.g. one already ending in
//     /chat/completions, or a proxied/non-/v1 path) themselves.
func chatCompletionsURL(baseURL string, mode EndpointMode) string {
	baseURL = strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	if mode == EndpointModeFull {
		return baseURL
	}
	if strings.HasSuffix(baseURL, "/v1") {
		return baseURL + "/chat/completions"
	}
	return baseURL + "/v1/chat/completions"
}

// Translate calls the Chat Completions API and returns the assistant content (trimmed).
func (c *Client) Translate(systemPrompt, userText string) (string, error) {
	if c.APIKey == "" {
		return "", ErrNoAPIKey
	}
	if c.BaseURL == "" || c.Model == "" {
		return "", ErrInvalidConfig
	}

	body, err := json.Marshal(c.chatCompletionsRequest(systemPrompt, userText))
	if err != nil {
		return "", fmt.Errorf("encode request: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.chatCompletionsURL(), bytes.NewReader(body))
	if err != nil {
		return "", ErrInvalidConfig
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ErrTimeout
		}
		return "", ErrNetwork
	}
	defer resp.Body.Close()

	return decodeTranslationResponse(resp)
}

func (c *Client) chatCompletionsRequest(systemPrompt, userText string) ChatCompletionsRequest {
	reqBody := ChatCompletionsRequest{
		Model: c.Model,
		Messages: []Message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userText},
		},
	}
	prof := profileForModel(c.Model)
	if prof.sendTemperature {
		temp := c.Temperature
		reqBody.Temperature = &temp
	}
	if prof.maxTokens > 0 {
		reqBody.MaxTokens = prof.maxTokens
	}
	if prof.thinking != "" {
		reqBody.Thinking = &ThinkingOption{Type: prof.thinking}
	}
	if prof.reasoningEffort != "" {
		reqBody.ReasoningEffort = prof.reasoningEffort
	}
	return reqBody
}

func decodeTranslationResponse(resp *http.Response) (string, error) {
	if resp.StatusCode != http.StatusOK {
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			return "", newAPIError(ErrUnauthorized, resp.StatusCode)
		case resp.StatusCode == http.StatusTooManyRequests:
			return "", newAPIError(ErrRateLimited, resp.StatusCode)
		case resp.StatusCode >= 500:
			return "", newAPIError(ErrServer, resp.StatusCode)
		default:
			// 4xx other (e.g. 400 bad request) treat as bad response / config
			return "", newAPIError(ErrBadResponse, resp.StatusCode)
		}
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", ErrBadResponse
	}
	var parsed ChatCompletionsResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", newAPIError(ErrBadResponse, resp.StatusCode)
	}
	if len(parsed.Choices) == 0 || parsed.Choices[0].Message.Content == "" {
		return "", newAPIError(ErrBadResponse, resp.StatusCode)
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}
