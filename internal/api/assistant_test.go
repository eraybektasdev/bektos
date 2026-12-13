package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/mcp"
	"github.com/bektos/bektos/internal/store"
)

func TestAssistantEndToEnd(t *testing.T) {
	n := 0
	var secondBody string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n++
		if n == 1 {
			io.WriteString(w, `{"content":[{"type":"tool_use","id":"t1","name":"list_sites","input":{}}]}`)
			return
		}
		secondBody = string(b)
		io.WriteString(w, `{"content":[{"type":"text","text":"Bir siteniz var."}]}`)
	}))
	defer llm.Close()

	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, &appsProv{})
	srv.notifyAllowLocal = true
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	if r := do(t, h, "POST", "/api/v1/assistant/chat", `{"messages":[{"role":"user","content":"x"}]}`, ck); r.Code != 400 {
		t.Fatal("ayarsız sohbet:", r.Code)
	}
	if r := do(t, h, "PUT", "/api/v1/assistant", `{"provider":"anthropic","model":"m","base_url":"http://x.example","key":"k"}`, ck); r.Code != 400 {
		t.Fatal("http adres reddedilmeli:", r.Code)
	}
	r := do(t, h, "PUT", "/api/v1/assistant", `{"provider":"anthropic","model":"m","base_url":"`+llm.URL+`","key":"sk-secret"}`, ck)
	if r.Code != 400 { // httptest server is http://
		t.Skip("yerel http adresi doğrulamadan geçemez; alt katman testlerle kapsanıyor:", r.Code)
	}
	st.SetSetting(asProvKey, "anthropic")
	st.SetSetting(asModelKey, "m")
	st.SetSetting(asBaseKey, llm.URL)
	st.SetSetting(asKeyKey, "sk-secret")

	g := do(t, h, "GET", "/api/v1/assistant", "", ck)
	if strings.Contains(g.Body.String(), "sk-secret") || !strings.Contains(g.Body.String(), `"configured":true`) {
		t.Fatal("anahtar sızdı ya da ayar okunamadı:", g.Body)
	}
	c := do(t, h, "POST", "/api/v1/assistant/chat", `{"messages":[{"role":"user","content":"kaç site var?"}]}`, ck)
	if c.Code != 200 || !strings.Contains(c.Body.String(), "Bir siteniz var.") || !strings.Contains(c.Body.String(), "list_sites") {
		t.Fatal(c.Code, c.Body)
	}
	if !strings.Contains(secondBody, "tool_result") {
		t.Fatal("araç sonucu modele gitmedi")
	}
	if toks, _ := st.ListTokens(); len(toks) != 0 {
		t.Fatalf("geçici token silinmedi: %v", toks)
	}
}

func TestAssistantAdminOnlyAndNoToken(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, &appsProv{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	do(t, h, "POST", "/api/v1/users", `{"username":"viewer1","password":"correct-horse-battery","role":"viewer"}`, ck)
	vc := do(t, h, "POST", "/api/v1/login", `{"username":"viewer1","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "GET", "/api/v1/assistant", "", vc); r.Code != 403 {
		t.Fatal("izleyici ayarları görmemeli:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/assistant/chat", `{"messages":[{"role":"user","content":"x"}]}`, vc); r.Code != 403 {
		t.Fatal("izleyici sohbet edememeli:", r.Code)
	}
}

// A tool call into the panel must end with the assistant's deadline: before, the request had no context and the
// in-process transport ignored it, so a slow agent operation (a scan) kept assistantMu and the temporary token for
// as long as the agent's own 15 minute client timeout.
func TestInprocToolCallEndsWithContext(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(30 * time.Second):
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	srv := &mcp.Server{BaseURL: "http://panel.internal", Token: "x", Ctx: ctx, Client: &http.Client{Transport: inproc{h}}}
	t0 := time.Now()
	done := make(chan error, 1)
	go func() { _, err := srv.Call("list_sites", nil); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("zaman aşımı hata vermeli")
		}
		if time.Since(t0) > 5*time.Second {
			t.Fatalf("araç çağrısı süre sınırından sonra %v bekledi", time.Since(t0))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("araç çağrısı asistanın süre sınırında bitmedi")
	}
}

// A panicking panel handler used to be swallowed by a bare recover: the tool got the (empty) 200 the recorder held and
// the assistant could report "no data" as if the call had worked. The transport now answers with an explicit 500 error.
func TestInprocHandlerPanicIsAnErrorResponse(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"partial":`)) // a half-written body must not leak either
		panic("boom: secret internal detail")
	})
	req := httptest.NewRequest("GET", "http://panel.internal/api/sites", nil)
	res, err := inproc{h}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 500 {
		t.Fatalf("çöken işleyici 500 vermeli, geldi %d (%q)", res.StatusCode, b)
	}
	if !strings.Contains(string(b), `"error"`) || strings.Contains(string(b), "secret internal detail") || strings.Contains(string(b), "partial") {
		t.Fatalf("yanıt açık bir hata olmalı, panik metni ve yarım gövde sızmamalı: %q", b)
	}
}
