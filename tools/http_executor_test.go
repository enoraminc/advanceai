package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPExecutor_Execute_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected Content-Type application/json, got %s", r.Header.Get("Content-Type"))
		}

		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)

		resp := map[string]any{
			"result":   "success",
			"received": body,
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	executor := &HTTPExecutor{
		AllowLocalhost: true,
		Endpoint:       server.URL,
		Method:         "POST",
		Headers:        map[string]string{"X-Custom": "test-value"},
		TimeoutSeconds: 10,
	}

	input := json.RawMessage(`{"query":"hello"}`)
	result, err := executor.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("Execute() returned error: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(result, &parsed); err != nil {
		t.Fatalf("result is not valid JSON: %v", err)
	}
	if parsed["result"] != "success" {
		t.Errorf("expected result=success, got %v", parsed["result"])
	}
}

func TestHTTPExecutor_Execute_InvalidEndpoint(t *testing.T) {
	executor := &HTTPExecutor{
		AllowLocalhost: true,
		Endpoint:       "http://localhost:1",
		Method:         "POST",
		TimeoutSeconds: 1,
	}

	_, err := executor.Execute(context.Background(), json.RawMessage(`{}`))
	if err == nil {
		t.Error("expected error for unreachable endpoint")
	}
}

func TestHTTPExecutor_Execute_CustomHeaders(t *testing.T) {
	var receivedHeaders http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header.Clone()
		w.WriteHeader(200)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	executor := &HTTPExecutor{
		AllowLocalhost: true,
		Endpoint:       server.URL,
		Method:         "POST",
		Headers: map[string]string{
			"Authorization": "Bearer test-token",
			"X-Tool-ID":     "tool-123",
		},
		TimeoutSeconds: 5,
	}

	executor.Execute(context.Background(), json.RawMessage(`{}`))

	if receivedHeaders.Get("Authorization") != "Bearer test-token" {
		t.Errorf("expected Authorization header, got %q", receivedHeaders.Get("Authorization"))
	}
	if receivedHeaders.Get("X-Tool-ID") != "tool-123" {
		t.Errorf("expected X-Tool-ID header, got %q", receivedHeaders.Get("X-Tool-ID"))
	}
}
