package ai

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestIsPublicIP(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":          true,
		"1.1.1.1":          true,
		"2606:4700::1111":  true,
		"127.0.0.1":        false,
		"::1":              false,
		"10.1.2.3":         false,
		"172.16.0.1":       false,
		"192.168.1.1":      false,
		"169.254.169.254":  false, // cloud metadata
		"fe80::1":          false,
		"fd00::1":          false, // IPv6 ULA
		"100.64.0.1":       false, // CGNAT
		"0.0.0.0":          false,
		"224.0.0.1":        false,
		"::ffff:127.0.0.1": false, // IPv4-mapped loopback
		"64:ff9b::7f00:1":  false, // NAT64 embedding 127.0.0.1
		"2002:7f00:1::":    false, // 6to4 embedding 127.0.0.1
		"::7f00:1":         false, // IPv4-compatible
		"0.1.2.3":          false,
		"198.18.0.1":       false,
		"240.0.0.1":        false,
	}
	for ip, want := range cases {
		if got := IsPublicIP(net.ParseIP(ip)); got != want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", ip, got, want)
		}
	}
	if IsPublicIP(nil) {
		t.Error("IsPublicIP(nil) should be false")
	}
}

// TestGuardedProvider_BlocksLoopback checks the dial-time guard, which also covers
// hostnames that resolve to private addresses (here "localhost")
func TestGuardedProvider_BlocksLoopback(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer server.Close()

	baseURL := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	provider := NewOpenAIProvider("sk-test", &AIConfig{
		OpenAIBaseURL:        baseURL,
		RequestTimeout:       5 * time.Second,
		BlockPrivateNetworks: true,
	})

	_, err := provider.GenerateResponse(context.Background(), &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("expected ErrBlockedAddress, got %v", err)
	}
	if called {
		t.Fatal("the guarded request reached the loopback server")
	}
}

// TestUnguardedProvider_AllowsLoopback checks the default (server-chosen URLs) still works
func TestUnguardedProvider_AllowsLoopback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer server.Close()

	provider := NewOpenAIProvider("sk-test", &AIConfig{OpenAIBaseURL: server.URL, RequestTimeout: 5 * time.Second})
	resp, err := provider.GenerateResponse(context.Background(), &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil || resp.Content != "ok" {
		t.Fatalf("expected success, got %v, %v", resp, err)
	}
}

// TestMakeRequest_ErrorsHideURLAndCapBody checks errors carry no URL and a bounded body
func TestMakeRequest_ErrorsHideURLAndCapBody(t *testing.T) {
	// Transport error: nothing listens on port 1
	provider := NewGeminiProvider("secret-key-123", &AIConfig{
		GeminiBaseURL:  "http://127.0.0.1:1/private-path",
		RequestTimeout: 2 * time.Second,
	})
	_, err := provider.GenerateResponse(context.Background(), &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, secret := range []string{"secret-key-123", "private-path"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("transport error leaks %q: %v", secret, err)
		}
	}

	// Status error: a huge upstream body is truncated, and the status is readable
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	defer server.Close()
	provider = NewGeminiProvider("k", &AIConfig{GeminiBaseURL: server.URL, RequestTimeout: 2 * time.Second})
	_, err = provider.GenerateResponse(context.Background(), &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected StatusError 401, got %v", err)
	}
	if len(statusErr.Body) > maxErrorBodyLen+len("...(truncated)") {
		t.Errorf("upstream body not truncated: %d bytes", len(statusErr.Body))
	}
}

// TestGuardedProvider_RefusesRedirects: a user-supplied endpoint must answer directly
func TestGuardedProvider_RefusesRedirects(t *testing.T) {
	provider := NewOpenAIProvider("sk-test", &AIConfig{
		OpenAIBaseURL:        "https://example.com/v1",
		RequestTimeout:       5 * time.Second,
		BlockPrivateNetworks: true,
	})
	err := provider.httpClient.CheckRedirect(&http.Request{}, nil)
	if !errors.Is(err, errRedirectRefused) {
		t.Fatalf("expected redirects to be refused, got %v", err)
	}
	if provider.httpClient.Transport != guardedTransport {
		t.Error("guarded clients should share one transport")
	}
}

// TestMakeRequest_ResponseTooLarge: a huge response is not read into memory
func TestMakeRequest_ResponseTooLarge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := strings.Repeat("x", 1<<20)
		for i := 0; i < 6; i++ {
			if _, err := w.Write([]byte(chunk)); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	provider := NewOpenAIProvider("sk-test", &AIConfig{OpenAIBaseURL: server.URL, RequestTimeout: 5 * time.Second})
	_, err := provider.GenerateResponse(context.Background(), &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge, got %v", err)
	}
}

func TestTruncate_KeepsUTF8Valid(t *testing.T) {
	s := strings.Repeat("中", 10) // 3 bytes each
	got := truncate(s, 5)
	if !utf8.ValidString(got) {
		t.Errorf("truncate produced invalid UTF-8: %q", got)
	}
}

func TestGeminiOutputTokens(t *testing.T) {
	if geminiOutputTokens(300) != minGeminiOutputTokens || geminiOutputTokens(0) != 0 || geminiOutputTokens(8000) != 8000 {
		t.Error("unexpected Gemini output token budget")
	}
}
