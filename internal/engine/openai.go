package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tinwritescode/ugrammar/internal/text"
)

type openAI struct {
	endpoint, model, apiKey string
	timeout                 time.Duration
}

// No proxy: the endpoint is often on localhost, and the app never followed proxy settings.
var httpClient = &http.Client{Transport: &http.Transport{
	ForceAttemptHTTP2:   true,
	MaxIdleConns:        4,
	IdleConnTimeout:     90 * time.Second,
	TLSHandshakeTimeout: 10 * time.Second,
}}

const maxBody = 8 << 20

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatBody struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

func (o *openAI) name() string { return o.model }

func (o *openAI) ask(parent context.Context, prompt string) (string, Usage, error) {
	ctx, cancel := context.WithTimeout(parent, o.timeout)
	defer cancel()
	raw, usage, err := o.post(ctx, prompt)
	switch {
	case err == nil:
		return raw, usage, nil
	case parent.Err() != nil:
		return "", Usage{}, parent.Err()
	case ctx.Err() != nil:
		return "", Usage{}, &Error{Kind: Timeout, Message: timedOut(o.timeout)}
	}
	return "", Usage{}, err
}

func (o *openAI) post(ctx context.Context, prompt string) (string, Usage, error) {
	body, err := json.Marshal(chatBody{o.model, []chatMessage{{"user", prompt}}})
	if err != nil {
		return "", Usage{}, &Error{Kind: Network, Message: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.endpoint, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", Usage{}, networkError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return "", Usage{}, networkError(err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return "", Usage{}, &Error{Kind: HTTP, Message: fmt.Sprintf("HTTP %d", res.StatusCode)}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return "", Usage{}, networkError(err)
	}
	if reply, usage, ok := parseChatBody(string(b)); ok {
		return reply, usage, nil
	}
	return "", Usage{}, &Error{Kind: BadResponse, Message: "Response had no message content"}
}

// networkError drops the `Post "https://…":` prefix Go adds; the user set the endpoint and knows it.
func networkError(err error) *Error {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return &Error{Kind: Network, Message: err.Error()}
}

// dig follows keys into decoded JSON. A number indexes an array, or reads that key of an object, which is
// how some gateways send "choices".
func dig(v any, path ...string) any {
	for _, k := range path {
		switch x := v.(type) {
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		case map[string]any:
			v = x[k]
		default:
			return nil
		}
	}
	return v
}

// parseChatBody reads a plain chat.completion body, or an SSE stream of chunks (some gateways stream
// unconditionally).
func parseChatBody(body string) (string, Usage, bool) {
	body = strings.TrimPrefix(body, "\uFEFF")
	t := text.Trim(body)
	if !strings.HasPrefix(t, "data:") {
		var v any
		if json.Unmarshal([]byte(body), &v) != nil {
			return "", Usage{}, false
		}
		s, ok := dig(v, "choices", "0", "message", "content").(string)
		return s, chatUsage(v), ok
	}
	var out strings.Builder
	var usage Usage
	seen := false
	for line := range strings.SplitSeq(t, "\n") {
		payload, ok := strings.CutPrefix(line, "data:")
		var v any
		if !ok || json.Unmarshal([]byte(payload), &v) != nil {
			continue
		}
		if u := chatUsage(v); u.Output > 0 {
			usage = u
		}
		if d, ok := dig(v, "choices", "0", "delta", "content").(string); ok {
			out.WriteString(d)
			seen = true
		}
	}
	return out.String(), usage, seen
}

func chatUsage(v any) Usage {
	in, _ := dig(v, "usage", "prompt_tokens").(float64)
	out, _ := dig(v, "usage", "completion_tokens").(float64)
	model, _ := dig(v, "model").(string)
	return Usage{Model: model, Input: int(in), Output: int(out)}
}
