package agent

import (
	"reflect"
	"testing"
)

func TestWPVersionsFrom(t *testing.T) {
	raw := `{"6.4.3":"outdated","6.9":"latest","6.10.1":"latest","5.0":"insecure","6.8.2":"outdated","abc":"latest"}`
	got := wpVersionsFrom(raw, 3)
	if !reflect.DeepEqual(got, []string{"6.10.1", "6.9", "6.8.2"}) {
		t.Fatalf("%v", got)
	}
	if wpVersionsFrom("not json", 3) != nil {
		t.Fatal("bozuk yanıt")
	}
}
