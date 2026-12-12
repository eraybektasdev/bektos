package agent

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Served-tree link check.
//
// Caddy's file_server follows symbolic links with Caddy's own rights, and Caddy can read every site's public/ folder
// (and its own TLS keys). A site user, through a cron job, PHP or any app code, can create `public/x -> /srv/sites/
// other/public/secret` and have the web server hand out what that user could never read. SFTP is closed to links
// (sftp.go), but a cron job runs arbitrary commands as the site user, so `ln -s` is open. The root cause (the web
// server following links) cannot be switched off in stock Caddy and a kernel-level `nosymfollow` view for Caddy
// cannot be tried safely without a real server, so this is a mitigation, not a cure: a periodic sweep finds links in
// each public/ tree that resolve out of the site AND to something the site user itself cannot read, and removes them.
// What the site user can read anyway (a link to /usr/share/...) is left alone: serving it leaks nothing new.
//
// The scan looks at the tree twice: as the site user, and as the web server's user (what Caddy really sees: the site
// user can close a folder to ITSELF with chmod 050 while Caddy's named ACL entry keeps working, and a link there
// would never be listed otherwise). Whatever only the web server's view lists is then judged by the site user's own
// script. A scan that could not be completed (timeout, readlink -m missing, runuser/find failing) is REPORTED
// (LinkEvent.Scan), never taken for "clean". public/ itself being a link is followed once (find -H) when it stays
// inside the site and removed when it leaves it.
//
// Everything that touches the tenant's tree runs as the site user (runuser) or, listing only, as the web server's
// user, never as root: the tree is tenant-controlled and the
// user can swap any directory for a link at any moment, so a root `find`/`rm` could be steered; the site user can
// only ever reach what it could reach anyway. The window between two sweeps stays open (see docs/sftp.md).
const (
	// LinkSweepBudget: one whole sweep (the panel waits this long plus a margin); the sites left over are done FIRST by the next one
	LinkSweepBudget = 20 * time.Minute
	linkMaxPerSite  = 200 // links dealt with per site and sweep (the rest waits for the next one)
	linkChunk       = 100 // paths handed to one classification run
)

// linkSiteTimeout is per site: a huge tree is given up on (and reported), the next sweep tries again. It stays below
// the 10 minute ceiling OSHost puts on every command. Variables so tests can shrink them.
var (
	linkSiteTimeout = 8 * time.Minute
	linkBudget      = LinkSweepBudget
)

// linkScript is run (sh -c ... sh PATH...) as the site user, once for a batch of links. For each link it prints
// "hex(path) hex(canonical target) STATUS hex(raw link text)"; STATUS 1 = the site user can read the target (a
// directory: read + enter), 0 = it cannot, 2 = readlink could not resolve it at all (then only the raw text tells
// anything). Hex keeps any file name (newline, tab, anything) on its own single line; the "; echo x" sentinel keeps
// newlines at the END of a name, which $(...) would strip. `readlink -m` resolves every component through the
// kernel with the site user's rights. If readlink -m does not work at all (not installed, other implementation) the
// script prints "!noreadlink" and nothing else: the sweep then reports a failed scan and touches no link, instead of
// taking every link for unresolvable (= to be deleted).
const linkScript = `readlink -m -- / >/dev/null 2>&1 || { echo '!noreadlink'; exit 3; }; ` +
	`for p; do ` +
	`t=$(readlink -m -- "$p" 2>/dev/null; echo x); t=${t%x}; t=${t%?}; ` +
	`raw=$(readlink -- "$p" 2>/dev/null; echo x); raw=${raw%x}; raw=${raw%?}; r=0; ` +
	`if [ -z "$t" ]; then r=2; elif [ -d "$t" ]; then [ -r "$t" ] && [ -x "$t" ] && r=1; else [ -r "$t" ] && r=1; fi; ` +
	`printf '%s %s %s %s\n' "$(printf %s "$p" | od -An -v -tx1 | tr -d ' \n')" "$(printf %s "$t" | od -An -v -tx1 | tr -d ' \n')" "$r" "$(printf %s "$raw" | od -An -v -tx1 | tr -d ' \n')"; ` +
	`done`

// hexPathScript prints the hex of each argument on its own line (the web server's view lists paths only; what each
// link points to is judged as the site user, by linkScript).
const hexPathScript = `for p; do printf %s "$p" | od -An -v -tx1 | tr -d ' \n'; echo; done`

const noReadlinkMarker = "!noreadlink"

type linkRec struct {
	path, target string
	status       int // 1 readable, 0 not readable, 2 unresolved
	raw          string
}

func (r linkRec) readable() bool { return r.status == 1 }

