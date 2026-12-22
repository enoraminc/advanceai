package tools

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsPrivateIP_SpecialRanges(t *testing.T) {
	for _, s := range []string{
		"0.1.2.3", "10.0.0.1", "100.64.0.1", "127.0.0.1", "169.254.169.254", "172.16.0.1", "192.0.0.192", "192.0.2.1",
		"192.168.1.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.1.1.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::127.0.0.1", "::ffff:127.0.0.1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::1", "100::1", "2001::1",
		"2001:db8::1", "2002:7f00:1::", "fc00::1", "fd00::1", "fe80::1", "fec0::1", "ff02::1",
	} {
		if !isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s was accepted", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "93.184.216.34", "100.128.0.1", "172.32.0.1", "2606:4700:4700::1111"} {
		if isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s was refused", s)
		}
	}
}

func local(url string) *HTTPExecutor { return &HTTPExecutor{Endpoint: url, AllowLocalhost: true} }

func TestHTTPExecutor_DoesNotFollowRedirects(t *testing.T) {
	reached := false
	second := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer second.Close()
	first := httptest.NewServer(http.RedirectHandler(second.URL, http.StatusTemporaryRedirect))
	defer first.Close()
	e := local(first.URL)
	e.Headers = map[string]string{"X-Api-Key": "k"}
	if _, err := e.Execute(context.Background(), json.RawMessage(`{"a":1}`)); err == nil {
		t.Error("expected an error for a redirect")
	}
	if reached {
		t.Error("the redirect target was called")
	}
}

func TestHTTPExecutor_ErrorsHideTheURL(t *testing.T) {
	e := local("http://localhost:1/hook/path-token?key=query-token")
	_, err := e.Execute(context.Background(), json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "token") {
		t.Errorf("error shows the endpoint URL: %v", err)
	}
	e.Endpoint = "https://localhost/%zz-token"
	if _, err = e.Execute(context.Background(), nil); err == nil || strings.Contains(err.Error(), "token") {
		t.Errorf("error shows the endpoint URL: %v", err)
	}
}

func TestHTTPExecutor_ErrorStatusIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no such order", http.StatusNotFound)
	}))
	defer srv.Close()
	_, err := local(srv.URL).Execute(context.Background(), json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "no such order") {
		t.Errorf("err = %v, want the status and the reply", err)
	}
}

func TestHTTPExecutor_RefusesHugeReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 1<<20+1))
	}))
	defer srv.Close()
	if _, err := local(srv.URL).Execute(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Error("expected an error for a reply over 1 MB")
	}
}

func TestHTTPExecutor_HeadersAndMethods(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r }))
	defer srv.Close()
	e := local(srv.URL)
	e.Headers = map[string]string{"Host": "other.example", "cookie": "a=b", "X-Ok": "1"}
	if _, err := e.Execute(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if got.Host == "other.example" || got.Header.Get("Host") != "" || got.Header.Get("Cookie") != "" || got.Header.Get("X-Ok") != "1" {
		t.Errorf("host = %q, headers = %v", got.Host, got.Header)
	}
	got = nil
	e.Method = "DELETE"
	if _, err := e.Execute(context.Background(), json.RawMessage(`{}`)); err == nil || got != nil {
		t.Errorf("DELETE: err = %v, server called = %v", err, got != nil)
	}
}
