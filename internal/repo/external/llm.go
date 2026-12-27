package external

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/tomato-live/backend/internal/usecase"
)

const geminiAPIURL = "https://generativelanguage.googleapis.com/v1beta/models/"

type LLM struct {
	key      string
	model    string
	client   *http.Client
	endpoint string
}

var _ usecase.LLM = (*LLM)(nil)

func NewLLM(key, model string) *LLM {
	if model == "" {
		model = "gemini-helium"
	}
	return &LLM{
		key: key, model: model,
		client:   &http.Client{Timeout: 60 * time.Second},
		endpoint: geminiAPIURL,
	}
}

type geminiFunctionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type geminiFunctionResponse struct {
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name"`
	Response json.RawMessage `json:"response"`
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	ThoughtSignature string                  `json:"thoughtSignature,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiFunctionDeclaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

func (l *LLM) Chat(ctx context.Context, system string, msgs []usecase.LLMMessage, tools []usecase.LLMTool) (usecase.LLMReply, error) {
	if l.key == "" {
		return usecase.LLMReply{}, fmt.Errorf("GEMINI_API_KEY is not set")
	}

	contents := make([]geminiContent, 0, len(msgs))
	for _, msg := range msgs {
		if msg.ToolCallID != "" {
			if len(contents) == 0 || contents[len(contents)-1].Role != "user" {
				contents = append(contents, geminiContent{Role: "user"})
			}
			var result map[string]any
			if err := json.Unmarshal([]byte(msg.Content), &result); err != nil || result == nil {
				return usecase.LLMReply{}, fmt.Errorf("encode Gemini tool result: expected a JSON object")
			}
			response, err := json.Marshal(result)
			if err != nil {
				return usecase.LLMReply{}, fmt.Errorf("encode Gemini tool result: %w", err)
			}
			last := &contents[len(contents)-1]
			last.Parts = append(last.Parts, geminiPart{FunctionResponse: &geminiFunctionResponse{
				ID: msg.ToolCallID, Name: msg.ToolName, Response: response,
			}})
			continue
		}

		switch msg.Role {
		case "user":
			contents = append(contents, geminiContent{Role: "user", Parts: []geminiPart{{Text: msg.Content}}})
		case "assistant":
			content := geminiContent{Role: "model"}
			for _, call := range msg.ToolCalls {
				args := call.Input
				if len(args) == 0 {
					args = json.RawMessage(`{}`)
				}
				content.Parts = append(content.Parts, geminiPart{
					ThoughtSignature: call.ThoughtSignature,
					FunctionCall: &geminiFunctionCall{
						ID: call.ID, Name: call.Name, Args: args,
					},
				})
			}
			contents = append(contents, content)
		default:
			return usecase.LLMReply{}, fmt.Errorf("unsupported support message role %q", msg.Role)
		}
	}

	declarations := make([]geminiFunctionDeclaration, 0, len(tools))
	for _, tool := range tools {
		declarations = append(declarations, geminiFunctionDeclaration{
			Name: tool.Name, Description: tool.Description,
			Parameters: map[string]any{"type": "OBJECT", "properties": map[string]any{}},
		})
	}
	body, err := json.Marshal(struct {
		SystemInstruction geminiContent   `json:"systemInstruction"`
		Contents          []geminiContent `json:"contents"`
		Tools             []struct {
			FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
		} `json:"tools,omitempty"`
		GenerationConfig struct {
			MaxOutputTokens int `json:"maxOutputTokens"`
		} `json:"generationConfig"`
	}{
		SystemInstruction: geminiContent{Parts: []geminiPart{{Text: system}}},
		Contents:          contents,
		Tools: []struct {
			FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
		}{{FunctionDeclarations: declarations}},
		GenerationConfig: struct {
			MaxOutputTokens int `json:"maxOutputTokens"`
		}{MaxOutputTokens: 500},
	})
	if err != nil {
		return usecase.LLMReply{}, fmt.Errorf("encode Gemini request: %w", err)
	}

	endpoint, err := url.JoinPath(l.endpoint, url.PathEscape(l.model)+":generateContent")
	if err != nil {
		return usecase.LLMReply{}, fmt.Errorf("build Gemini request URL: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return usecase.LLMReply{}, fmt.Errorf("create Gemini request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", l.key)
	resp, err := l.client.Do(req)
	if err != nil {
		log.Printf("Gemini request failed: %v", err)
		return usecase.LLMReply{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return usecase.LLMReply{}, fmt.Errorf("read Gemini response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("Gemini returned status %d: %s", resp.StatusCode, raw)
		return usecase.LLMReply{}, fmt.Errorf("Gemini API returned %d", resp.StatusCode)
	}

	var parsed struct {
		Candidates []struct {
			Content geminiContent `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return usecase.LLMReply{}, fmt.Errorf("decode Gemini response: %w", err)
	}
	if len(parsed.Candidates) == 0 {
		return usecase.LLMReply{}, fmt.Errorf("Gemini response contains no candidates")
	}
	out := usecase.LLMReply{}
	for _, part := range parsed.Candidates[0].Content.Parts {
		if part.Text != "" {
			out.Text += part.Text
		}
		if call := part.FunctionCall; call != nil {
			args := call.Args
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			out.ToolCalls = append(out.ToolCalls, usecase.LLMToolCall{
				ID: call.ID, Name: call.Name, Input: args,
				ThoughtSignature: part.ThoughtSignature,
			})
		}
	}
	return out, nil
}
