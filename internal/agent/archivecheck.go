package agent

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"regexp"
	"strings"
)

// Root unpacks archives that did not necessarily come from this agent (an uploaded or fetched backup, a clone source, a
// customer's migration archive). GNU tar writes a member through a symlink it created earlier in the same archive, so
// an archive holding `public -> /etc` followed by `public/ld.so.preload` makes root write outside the stage folder.
// Nothing a real backup holds has a path below a link (tar never follows links when it packs), so such an archive is
// refused before anything is extracted. Links that only sit in the tree (an uploads symlink, say) stay allowed.

// archiveMember is one entry of a `tar -tv` listing. A line holds free text the archive author controls (the name, and
// for links the target, either of which may contain " -> " or " link to "), so for a link every possible name/target
// split is kept in names and all of them are treated as link names (conservative).
type archiveMember struct {
	names []string
	link  bool // symlink or hard link
}

// tarVerboseLine matches `tar -tv --numeric-owner` lines: "<mode> <uid>/<gid> <size> <date> <time> <rest>". The owner is
// numeric so a user/group name with spaces cannot shift the columns.
var tarVerboseLine = regexp.MustCompile(`^(\S)\S{9} +\d+/\d+ +\S+ +\d{4}-\d\d-\d\d \d\d:\d\d(?::\d\d)? (.+)$`)

// splitAll returns every prefix of s that ends right before an occurrence of sep (all possible name candidates).
func splitAll(s, sep string) []string {
	var out []string
	for off := 0; ; {
		i := strings.Index(s[off:], sep)
		if i < 0 {
			return out
		}
		out = append(out, s[:off+i])
		off += i + 1
	}
}

// maxArchiveDirs bounds the memory of the link check: it remembers one 8 byte hash per distinct folder and per link
// name, not per member, so even a multi-million member archive is cheap; more distinct folders than this is an error.
const maxArchiveDirs = 3_000_000

// archiveScanner is the streaming form of the link check: members are fed one at a time (feed / feedZip) and only hashes
// of folder prefixes and of link names are kept, so a listing of any length is checked with bounded memory and nothing
// has to be truncated (OSHost.Run would keep only its first MiB). A hash collision can only refuse a harmless archive.
type archiveScanner struct {
	seed  maphash.Seed
	dirs  map[uint64]struct{} // every proper folder prefix of every member name
	links map[uint64]struct{} // every candidate link name
	bad   string              // first reason found ("" = nothing wrong so far)
}

func newArchiveScanner() *archiveScanner {
	return &archiveScanner{seed: maphash.MakeSeed(), dirs: map[uint64]struct{}{}, links: map[uint64]struct{}{}}
}

// errArchiveRefused stops the listing command as soon as the scanner has found a reason to refuse.
var errArchiveRefused = errors.New("arşiv reddedildi")

// splitPath drops empty and "." segments.
func splitPath(n string) []string {
	var parts []string
	for _, p := range strings.Split(n, "/") {
		if p != "" && p != "." {
			parts = append(parts, p)
		}
	}
	return parts
}

// add checks one member (all its name candidates) against everything seen before and remembers it.
func (a *archiveScanner) add(m archiveMember) {
	if a.bad != "" {
		return
	}
	for _, n := range m.names {
		parts := splitPath(n)
		for _, p := range parts {
			if p == ".." {
				a.bad = "arşivde üst klasöre çıkan yol var: " + n
				return
			}
		}
		for i := 1; i < len(parts); i++ { // proper prefixes: the folders this member lives below
			h := maphash.String(a.seed, strings.Join(parts[:i], "/"))
			if _, isLink := a.links[h]; isLink {
				a.bad = "arşivde bağlantının altına açılan yol var: " + n
				return
			}
			a.dirs[h] = struct{}{}
		}
		if m.link && len(parts) > 0 {
			h := maphash.String(a.seed, strings.Join(parts, "/"))
			if _, below := a.dirs[h]; below { // a member that came earlier already lives below this link
				a.bad = "arşivde bağlantının altına açılan yol var (bağlantı: " + n + ")"
				return
			}
			a.links[h] = struct{}{}
		}
	}
	if len(a.dirs)+len(a.links) > maxArchiveDirs {
		a.bad = "arşivde çok fazla klasör/bağlantı var; denetlenemedi"
	}
}

// feed takes one line of `tar -tv --numeric-owner` output. A non-empty line that does not match the expected shape makes the
// whole listing unparseable and the archive is refused: a forged or shifted line could hide a member.
func (a *archiveScanner) feed(line string) error {
	if a.bad == "" {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) != "" {
			if mem, ok := tarVerboseMember(line); !ok {
				a.bad = "arşiv dökümü ayrıştırılamadı (beklenmeyen satır biçimi)"
			} else {
				a.add(mem)
			}
		}
	}
	if a.bad != "" {
		return errArchiveRefused
	}
	return nil
}

// tarVerboseMember parses one GNU `tar -tv --numeric-owner` line.
func tarVerboseMember(line string) (archiveMember, bool) {
	m := tarVerboseLine.FindStringSubmatch(line)
	if m == nil {
		return archiveMember{}, false
	}
	rest := m[2]
	mem := archiveMember{link: m[1] == "l" || m[1] == "h"}
	switch m[1] {
	case "l":
		mem.names = splitAll(rest, " -> ")
	case "h":
		mem.names = splitAll(rest, " link to ")
	}
	if len(mem.names) == 0 {
		mem.names = []string{rest} // regular member, or a link line without its separator (kept whole, conservative)
	}
	return mem, true
}

