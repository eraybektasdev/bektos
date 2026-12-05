package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// verKey turns "6.5.2" into something sortable.
func verKey(v string) [4]int {
	var k [4]int
	for i, p := range strings.Split(v, ".") {
		if i < 4 {
			k[i], _ = strconv.Atoi(p)
		}
	}
	return k
}

// wpVersionsFrom picks installable (not insecure) releases from the wordpress.org stable-check answer, newest first.
func wpVersionsFrom(raw string, max int) []string {
	var m map[string]string
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	var vs []string
	for v, st := range m {
		if st != "insecure" && wpVersionRe.MatchString(v) {
			vs = append(vs, v)
		}
	}
	sort.Slice(vs, func(i, j int) bool {
		a, b := verKey(vs[i]), verKey(vs[j])
		for n := range a {
			if a[n] != b[n] {
				return a[n] > b[n]
			}
		}
		return false
	})
	if len(vs) > max {
		vs = vs[:max]
	}
	return vs
}

// extWizard lists what a new WordPress site can be built on: PHP versions installed here (with the extensions
// WordPress needs) and the WordPress releases that are not known to be insecure.
func (l *Linux) extWizard() (sites.ExtResult, error) {
	ctx := context.Background()
	def := ""
	if out, e := l.H.Run(ctx, "", "php", "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`); e == nil {
		def = strings.TrimSpace(out)
	}
	var php []string
	for _, v := range l.phpVersions(ctx) {
		if l.checkPHPVersion(ctx, v) == nil {
			php = append(php, v)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(php)))
	raw, _ := l.H.Run(ctx, "", "curl", "-fsS", "-m", "15", "https://api.wordpress.org/core/stable-check/1.0/")
	wp := wpVersionsFrom(raw, 12)
	return jsonResult(map[string]any{"php": php, "php_default": def, "wp": wp})
}
