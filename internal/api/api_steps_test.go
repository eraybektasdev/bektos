package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteJSONStepsNeverNull(t *testing.T) {
	var nilSteps []string
	rec := httptest.NewRecorder()
	writeJSON(rec, 200, map[string]any{"steps": nilSteps, "note": `x "steps":null y`})
	got := rec.Body.String()
	if !strings.Contains(got, `"steps":[]`) || strings.Contains(got, `"steps":null`) {
		t.Fatalf("steps null kaldı: %s", got)
	}
	if !strings.Contains(got, `x \"steps\":null y`) {
		t.Fatalf("metin içi değer bozuldu: %s", got)
	}
}