func parseLinkLine(line string) (linkRec, bool) {
	f := strings.Split(line, " ")
	if len(f) != 4 || len(f[2]) != 1 || f[2][0] < '0' || f[2][0] > '2' {
		return linkRec{}, false
	}
	p, e1 := hex.DecodeString(f[0])
	t, e2 := hex.DecodeString(f[1])
	raw, e3 := hex.DecodeString(f[3])
	if e1 != nil || e2 != nil || e3 != nil || len(p) == 0 {
		return linkRec{}, false
	}
	return linkRec{path: string(p), target: string(t), status: int(f[2][0] - '0'), raw: string(raw)}, true
}

func insideHome(home, p string) bool { return p == home || strings.HasPrefix(p, home+"/") }

// rawStaysInside: for a link readlink could not resolve, the link text alone proves it harmless only when it cannot
// leave the folder of the link: relative without any "..", or absolute inside the site folder without "..".
// (Links met on the way are links of the scanned tree themselves and are judged on their own.)
func rawStaysInside(home, raw string) bool {
	if raw == "" {
		return false
	}
	for _, c := range strings.Split(raw, "/") {
		if c == ".." {
			return false
		}
	}
	return !strings.HasPrefix(raw, "/") || insideHome(home, raw)
}

// linkEscapes: the link has to go. Outside the site folder and not readable by the site user. An unresolvable link
// goes too unless its text alone shows it stays inside (a dangling link to another site's file resolves fine with
// readlink -m, so what does not resolve at all is something the site user cannot even walk to).
func linkEscapes(home string, r linkRec) bool {
	if r.status == 2 {
		return !rawStaysInside(home, r.raw)
	}
	if insideHome(home, r.target) {
		return false
	}
	return !r.readable()
}

// rootLinkEscapes is the verdict for public/ ITSELF being a link (nothing legitimate does that): anything pointing
// out of the site folder goes, readable or not (a link to a folder the tenant can write, such as /tmp/x, would let
// the tenant fill the served tree with links this sweep never looks into).
func rootLinkEscapes(home string, r linkRec) bool {
	if r.status == 2 {
		return !rawStaysInside(home, r.raw)
	}
	return !insideHome(home, r.target)
}

var errNoReadlink = errors.New("sunucuda `readlink -m` çalışmıyor; bağlara dokunulmadı")

// linkFind runs find (-P: never follow; -H: follow the root itself, used when public/ is a link inside the site) as
// user, with script run on batches of links. Output lines go to fn.
func (l *Linux) linkFind(ctx context.Context, user, flag, public, script string, fn func(string)) error {
	args := []string{"-u", user, "--", "nice", "-n", "19", "find", flag, public, "-type", "l", "-exec", "sh", "-c", script, "sh", "{}", "+"}
	noReadlink := false
	err := runLines(ctx, l.H, "runuser", args, func(line string) error {
		if line == noReadlinkMarker {
			noReadlink = true
			return nil
		}
		fn(line)
		return nil
	})
	if noReadlink {
		return errNoReadlink
	}
	return err
}

// scanProblem decides whether a failed scan command means the scan is INCOMPLETE. find exits 1 for directories it
// could not enter (permission denied): the site user cannot enter a directory its tenant closed to itself with
// chmod, the web server cannot enter one it has no ACL on; each is covered by the other's view, and a directory
// neither can enter is not served by anybody. Everything else (timeout, runuser/find missing or killed, no readlink)
// leaves part of the tree unchecked and is reported.
func scanProblem(ctx context.Context, label string, err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errNoReadlink) {
		return err.Error()
	}
	if ctx.Err() != nil {
		return label + ": zaman aşımı"
	}
	if exitCode(err) == 1 {
		return ""
	}
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return label + ": " + msg
}

