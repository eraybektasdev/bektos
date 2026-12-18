package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// ownedFS is an optional Host capability for the places where the root agent has to create or move files INSIDE a
// directory tree a site user controls (the user can swap any directory for a symlink at any moment). Every method
// walks base -> path one component at a time with O_NOFOLLOW and then works through the directory descriptor, so no
// link in the chain can redirect the root operation (the check and the use are the same descriptor: no race).
// base must be a directory the tenant cannot rename or replace (the site home under /srv/sites).
// Hosts without it (unit-test fakes) get the plain command fallback in writeOwned / mkdirOwned / moveOut.
type ownedFS interface {
	WriteFileOwned(base, path string, data []byte, mode os.FileMode, owner string) error
	MkdirOwned(base, path string, mode os.FileMode, owner string) error
	MoveOut(base, path, dest string) error
}

// writeOwned writes path (inside base) and gives it to owner:owner, never following links.
func (l *Linux) writeOwned(ctx context.Context, base, path string, data []byte, mode os.FileMode, owner string) error {
	if w, ok := l.H.(ownedFS); ok {
		return w.WriteFileOwned(base, path, data, mode, owner)
	}
	if err := l.H.WriteFile(path, data, mode); err != nil {
		return err
	}
	_, err := l.H.Run(ctx, "", "chown", "-h", owner+":"+owner, path)
	return err
}

// readAsSite reads a file inside a site's tree as that site's own OS user. The tree is tenant-controlled: a root `cat`
// would follow a link the tenant planted (public/wp-config.php -> another site's wp-config.php) and hand root's view of
// the target to the tenant, while the kernel only lets the site user reach what that user could read anyway.
func (l *Linux) readAsSite(ctx context.Context, id, path string) (string, error) {
	return l.H.Run(ctx, "", "runuser", "-u", id, "--", "cat", "--", path)
}

// dropWebACL removes the web server's read entry from a file the site user owns (wp-config.php). It runs as the owner,
// not as root: the path sits in a tenant-controlled tree, and the owner may change the ACL of its own file anyway.
// -P skips a link at the file name itself.
func (l *Linux) dropWebACL(ctx context.Context, id, path string) error {
	_, err := l.H.Run(ctx, "", "runuser", "-u", id, "--", "setfacl", "-P", "-x", "u:"+webUser, path)
	return err
}

// mkdirOwned creates one directory (inside base) owned by owner:owner with exactly mode.
func (l *Linux) mkdirOwned(ctx context.Context, base, path string, mode os.FileMode, owner string) error {
	if w, ok := l.H.(ownedFS); ok {
		return w.MkdirOwned(base, path, mode, owner)
	}
	_, err := l.H.Run(ctx, "", "install", "-d", "-o", owner, "-g", owner, "-m", fmt.Sprintf("%04o", uint32(mode.Perm())), path)
	return err
}

// splitBeneath returns the components of path below base; ".." and empty parts are refused.
func splitBeneath(base, path string) ([]string, error) {
	rel, ok := strings.CutPrefix(filepath.Clean(path), filepath.Clean(base)+"/")
	if !ok || rel == "" {
		return nil, fmt.Errorf("%s, %s klasörünün içinde değil", path, base)
	}
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, fmt.Errorf("geçersiz yol: %s", path)
		}
	}
	return parts, nil
}

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// openParent opens base and then every directory component of path except the last, never through a link. It returns
// the parent directory descriptor (caller closes) and the last component.
func openParent(base, path string) (int, string, error) {
	parts, err := splitBeneath(base, path)
	if err != nil {
		return -1, "", err
	}
	fd, err := unix.Open(base, dirFlags, 0)
	if err != nil {
		return -1, "", fmt.Errorf("%s açılamadı: %w", base, err)
	}
	for _, c := range parts[:len(parts)-1] {
		nfd, err := unix.Openat(fd, c, dirFlags, 0)
		_ = unix.Close(fd)
		if err != nil {
			return -1, "", fmt.Errorf("%s klasörü açılamadı (sembolik bağlantı olabilir): %w", c, err)
		}
		fd = nfd
	}
	return fd, parts[len(parts)-1], nil
}

func lookupOwner(owner string) (uid, gid int, err error) {
	u, err := user.Lookup(owner)
	if err != nil {
		return 0, 0, err
	}
	if uid, err = strconv.Atoi(u.Uid); err != nil {
		return 0, 0, err
	}
	gid, err = strconv.Atoi(u.Gid)
	return uid, gid, err
}

func (OSHost) WriteFileOwned(base, path string, data []byte, mode os.FileMode, owner string) error {
	uid, gid, err := lookupOwner(owner)
	if err != nil {
		return err
	}
	dfd, name, err := openParent(base, path)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	suffix, err := randHex(6)
	if err != nil {
		return err
	}
	tmp := "." + name + "." + suffix + ".tmp"
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	if err := writeAndChmod(os.NewFile(uintptr(fd), tmp), data, mode, uid, gid); err != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		return err
	}
	if err := unix.Renameat(dfd, tmp, dfd, name); err != nil { // replaces a link at name; never follows it
		_ = unix.Unlinkat(dfd, tmp, 0)
		return err
	}
	relabelPath(path)
	return nil
}

func (OSHost) MkdirOwned(base, path string, mode os.FileMode, owner string) error {
	uid, gid, err := lookupOwner(owner)
	if err != nil {
		return err
	}
	dfd, name, err := openParent(base, path)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	if err := unix.Mkdirat(dfd, name, 0o700); err != nil && err != unix.EEXIST {
		return err
	}
	fd, err := unix.Openat(dfd, name, dirFlags, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Fchown(fd, uid, gid); err != nil {
		return err
	}
	return unix.Fchmod(fd, uint32(mode.Perm()))
}

// MoveOut copies one regular file out of the tenant tree into dest (a root-only folder; the copy is root:root 0600)
// and then removes the original. The file is opened through the no-link directory chain with O_NOFOLLOW, so
// whatever the tenant swaps in meanwhile cannot make the root agent move a file from outside the site.
func (OSHost) MoveOut(base, path, dest string) error {
	dfd, name, err := openParent(base, path)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("dosya açılamadı (sembolik bağlantı olabilir): %w", err)
	}
	src := os.NewFile(uintptr(fd), name)
	defer src.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("yalnızca normal dosyalar karantinaya alınabilir")
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, src); err == nil {
		err = out.Chmod(0o600)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dest)
		return err
	}
	var cur unix.Stat_t // only unlink what we copied: the name may have been swapped while we were reading
	if err := unix.Fstatat(dfd, name, &cur, unix.AT_SYMLINK_NOFOLLOW); err != nil || cur.Ino != st.Ino || cur.Dev != st.Dev {
		_ = os.Remove(dest)
		return fmt.Errorf("dosya işlem sırasında değişti")
	}
	return unix.Unlinkat(dfd, name, 0)
}
