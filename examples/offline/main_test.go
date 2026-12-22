package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enoraminc/advanceai/agent"
	"github.com/enoraminc/advanceai/security"
)

func runTour(t *testing.T, approve bool) string {
	t.Helper()
	p := security.NewPipeline(security.DefaultPipelineConfig())
	runner, providers := newRunner(p, func(context.Context, string, json.RawMessage) (bool, error) { return approve, nil })
	var out bytes.Buffer
	if err := tour(context.Background(), &out, p, runner, providers); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestTour_RefusesAndRedacts(t *testing.T) {
	out := runTour(t, false)
	for _, want := range []string{
		`"status":"shipped"`, "REDACTED", "not approved", "refused:",
		"alice: prefers delivery on Friday", "6 open orders",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"dana@example.com", `"refunded":true`} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains %q:\n%s", bad, out)
		}
	}
}

func TestTour_ApprovedToolRuns(t *testing.T) {
	if out := runTour(t, true); !strings.Contains(out, `"refunded":true`) {
		t.Errorf("approved refund did not run:\n%s", out)
	}
}

func TestServe_StreamsEvents(t *testing.T) {
	p := security.NewPipeline(security.DefaultPipelineConfig())
	runner, _ := newRunner(p, nil)
	srv := httptest.NewServer(agent.NewHandler(runner))
	defer srv.Close()

	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"agent_id":"support","message":"where is my order?"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tool_call_result", "shipped", "done"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("stream lacks %q:\n%s", want, body)
		}
	}
}
