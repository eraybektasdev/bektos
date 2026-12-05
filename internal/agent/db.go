package agent

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

var prefixRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}$`)

const dbChunk = 100

// DB inspects or tidies a WordPress site's database. The actions are a fixed list run through
// wp-cli as the site's own user; callers cannot supply SQL. Irreversible cleanups take a
// backup first.
func (l *Linux) DB(domain, op string) (res sites.DBResult, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return res, err
	}
	if !sites.DBOps[op] {
		return res, fmt.Errorf("bilinmeyen veritabanı işlemi")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	if k, e := l.siteKind(ctx, home); e != nil || k != "wordpress" {
		return res, fmt.Errorf("veritabanı yönetimi yalnızca WordPress siteleri için")
	}
	wp := func(stdin string, args ...string) (string, error) {
		a := append([]string{"-u", id, "--", "wp", "--path=" + home + "/public", "--skip-plugins", "--skip-themes"}, args...)
		return l.H.Run(ctx, stdin, "runuser", a...)
	}
	pfx, err := wp("", "db", "prefix")
	pfx = lastLine(pfx)
	if err != nil || !prefixRe.MatchString(pfx) {
		return res, fmt.Errorf("tablo öneki okunamadı")
	}
	add := func(m string) { res.Steps = append(res.Steps, m) }

	switch op {
	case "info":
		info, e := l.dbInfo(wp, id, pfx)
		if e != nil {
			return res, e
		}
		return sites.DBResult{Info: &info}, nil
	case "optimize":
		if _, e := wp("", "db", "optimize"); e != nil {
			return res, fmt.Errorf("tablolar optimize edilemedi: %w", e)
		}
		add("tablolar optimize edildi")
		return res, nil
	case "transients":
		out, e := wp("", "transient", "delete", "--expired")
		if e != nil {
			return res, e
		}
		add("süresi dolmuş önbellek kayıtları silindi: " + lastLine(out))
		return res, nil
	}

	// irreversible deletions: safety backup first
	pre, e := l.backupLocked(ctx, domain, false)
	if e != nil {
		return res, fmt.Errorf("silmeden önce yedek alınamadı, hiçbir şey silinmedi: %w", e)
	}
	add("güvenlik yedeği alındı (" + pre.Name + ")")
	var list []string
	var del []string
	var label string
	switch op {
	case "revisions":
		list, del, label = []string{"post", "list", "--post_type=revision", "--format=ids"}, []string{"post", "delete"}, "eski sürüm (revizyon)"
	case "spam":
		list, del, label = []string{"comment", "list", "--status=spam", "--format=ids"}, []string{"comment", "delete"}, "spam yorum"
	case "trash":
		list, del, label = []string{"comment", "list", "--status=trash", "--format=ids"}, []string{"comment", "delete"}, "çöpteki yorum"
	}
	out, e := wp("", list...)
	if e != nil {
		return res, e
	}
	var ids []string
	for _, f := range strings.Fields(out) {
		if _, e := strconv.ParseUint(f, 10, 64); e == nil { // only numeric ids ever reach argv
			ids = append(ids, f)
		}
	}
	for i := 0; i < len(ids); i += dbChunk {
		j := i + dbChunk
		if j > len(ids) {
			j = len(ids)
		}
		args := append(append([]string{}, del...), ids[i:j]...)
		if _, e := wp("", append(args, "--force")...); e != nil {
			return res, fmt.Errorf("silme yarıda kaldı (%d/%d): %w", i, len(ids), e)
		}
	}
	add(fmt.Sprintf("%d %s silindi", len(ids), label))
	return res, nil
}

func (l *Linux) dbInfo(wp func(string, ...string) (string, error), id, pfx string) (sites.DBInfo, error) {
	info := sites.DBInfo{Name: id}
	tabs, err := wp("SELECT table_name, ROUND((data_length+index_length)/1024), IFNULL(table_rows,0) FROM information_schema.tables "+
		"WHERE table_schema=DATABASE() ORDER BY (data_length+index_length) DESC;\n", "db", "query", "--skip-column-names")
	if err != nil {
		return info, fmt.Errorf("tablolar okunamadı: %w", err)
	}
	for _, line := range strings.Split(tabs, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != 3 {
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		rows, _ := strconv.ParseInt(f[2], 10, 64)
		info.Tables = append(info.Tables, sites.DBTable{Name: f[0], SizeKB: kb, Rows: rows})
		info.SizeKB += kb
	}
	q := fmt.Sprintf("SELECT "+
		"(SELECT COUNT(*) FROM %[1]sposts WHERE post_type='revision'), "+
		"(SELECT COUNT(*) FROM %[1]scomments WHERE comment_approved='spam'), "+
		"(SELECT COUNT(*) FROM %[1]scomments WHERE comment_approved='trash'), "+
		"(SELECT COUNT(*) FROM %[1]soptions WHERE option_name LIKE '\\_transient\\_%%' OR option_name LIKE '\\_site\\_transient\\_%%'), "+
		"(SELECT IFNULL(ROUND(SUM(LENGTH(option_value))/1024),0) FROM %[1]soptions WHERE autoload IN ('yes','on','auto','auto-on'));\n", pfx)
	out, err := wp(q, "db", "query", "--skip-column-names")
	if err != nil {
		return info, fmt.Errorf("sayımlar okunamadı: %w", err)
	}
	f := strings.Split(lastLine(out), "\t")
	if len(f) != 5 {
		return info, fmt.Errorf("beklenmeyen yanıt")
	}
	n := make([]int64, 5)
	for i := range f {
		n[i], _ = strconv.ParseInt(strings.TrimSpace(f[i]), 10, 64)
	}
	info.Revisions, info.SpamComments, info.TrashComments, info.Transients, info.AutoloadKB = n[0], n[1], n[2], n[3], n[4]
	return info, nil
}
