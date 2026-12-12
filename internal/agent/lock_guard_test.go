package agent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Kaynak tarayan kilit denetimi (WP-V-GUV-2 / AGEN-SAG-3 devamı, grup F-kilit-recover).
//
// Ajan işlemleri bir panikle bitebilir (handle panikleri yakalar ve süreç yaşar); o zaman açık kalan bir genel kilit
// (l.mu) bütün sonraki işlemleri sonsuza dek dondurur. Bu test paketin üretim kodunu ayrıştırır ve şunları ister:
//
//  1. l.mu, l.svc, l.scanMu, l.linkMu, mailUsageMu için Lock/RLock/TryLock'un hemen ardından AYNI kilidi bırakan bir
//     defer gelir (doğrudan `defer x.Unlock()` ya da gövdesinde x.Unlock() olan bir `defer func(){...}()`).
//  2. Kilit yardımcıları (lockSite, lockSiteWP, lockSites, lockServices, sl.lock) `defer l.lockSite(d)()` biçiminde ya da
//     `un := l.lockSite(d)` + hemen ardından `defer un()` biçiminde kullanılır; holdGlobal için `g := l.holdGlobal()` +
//     hemen ardından `defer g.release()`.
//
// Kilit ilkelleri (sitelock.go) kendileri bu denetimin dışındadır.
var guardedLockRecv = map[string]bool{"l.mu": true, "l.svc": true, "l.scanMu": true, "l.linkMu": true, "mailUsageMu": true}

var lockHelpers = map[string]bool{"lockSite": true, "lockSiteWP": true, "lockSites": true, "lockServices": true, "lock": true}

func lockGuardViolations(fset *token.FileSet, f *ast.File) []string {
	var bad []string
	report := func(n ast.Node, why string) { bad = append(bad, fset.Position(n.Pos()).String()+": "+why) }
	str := func(e ast.Expr) string { return types.ExprString(e) }

	// unlockCall: e, x kilidini bırakan bir çağrı mı (x.Unlock / x.RUnlock)?
	isUnlockOf := func(e ast.Expr, x string) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		se, ok := c.Fun.(*ast.SelectorExpr)
		return ok && (se.Sel.Name == "Unlock" || se.Sel.Name == "RUnlock") && str(se.X) == x
	}
	deferReleases := func(st ast.Stmt, x string) bool {
		d, ok := st.(*ast.DeferStmt)
		if !ok {
			return false
		}
		if isUnlockOf(d.Call, x) {
			return true
		}
		if fl, ok := d.Call.Fun.(*ast.FuncLit); ok {
			found := false
			ast.Inspect(fl.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok && isUnlockOf(c, x) {
					found = true
				}
				return !found
			})
			return found
		}
		return false
	}
	// helperCall: e, bir kilit yardımcısının çağrısı mı (l.lockSite(d), l.sl.lock(d), ...)?
	helperName := func(e ast.Expr) string {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return ""
		}
		se, ok := c.Fun.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		if se.Sel.Name == "lock" && !strings.HasSuffix(str(se.X), ".sl") && str(se.X) != "l.sl" {
			return ""
		}
		if lockHelpers[se.Sel.Name] {
			return se.Sel.Name
		}
		return ""
	}
	isHoldGlobal := func(e ast.Expr) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		se, ok := c.Fun.(*ast.SelectorExpr)
		return ok && se.Sel.Name == "holdGlobal"
	}

	ast.Inspect(f, func(n ast.Node) bool {
		blk, ok := n.(*ast.BlockStmt)
		if !ok {
			// case/comm clauses hold statement lists too
			var list []ast.Stmt
			switch c := n.(type) {
			case *ast.CaseClause:
				list = c.Body
			case *ast.CommClause:
				list = c.Body
			default:
				return true
			}
			blk = &ast.BlockStmt{List: list}
		}
		for i, st := range blk.List {
			next := func() ast.Stmt {
				if i+1 < len(blk.List) {
					return blk.List[i+1]
				}
				return nil
			}
			switch s := st.(type) {
			case *ast.ExprStmt:
				c, ok := s.X.(*ast.CallExpr)
				if !ok {
					continue
				}
				se, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				x := str(se.X)
				if (se.Sel.Name == "Lock" || se.Sel.Name == "RLock") && guardedLockRecv[x] {
					if nx := next(); nx == nil || !deferReleases(nx, x) {
						report(st, x+"."+se.Sel.Name+"() çağrısının hemen ardından defer "+x+".Unlock() yok (panikte kilit açık kalır)")
					}
				}
				if h := helperName(s.X); h != "" {
					report(st, h+"() sonucu atılıyor: kilit hiç bırakılmaz")
				}
			case *ast.IfStmt: // if !l.scanMu.TryLock() { return ... }
				if u, ok := s.Cond.(*ast.UnaryExpr); ok && u.Op == token.NOT {
					if c, ok := u.X.(*ast.CallExpr); ok {
						if se, ok := c.Fun.(*ast.SelectorExpr); ok && se.Sel.Name == "TryLock" && guardedLockRecv[str(se.X)] {
							if nx := next(); nx == nil || !deferReleases(nx, str(se.X)) {
								report(st, str(se.X)+".TryLock() başarısından sonra hemen defer "+str(se.X)+".Unlock() yok")
							}
						}
					}
				}
			case *ast.DeferStmt:
				// defer l.lockSite(d)()  ya da  defer unlock() : tamam
			case *ast.AssignStmt:
				if len(s.Rhs) != 1 {
					continue
				}
				if h := helperName(s.Rhs[0]); h != "" {
					id, ok := s.Lhs[0].(*ast.Ident)
					nx := next()
					d, isDefer := nx.(*ast.DeferStmt)
					if !ok || nx == nil || !isDefer || !isCallOfIdent(d.Call, id.Name, "") {
						report(st, h+"() sonucu hemen ardından `defer "+"<açan>()` ile ertelenmiyor")
					}
				} else if isHoldGlobal(s.Rhs[0]) {
					id, ok := s.Lhs[0].(*ast.Ident)
					nx := next()
					d, isDefer := nx.(*ast.DeferStmt)
					if !ok || nx == nil || !isDefer || !isCallOfIdent(d.Call, id.Name, "release") {
						report(st, "holdGlobal() sonucu hemen ardından `defer g.release()` ile ertelenmiyor")
					}
				}
			}
		}
		return true
	})

	return bad
}

