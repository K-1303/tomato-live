package external

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/usecase"
)

func TestGeminiChatMapsToolCallsAndResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/models/gemini-helium:generateContent" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("x-goog-api-key"); got != "test-key" {
			t.Errorf("API key header = %q", got)
		}
		var request struct {
			SystemInstruction geminiContent   `json:"systemInstruction"`
			Contents          []geminiContent `json:"contents"`
			Tools             []struct {
				FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		if request.SystemInstruction.Parts[0].Text != "use only tool data" {
			t.Errorf("system instruction = %#v", request.SystemInstruction)
		}
		if len(request.Contents) != 3 || request.Contents[0].Role != "user" ||
			request.Contents[1].Role != "model" || request.Contents[2].Role != "user" {
			t.Errorf("unexpected contents roles: %#v", request.Contents)
		} else {
			if request.Contents[1].Parts[0].FunctionCall.Name != "get_order_status" {
				t.Errorf("model tool call = %#v", request.Contents[1].Parts)
			}
			if got := request.Contents[1].Parts[0].ThoughtSignature; got != "sig-to-gemini" {
				t.Errorf("forwarded thought signature = %q", got)
			}
			if got := len(request.Contents[2].Parts); got != 2 {
				t.Errorf("coalesced function response parts = %d, want 2", got)
			}
			if request.Contents[2].Parts[0].FunctionResponse.Name != "get_order_status" {
				t.Errorf("function response = %#v", request.Contents[2].Parts[0])
			}
		}
		if len(request.Tools) != 1 || request.Tools[0].FunctionDeclarations[0].Name != "get_order_status" {
			t.Errorf("tool declarations = %#v", request.Tools)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"id":"next","name":"get_eta","args":{"checked":true}},"thoughtSignature":"sig-from-gemini"}]}}]}`))
	}))
	defer server.Close()

	client := &LLM{key: "test-key", model: "gemini-helium", client: server.Client(), endpoint: server.URL + "/v1beta/models/"}
	reply, err := client.Chat(context.Background(), "use only tool data", []usecase.LLMMessage{
		{Role: "user", Content: "where is my order?"},
		{Role: "assistant", ToolCalls: []usecase.LLMToolCall{{ID: "call-1", Name: "get_order_status", Input: json.RawMessage(`{}`), ThoughtSignature: "sig-to-gemini"}}},
		{Role: "user", ToolCallID: "call-1", ToolName: "get_order_status", Content: `{"status":"READY"}`},
		{Role: "user", ToolCallID: "call-2", ToolName: "get_eta", Content: `{"eta_seconds":12}`},
	}, []usecase.LLMTool{{Name: "get_order_status", Description: "get state"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Name != "get_eta" ||
		!reflect.DeepEqual(reply.ToolCalls[0].Input, json.RawMessage(`{"checked":true}`)) ||
		reply.ToolCalls[0].ThoughtSignature != "sig-from-gemini" {
		t.Fatalf("reply = %#v", reply)
	}
}

func TestGeminiChatRequiresAPIKeyWithoutCallingProvider(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	defer server.Close()

	client := &LLM{model: "gemini-helium", client: server.Client(), endpoint: server.URL}
	_, err := client.Chat(context.Background(), "", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "GEMINI_API_KEY") {
		t.Fatalf("got error %v, want missing-key error", err)
	}
	if called {
		t.Fatal("provider was called without an API key")
	}
}
