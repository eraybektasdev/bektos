package agent

import (
	"reflect"
	"strings"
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

func TestFormatAccess(t *testing.T) {
	log := `{"ts":1796400000,"status":200,"size":10,"request":{"host":"a.com","method":"GET","uri":"/x","remote_ip":"1.1.1.1"}}
{"ts":1796400001,"status":404,"size":5,"request":{"host":"b.com","method":"GET","uri":"/y","remote_ip":"2.2.2.2"}}
not json
{"ts":1796400002,"status":500,"size":7,"request":{"host":"a.com","method":"POST","uri":"/wp-login.php","remote_ip":"3.3.3.3"}}`
	got := formatAccess(log, "a.com", 10)
	if len(got) != 2 || !strings.Contains(got[0], "500") || !strings.Contains(got[0], "3.3.3.3") || !strings.Contains(got[1], "/x") {
		t.Fatalf("%q", got)
	}
	if len(formatAccess(log, "a.com", 1)) != 1 {
		t.Fatal("sınır")
	}
}
