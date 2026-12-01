package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestTopicModelSendsNoToolsAndAcceptsOnlyText(t *testing.T) {
	var mu sync.Mutex
	var reply string
	var request map[string]any
	setReply := func(body string) {
		mu.Lock()
		reply = body
		mu.Unlock()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/v1", http.StatusTemporaryRedirect)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		request = nil
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("request body: %v", err)
		}
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	cfg := topicModelConfig{Endpoint: server.URL + "/v1", Model: "m"}
	input := topicModelInput{Topic: "t", Brief: "b"}

	setReply(`{"choices":[{"message":{"content":"plan"},"finish_reason":"stop"}]}`)
	got, err := cfg.reply(context.Background(), input)
	if err != nil || got != "plan" {
		t.Fatalf("text reply = %q, %v", got, err)
	}
	mu.Lock()
	for _, key := range []string{"tools", "tool_choice", "functions", "function_call"} {
		if _, ok := request[key]; ok {
			t.Errorf("request offers %q", key)
		}
	}
	mu.Unlock()

	for name, body := range map[string]string{
		"tool call":     `{"choices":[{"message":{"content":"x","tool_calls":[{"id":"1"}]},"finish_reason":"stop"}]}`,
		"function call": `{"choices":[{"message":{"content":"x","function_call":{"name":"f"}},"finish_reason":"stop"}]}`,
		"truncated":     `{"choices":[{"message":{"content":"x"},"finish_reason":"length"}]}`,
		"empty":         `{"choices":[{"message":{"content":"  "},"finish_reason":"stop"}]}`,
		"two choices":   `{"choices":[{"message":{"content":"a"},"finish_reason":"stop"},{"message":{"content":"b"},"finish_reason":"stop"}]}`,
		"control chars": `{"choices":[{"message":{"content":"a\u001b[2Jb"},"finish_reason":"stop"}]}`,
	} {
		setReply(body)
		if got, err := cfg.reply(context.Background(), input); err == nil {
			t.Errorf("%s accepted as %q", name, got)
		}
	}

	setReply(`{"choices":[{"message":{"content":"plan"},"finish_reason":"stop"}]}`)
	if _, err := (topicModelConfig{Endpoint: server.URL + "/redirect", Model: "m"}).reply(context.Background(), input); err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Errorf("redirect followed or misreported: %v", err)
	}
	for _, endpoint := range []string{"http://models.example.com/v1", "https://user:pw@models.example.com/v1", "ftp://localhost/v1", ""} {
		if _, err := (topicModelConfig{Endpoint: endpoint, Model: "m"}).reply(context.Background(), input); err == nil || !strings.Contains(err.Error(), "configure topic_model") {
			t.Errorf("endpoint %q: %v", endpoint, err)
		}
	}
	if _, err := (topicModelConfig{Endpoint: server.URL, Model: "m", APIKeyEnv: "MP_TEST_TOPIC_KEY_UNSET"}).reply(context.Background(), input); err == nil {
		t.Error("an empty credential variable was accepted")
	}
}
