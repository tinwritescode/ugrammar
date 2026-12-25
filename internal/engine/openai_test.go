package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func serve(t *testing.T, h http.HandlerFunc) *Engine {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Engine{&openAI{endpoint: srv.URL + "/v1/", model: "m", timeout: 5 * time.Second}}
}

func chat(content string) string {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	return string(b)
}

func TestOpenAIRequest(t *testing.T) {
	var auth []string
	e := serve(t, func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		var got chatBody
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil || r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %v: %s", r.Method, r.URL, r.Header, body)
		}
		if got.Model != "m" || len(got.Messages) != 1 || got.Messages[0] != (chatMessage{"user", buildPrompt(Request{Text: "I has a apple."})}) {
			t.Errorf("body %+v", got)
		}
		io.WriteString(w, chat("I have an apple."))
	})
	r, err := e.Check(t.Context(), Request{Text: "I has a apple."})
	if err != nil || r.Corrected != "I have an apple." || r.Original != "I has a apple." {
		t.Errorf("%+v, %v", r, err)
	}
	e.backend.(*openAI).apiKey = "k"
	e.Check(t.Context(), Request{Text: "I has a apple."})
	if len(auth) != 2 || auth[0] != "" || auth[1] != "Bearer k" {
		t.Errorf("auth headers %q", auth)
	}
}

func TestOpenAIFailures(t *testing.T) {
	respond := func(code int, body string) *Engine {
		return serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code); io.WriteString(w, body) })
	}
	closed := httptest.NewServer(nil)
	closed.Close()
	for name, c := range map[string]struct {
		e       *Engine
		kind    Kind
		message string
	}{
		"status":     {respond(500, chat("x")), HTTP, "HTTP 500"},
		"no content": {respond(200, "{}"), BadResponse, "Response had no message content"},
		"not json":   {respond(200, "<html>"), BadResponse, "Response had no message content"},
		"blank":      {respond(200, chat("  ")), BadResponse, "Empty response"},
		"refused":    {&Engine{&openAI{endpoint: closed.URL, timeout: time.Second}}, Network, ""},
		"bad url":    {&Engine{&openAI{endpoint: "http://a b", timeout: time.Second}}, Network, ""},
	} {
		_, err := c.e.Check(t.Context(), Request{Text: "a"})
		if kindOf(err) != c.kind || (c.message != "" && err.Error() != c.message) {
			t.Errorf("%s: %v (%s)", name, err, kindOf(err))
		}
	}
}

func TestOpenAITimeoutAndCancel(t *testing.T) {
	stop := make(chan struct{})
	defer close(stop)
	e := serve(t, func(_ http.ResponseWriter, _ *http.Request) { <-stop })
	e.backend.(*openAI).timeout = 30 * time.Millisecond
	if _, err := e.Check(t.Context(), Request{Text: "a"}); kindOf(err) != Timeout || err.Error() != "Timed out after 0.03s" {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.Check(ctx, Request{Text: "a"}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestParseChatBody(t *testing.T) {
	for body, want := range map[string]string{
		`{"choices":{"0":{"message":{"content":"x"}}}}`: "x",
		"\uFEFF" + chat("bom"):                          "bom",
		"\n data: {\"choices\":[{\"delta\":{\"content\":\"I h\"}}]}\r\n\r\ndata: oops\ndata:{\"choices\":[{\"delta\":{\"content\":\"ave\"}}]}\n\ndata: [DONE]\n": "I have",
	} {
		if got, _, ok := parseChatBody(body); !ok || got != want {
			t.Errorf("%q = %q, %v", body, got, ok)
		}
	}
	for _, body := range []string{`{"choices":[{"message":{"content":5}}]}`, `{"choices":[]}`, "data: [DONE]", "null", ""} {
		if got, _, ok := parseChatBody(body); ok {
			t.Errorf("%q = %q", body, got)
		}
	}
}

func TestTestConnection(t *testing.T) {
	good := serve(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, chat("pong")) })
	if msg, err := good.Test(t.Context()); err != nil || msg != "Connected (m)" {
		t.Error(msg, err)
	}
	bad := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) })
	if _, err := bad.Test(t.Context()); err == nil || err.Error() != "HTTP 401" {
		t.Error(err)
	}
}