// zipInfoEntry matches an entry line of `zipinfo -s` ("unzip -Z -s"): perms, version, creator OS, size, type, method,
// date, time, then the name (zipinfo prints control characters in names as ^J / ?, so a name cannot start a new line).
var zipInfoEntry = regexp.MustCompile(`^(\S+)\s+\S+\s+\S+\s+\d+\s+\S+\s+\S+\s+\S+\s+\d\d:\d\d(?::\d\d)?\s(.*)$`)

// zipInfoOther matches the lines of `zipinfo -s` that are not entries: header, summary, empty archive.
var zipInfoOther = regexp.MustCompile(`^(Archive:  |Zip file size: |\d+ files?, |Empty zipfile\.)`)

// feedZip takes one line of `zipinfo -s` output. Entry lines go through the same checks as a tar member (a link is a
// symlink entry, perms starting with "l"); backslashes count as separators, as some zip tools write them. Any other line
// that is not a known header/summary makes the listing unparseable (refused).
func (a *archiveScanner) feedZip(line string) error {
	if a.bad == "" {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.TrimSpace(line) == "" || zipInfoOther.MatchString(line):
		default:
			m := zipInfoEntry.FindStringSubmatch(line)
			if m == nil {
				a.bad = "arşiv dökümü ayrıştırılamadı (beklenmeyen satır biçimi)"
			} else {
				a.add(archiveMember{names: []string{strings.ReplaceAll(m[2], "\\", "/")}, link: strings.HasPrefix(m[1], "l")})
			}
		}
	}
	if a.bad != "" {
		return errArchiveRefused
	}
	return nil
}

// tarVerboseMembers parses a whole GNU `tar -tv --numeric-owner` listing (kept for tests and small inputs).
func tarVerboseMembers(listing string) (members []archiveMember, ok bool) {
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		mem, ok := tarVerboseMember(line)
		if !ok {
			return nil, false
		}
		members = append(members, mem)
	}
	return members, true
}

// unsafeArchive explains why a whole listing must not be extracted as root, or returns "".
func unsafeArchive(listing string) string {
	a := newArchiveScanner()
	for _, line := range strings.Split(listing, "\n") {
		if a.feed(line) != nil {
			break
		}
	}
	return a.bad
}

// checkArchiveLinks lists archive (gz: it is a gzip tar, else tar picks the compression itself) and refuses it when
// extraction as root could leave the target folder. Call it before every extraction of such an archive. The listing is
// streamed (runLines): an archive of any size is checked completely, never on a truncated view.
func (l *Linux) checkArchiveLinks(ctx context.Context, archive string, gz bool) error {
	flag := "-tvf"
	if gz {
		flag = "-tvzf"
	}
	a := newArchiveScanner()
	err := runLines(ctx, l.H, "tar", []string{flag, archive, "--numeric-owner", "--quoting-style=escape"}, a.feed)
	if a.bad != "" {
		return fmt.Errorf("%s; işlem yapılmadı", a.bad)
	}
	if err != nil {
		return fmt.Errorf("arşiv içeriği denetlenemedi: %w", err)
	}
	return nil
}

// checkZipLinks is checkArchiveLinks for a .zip that root is about to unpack with `unzip`: the same refusal of a
// member below a link and of ".." paths, from a streamed `zipinfo -s` listing.
func (l *Linux) checkZipLinks(ctx context.Context, archive string) error {
	a := newArchiveScanner()
	err := runLines(ctx, l.H, "zipinfo", []string{"-s", "--", archive}, a.feedZip)
	if a.bad != "" {
		return fmt.Errorf("%s; işlem yapılmadı", a.bad)
	}
	if err != nil {
		return fmt.Errorf("arşiv içeriği denetlenemedi: %w", err)
	}
	return nil
}

// archiveListMax (a var only so a test can lower it) caps what tarNames collects (bytes of member names): a complete listing or an explicit error, never a cut one.
var archiveListMax = 64 << 20

// errListTooBig is returned by tarNames when the member list exceeds archiveListMax.
var errListTooBig = errors.New("arşivdeki dosya listesi çok büyük")

// tarNames returns the member names of a gzip tar, one per line, complete. OSHost.Run would keep only the first MiB of a
// huge listing and the callers (which look for db.sql, public/wp-config.php ...) would then wrongly reject a good archive
// or miss an entry, so the names are streamed and collected here, up to archiveListMax.
func (l *Linux) tarNames(ctx context.Context, archive string) (string, error) {
	var sb strings.Builder
	err := runLines(ctx, l.H, "tar", []string{"-tzf", archive}, func(line string) error {
		if sb.Len()+len(line)+1 > archiveListMax {
			return errListTooBig
		}
		sb.WriteString(line)
		sb.WriteByte('\n')
		return nil
	})
	if errors.Is(err, errListTooBig) {
		return "", fmt.Errorf("%w (en fazla %d MiB); işlem yapılmadı", errListTooBig, archiveListMax>>20)
	}
	return strings.TrimRight(sb.String(), "\n"), err
}