// isCallOfIdent: c, `name()` (method == "") ya da `name.method()` çağrısı mı?
func isCallOfIdent(c *ast.CallExpr, name, method string) bool {
	if method == "" {
		id, ok := c.Fun.(*ast.Ident)
		return ok && id.Name == name
	}
	se, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || se.Sel.Name != method {
		return false
	}
	id, ok := se.X.(*ast.Ident)
	return ok && id.Name == name
}

func TestAgentLocksAreDeferGuarded(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("kaynak dosyalar bulunamadı")
	}
	fset := token.NewFileSet()
	var bad []string
	for _, p := range files {
		if strings.HasSuffix(p, "_test.go") || p == "sitelock.go" {
			continue
		}
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, p, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		bad = append(bad, lockGuardViolations(fset, f)...)
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Error(b)
	}
}

// Tarayıcının kendisi: bilinen kötü kalıpları yakalar, iyi kalıpları kabul eder (yoksa yukarıdaki test boş geçebilir).
func TestLockGuardScannerCatchesBadPatterns(t *testing.T) {
	const src = `package agent

func (l *Linux) bad1() {
	l.mu.Lock()
	work()
	l.mu.Unlock()
}
func (l *Linux) bad2() {
	l.mu.Lock()
	x := 1
	_ = x
	defer l.mu.Unlock()
}
func (l *Linux) bad3() {
	unlock := l.lockSite("a.com")
	work()
	unlock()
}
func (l *Linux) bad4() {
	l.lockSite("a.com")
}
func (l *Linux) bad5() {
	if !l.scanMu.TryLock() {
		return
	}
	work()
}
func (l *Linux) bad6() {
	g := l.holdGlobal()
	work()
	g.release()
}
func (l *Linux) bad7() {
	l.svc.RLock()
	l.svc.RUnlock()
}
func (l *Linux) bad8() {
	un := l.sl.lock("a.com")
	work()
	un()
}

func (l *Linux) good1() {
	l.mu.Lock()
	defer l.mu.Unlock()
}
func (l *Linux) good2() {
	defer l.lockSite("a.com")()
	defer l.lockSiteWP("a.com")()
	defer l.lockSites("a.com", "b.com")()
	un := l.lockSite("b.com")
	defer un()
	g := l.holdGlobal()
	defer g.release()
	defer l.sl.lock("c.com")()
}
func (l *Linux) good3() {
	handed := false
	if !l.scanMu.TryLock() {
		return
	}
	defer func() {
		if !handed {
			l.scanMu.Unlock()
		}
	}()
}
func (l *Linux) good4() {
	l.mu.Lock()
	defer func() {
		cleanup()
		l.mu.Unlock()
	}()
}
func (l *Linux) good5() {
	if !l.linkMu.TryLock() {
		return
	}
	defer l.linkMu.Unlock()
	switch 1 {
	case 1:
		l.svc.Lock()
		defer l.svc.Unlock()
	}
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := lockGuardViolations(fset, f)
	want := map[int]bool{4: true, 9: true, 15: true, 20: true, 23: true, 29: true, 34: true, 38: true}
	seen := map[int]bool{}
	for _, g := range got {
		var line int
		parts := strings.Split(g, ":")
		if len(parts) < 3 {
			t.Fatalf("beklenmeyen çıktı %q", g)
		}
		for _, c := range parts[1] {
			line = line*10 + int(c-'0')
		}
		seen[line] = true
		if !want[line] {
			t.Errorf("iyi kalıp yanlışlıkla yakalandı: %s", g)
		}
	}
	for line := range want {
		if !seen[line] {
			t.Errorf("kötü kalıp yakalanmadı (satır %d); bulunanlar: %v", line, got)
		}
	}
}
