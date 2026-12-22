package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPExecutor_RefusesLocalhostByDefault(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer server.Close()

	_, err := (&HTTPExecutor{Endpoint: server.URL}).Execute(context.Background(), json.RawMessage(`{}`))
	if err == nil {
		t.Error("expected plain HTTP to localhost to be refused")
	}
	if called {
		t.Error("the local server was reached")
	}
}

// The dial check stands on its own, without help from the URL check.
func TestPublicClient_RefusesPrivateAddressAtDial(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer server.Close()

	resp, err := publicClient.Get(server.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected the dial to be refused")
	}
	if !strings.Contains(err.Error(), "private or internal address") {
		t.Errorf("unexpected error: %v", err)
	}
	if called {
		t.Error("the local server was reached")
	}
}

func TestHTTPExecutor_RefusesInternalAddresses(t *testing.T) {
	for _, u := range []string{
		"https://127.0.0.1/", "https://10.0.0.1/", "https://localhost/", "https://169.254.169.254/latest/meta-data",
		"https://[::1]/", "http://8.8.8.8/", "ftp://8.8.8.8/", "https:///x",
	} {
		if _, err := (&HTTPExecutor{Endpoint: u}).Execute(context.Background(), json.RawMessage(`{}`)); err == nil {
			t.Errorf("%s was accepted", u)
		}
	}
	if _, err := parseEndpoint("https://example.com/x", false); err != nil {
		t.Errorf("a public URL was refused: %v", err)
	}
}

func TestToolLoader_DeclarationCannotAllowLocalhost(t *testing.T) {
	registry := NewRegistry()
	_, err := (&ToolLoader{}).LoadInto(registry, []Declaration{{
		ID: "1", Name: "hook", Enabled: true,
		ExecutionConfig: `{"endpoint":"http://127.0.0.1:1/","AllowLocalhost":true,"allow_localhost":true}`,
	}})
	if err != nil {
		t.Fatal(err)
	}
	tool, err := registry.Get("hook")
	if err != nil {
		t.Fatal(err)
	}
	if tool.(*DeclaredTool).executor.AllowLocalhost {
		t.Error("a declaration switched AllowLocalhost on")
	}
}
