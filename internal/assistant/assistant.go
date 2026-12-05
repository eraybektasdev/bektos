// Package assistant is the panel's chat helper. The administrator supplies their own LLM key
// (Anthropic or any OpenAI-compatible endpoint); nothing is sent anywhere until they do. The
// model gets read-only tools only, so the worst a misled model can do is say something wrong.
package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type Config struct {
	Provider string // anthropic | openai
	Model    string
	BaseURL  string // optional; https only
	Key      string
}

type Msg struct {
	Role    string `json:"role"` // user | assistant
	Content string `json:"content"`
}

type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Caller runs one tool and returns its text result.
type Caller func(name string, args map[string]any) (string, error)

const maxResult = 20000

func clip(s string) string {
	if len(s) > maxResult {
		return s[:maxResult] + "\n…(kısaltıldı)"
	}
	return s
}

func post(ctx context.Context, hc *http.Client, url string, hdr map[string]string, body any) (map[string]any, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("model servisine ulaşılamadı: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 400 {
		msg := ""
		if e, ok := out["error"].(map[string]any); ok {
			msg, _ = e["message"].(string)
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("model servisi HTTP %d: %s", resp.StatusCode, msg)
	}
	if out == nil {
		return nil, fmt.Errorf("model servisinden geçersiz yanıt")
	}
	return out, nil
}

// Chat runs the tool loop (at most maxSteps model calls) and returns the final text and the tools it used.
func Chat(ctx context.Context, hc *http.Client, cfg Config, system string, msgs []Msg, tools []Tool, call Caller, maxSteps int) (string, []string, error) {
	switch cfg.Provider {
	case "anthropic":
		return chatAnthropic(ctx, hc, cfg, system, msgs, tools, call, maxSteps)
	case "openai":
		return chatOpenAI(ctx, hc, cfg, system, msgs, tools, call, maxSteps)
	}
	return "", nil, fmt.Errorf("bilinmeyen sağlayıcı")
}

func chatAnthropic(ctx context.Context, hc *http.Client, cfg Config, system string, msgs []Msg, tools []Tool, call Caller, maxSteps int) (string, []string, error) {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	var ts []map[string]any
	for _, t := range tools {
		ts = append(ts, map[string]any{"name": t.Name, "description": t.Description, "input_schema": t.Schema})
	}
	var conv []any
	for _, m := range msgs {
		conv = append(conv, map[string]any{"role": m.Role, "content": m.Content})
	}
	var used []string
	for step := 0; step < maxSteps; step++ {
		body := map[string]any{"model": cfg.Model, "max_tokens": 2048, "system": system, "messages": conv}
		if len(ts) > 0 {
			body["tools"] = ts
		}
		out, err := post(ctx, hc, base+"/v1/messages", map[string]string{"x-api-key": cfg.Key, "anthropic-version": "2023-06-01"}, body)
		if err != nil {
			return "", used, err
		}
		blocks, _ := out["content"].([]any)
		var text strings.Builder
		var results []any
		for _, b := range blocks {
			bm, _ := b.(map[string]any)
			switch bm["type"] {
			case "text":
				s, _ := bm["text"].(string)
				text.WriteString(s)
			case "tool_use":
				name, _ := bm["name"].(string)
				id, _ := bm["id"].(string)
				args, _ := bm["input"].(map[string]any)
				if args == nil {
					args = map[string]any{}
				}
				used = append(used, name)
				res, e := call(name, args)
				r := map[string]any{"type": "tool_result", "tool_use_id": id, "content": clip(res)}
				if e != nil {
					r["content"], r["is_error"] = "Hata: "+e.Error(), true
				}
				results = append(results, r)
			}
		}
		if len(results) == 0 {
			return strings.TrimSpace(text.String()), used, nil
		}
		conv = append(conv, map[string]any{"role": "assistant", "content": blocks}, map[string]any{"role": "user", "content": results})
	}
	return "", used, fmt.Errorf("asistan çok fazla adım attı; soruyu daraltın")
}

func chatOpenAI(ctx context.Context, hc *http.Client, cfg Config, system string, msgs []Msg, tools []Tool, call Caller, maxSteps int) (string, []string, error) {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	var ts []map[string]any
	for _, t := range tools {
		ts = append(ts, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema}})
	}
	conv := []any{map[string]any{"role": "system", "content": system}}
	for _, m := range msgs {
		conv = append(conv, map[string]any{"role": m.Role, "content": m.Content})
	}
	var used []string
	for step := 0; step < maxSteps; step++ {
		body := map[string]any{"model": cfg.Model, "messages": conv}
		if len(ts) > 0 {
			body["tools"] = ts
		}
		out, err := post(ctx, hc, base+"/chat/completions", map[string]string{"Authorization": "Bearer " + cfg.Key}, body)
		if err != nil {
			return "", used, err
		}
		choices, _ := out["choices"].([]any)
		if len(choices) == 0 {
			return "", used, fmt.Errorf("model boş yanıt verdi")
		}
		msg, _ := choices[0].(map[string]any)["message"].(map[string]any)
		calls, _ := msg["tool_calls"].([]any)
		if len(calls) == 0 {
			s, _ := msg["content"].(string)
			return strings.TrimSpace(s), used, nil
		}
		conv = append(conv, msg)
		for _, c := range calls {
			cm, _ := c.(map[string]any)
			fn, _ := cm["function"].(map[string]any)
			name, _ := fn["name"].(string)
			id, _ := cm["id"].(string)
			args := map[string]any{}
			if raw, _ := fn["arguments"].(string); raw != "" {
				_ = json.Unmarshal([]byte(raw), &args)
			}
			used = append(used, name)
			res, e := call(name, args)
			if e != nil {
				res = "Hata: " + e.Error()
			}
			conv = append(conv, map[string]any{"role": "tool", "tool_call_id": id, "content": clip(res)})
		}
	}
	return "", used, fmt.Errorf("asistan çok fazla adım attı; soruyu daraltın")
}
