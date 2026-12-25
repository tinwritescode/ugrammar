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

func (o *openAI) ask(parent context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, o.timeout)
	defer cancel()
	raw, err := o.post(ctx, prompt)
	switch {
	case err == nil:
		return raw, nil
	case parent.Err() != nil:
		return "", parent.Err()
	case ctx.Err() != nil:
		return "", &Error{Kind: Timeout, Message: timedOut(o.timeout)}
	}
	return "", err
}

func (o *openAI) post(ctx context.Context, prompt string) (string, error) {
	body, err := json.Marshal(chatBody{o.model, []chatMessage{{"user", prompt}}})
	if err != nil {
		return "", &Error{Kind: Network, Message: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.endpoint, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", networkError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return "", networkError(err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return "", &Error{Kind: HTTP, Message: fmt.Sprintf("HTTP %d", res.StatusCode)}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return "", networkError(err)
	}
	if reply, ok := parseChatBody(string(b)); ok {
		return reply, nil
	}
	return "", &Error{Kind: BadResponse, Message: "Response had no message content"}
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
func parseChatBody(body string) (string, bool) {
	body = strings.TrimPrefix(body, "\uFEFF")
	t := text.Trim(body)
	if !strings.HasPrefix(t, "data:") {
		var v any
		if json.Unmarshal([]byte(body), &v) != nil {
			return "", false
		}
		s, ok := dig(v, "choices", "0", "message", "content").(string)
		return s, ok
	}
	var out strings.Builder
	seen := false
	for line := range strings.SplitSeq(t, "\n") {
		payload, ok := strings.CutPrefix(line, "data:")
		var v any
		if !ok || json.Unmarshal([]byte(payload), &v) != nil {
			continue
		}
		if d, ok := dig(v, "choices", "0", "delta", "content").(string); ok {
			out.WriteString(d)
			seen = true
		}
	}
	return out.String(), seen
}
