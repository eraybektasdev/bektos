package assistant

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var tools = []Tool{{Name: "list_sites", Description: "d", Schema: map[string]any{"type": "object"}}}

func TestAnthropicToolLoop(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" || r.URL.Path != "/v1/messages" {
			t.Errorf("başlık/yol: %s %s", r.URL.Path, r.Header.Get("x-api-key"))
		}
		b, _ := io.ReadAll(r.Body)
		n++
		if n == 1 {
			io.WriteString(w, `{"content":[{"type":"tool_use","id":"t1","name":"list_sites","input":{}}]}`)
			return
		}
		if !strings.Contains(string(b), `"tool_result"`) || !strings.Contains(string(b), "a.example.com") {
			t.Errorf("araç sonucu gönderilmedi: %s", b)
		}
		io.WriteString(w, `{"content":[{"type":"text","text":"1 site var"}]}`)
	}))
	defer srv.Close()
	got, used, err := Chat(context.Background(), srv.Client(), Config{Provider: "anthropic", Model: "m", Key: "k", BaseURL: srv.URL},
		"sys", []Msg{{"user", "kaç site var?"}}, tools,
		func(name string, a map[string]any) (string, error) { return `[{"domain":"a.example.com"}]`, nil }, 5)
	if err != nil || got != "1 site var" || len(used) != 1 || used[0] != "list_sites" {
		t.Fatal(got, used, err)
	}
}

func TestOpenAIToolLoopAndErrors(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" || r.URL.Path != "/chat/completions" {
			t.Errorf("başlık/yol")
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		n++
		if n == 1 {
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"list_sites","arguments":"{}"}}]}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"tamam"}}]}`)
	}))
	defer srv.Close()
	called := ""
	got, _, err := Chat(context.Background(), srv.Client(), Config{Provider: "openai", Model: "m", Key: "k", BaseURL: srv.URL},
		"sys", []Msg{{"user", "x"}}, tools,
		func(name string, a map[string]any) (string, error) { called = name; return "ok", nil }, 5)
	if err != nil || got != "tamam" || called != "list_sites" {
		t.Fatal(got, called, err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"invalid key"}}`)
	}))
	defer bad.Close()
	if _, _, err := Chat(context.Background(), bad.Client(), Config{Provider: "openai", Model: "m", Key: "k", BaseURL: bad.URL}, "s", nil, nil, nil, 3); err == nil || !strings.Contains(err.Error(), "invalid key") {
		t.Fatal(err)
	}

	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"content":[{"type":"tool_use","id":"t","name":"list_sites","input":{}}]}`)
	}))
	defer loop.Close()
	if _, _, err := Chat(context.Background(), loop.Client(), Config{Provider: "anthropic", Model: "m", Key: "k", BaseURL: loop.URL}, "s", nil, tools,
		func(string, map[string]any) (string, error) { return "", nil }, 3); err == nil {
		t.Fatal("sonsuz döngü sınırlanmalı")
	}
	if _, _, err := Chat(context.Background(), nil, Config{Provider: "x"}, "", nil, nil, nil, 1); err == nil {
		t.Fatal("bilinmeyen sağlayıcı")
	}
}