// scanLinks lists the links of one site's public/ tree in two views: the site user's (its own rights, as before) and the
// web server's (which is what Caddy follows: a tenant can close a folder to ITSELF with chmod while the web server's
// ACL entry keeps working, so a link there is invisible to the first view). Links only the web server's view found
// are judged by the site user's script too. incomplete lists what could not be checked.
func (l *Linux) scanLinks(ctx context.Context, id, home, public string) (recs []linkRec, incomplete []string) {
	seen := map[string]bool{}
	note := func(label string, err error) {
		if m := scanProblem(ctx, label, err); m != "" {
			incomplete = append(incomplete, m)
		}
	}
	collect := func(line string) {
		if r, ok := parseLinkLine(line); ok && !seen[r.path] {
			seen[r.path] = true
			recs = append(recs, r)
		}
	}
	flag := "-P"
	note("site kullanıcısı görünümü", l.linkFind(ctx, id, flag, public, linkScript, collect))
	// public/ itself replaced by a link INSIDE the site: find -P stops at the link and never looks into it, Caddy
	// follows it. Look again through it (-H follows only the root).
	for _, r := range recs {
		if r.path == public && !rootLinkEscapes(home, r) {
			flag = "-H"
		}
	}
	if flag == "-H" {
		note("site kullanıcısı görünümü (public bağı)", l.linkFind(ctx, id, flag, public, linkScript, collect))
	}
	// the web server's view: paths only, then judged as the site user
	var extra []string
	err := l.linkFind(ctx, webUser, flag, public, hexPathScript, func(line string) {
		if b, e := hex.DecodeString(line); e == nil && len(b) > 0 && !seen[string(b)] {
			seen[string(b)] = true
			extra = append(extra, string(b))
		}
	})
	note("web sunucusu görünümü", err)
	for len(extra) > 0 {
		n := min(linkChunk, len(extra))
		args := append([]string{"-u", id, "--", "sh", "-c", linkScript, "sh"}, extra[:n]...)
		extra = extra[n:]
		noReadlink := false
		e := runLines(ctx, l.H, "runuser", args, func(line string) error {
			if line == noReadlinkMarker {
				noReadlink = true
			} else if r, ok := parseLinkLine(line); ok {
				recs = append(recs, r)
			}
			return nil
		})
		if noReadlink {
			e = errNoReadlink
		}
		note("web sunucusunun gördüğü bağlar", e)
	}
	return recs, incomplete
}

// linkSweep checks every site once. It does not take the agent lock: a scan of a big tree can take minutes, and a
// site removed meanwhile only makes that one scan fail. Only one sweep runs at a time (a second call while one is
// running answers "nothing" at once: the panel gives up on its own timeout, the agent keeps going, and without this
// the sweeps would pile up). A sweep has a time budget; sites it did not reach are the first ones of the next sweep.
func (l *Linux) linkSweep() (sites.ExtResult, error) {
	events := []sites.LinkEvent{}
	if !l.linkMu.TryLock() {
		return jsonResult(events)
	}
	defer l.linkMu.Unlock()
	root, cancel := context.WithTimeout(context.Background(), linkBudget)
	defer cancel()
	out, err := l.H.Run(root, "", "ls", "-1", sitesRoot)
	if err != nil {
		return jsonResult(append(events, sites.LinkEvent{Scan: "site klasörü listelenemedi: " + shortErr(err)}))
	}
	var names []string
	for _, name := range strings.Fields(out) {
		if domain, e := sites.ValidateDomain(name); e == nil && domain == name {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	start := 0
	if len(names) > 0 {
		start = l.linkNext % len(names)
	}
	l.linkNext = 0
	for i := 0; i < len(names); i++ {
		name := names[(start+i)%len(names)]
		if root.Err() != nil {
			l.linkNext = (start + i) % len(names)
			events = append(events, sites.LinkEvent{Scan: fmt.Sprintf("tarama süresi doldu; %d site sonraki taramaya kaldı", len(names)-i)})
			break
		}
		events = append(events, l.sweepSiteLinks(root, name)...)
	}
	return jsonResult(events)
}

func (l *Linux) sweepSiteLinks(root context.Context, domain string) []sites.LinkEvent {
	ctx, cancel := context.WithTimeout(root, linkSiteTimeout)
	defer cancel()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	recs, incomplete := l.scanLinks(ctx, id, home, public)
	var events []sites.LinkEvent
	for _, r := range recs {
		if len(events) >= linkMaxPerSite {
			break
		}
		if r.path != public && !strings.HasPrefix(r.path, public+"/") {
			continue
		}
		if r.path == public {
			if !rootLinkEscapes(home, r) {
				continue
			}
		} else if !linkEscapes(home, r) {
			continue
		}
		// find -maxdepth 0 -type l -delete: removes the name only if it is still a link (it may have been replaced
		// since the scan), and runs as the owner, so a swapped parent directory cannot lead the delete elsewhere
		_, e := l.H.Run(root, "", "runuser", "-u", id, "--", "find", "-P", r.path, "-maxdepth", "0", "-type", "l", "-delete")
		events = append(events, sites.LinkEvent{Domain: domain, Path: strings.TrimPrefix(r.path, home+"/"), Target: r.target, Removed: e == nil})
	}
	if len(incomplete) > 0 {
		events = append(events, sites.LinkEvent{Domain: domain, Scan: strings.Join(incomplete, "; ")})
	}
	return events
}

func (l *Linux) extLinkSweep(op sites.ExtOp) (sites.ExtResult, error) {
	if op.Op != "links.sweep" {
		return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
	}
	return l.linkSweep()
}
