package sites

import "testing"

func TestBackupNameScopes(t *testing.T) {
	for n, want := range map[string]string{"20260101000000.tar.gz": "all", "20260101000000-files.tar.gz": "files", "20260101000000-db.tar.gz": "db"} {
		if !ValidBackupName(n) || BackupScopeOf(n) != want {
			t.Errorf("%s: valid=%v scope=%s", n, ValidBackupName(n), BackupScopeOf(n))
		}
	}
	for _, n := range []string{"20260101000000-x.tar.gz", "20260101000000-db-files.tar.gz", "2026010100000-db.tar.gz", "../20260101000000.tar.gz", "20260101000000-db.tar.gz/a", "20260101000000-db.tar.gz\n", ""} {
		if ValidBackupName(n) {
			t.Errorf("accepted %q", n)
		}
	}
	if BackupSuffix("files") != "-files" || BackupSuffix("db") != "-db" || BackupSuffix("all") != "" || BackupSuffix("") != "" {
		t.Error("suffix")
	}
}

func TestBackupPathValidation(t *testing.T) {
	ok := map[string]string{"a": "a", "wp-content/uploads/": "wp-content/uploads", "wp-content/uploads/2024/b ğ.jpg": "wp-content/uploads/2024/b ğ.jpg", ".htaccess": ".htaccess"}
	for in, want := range ok {
		if got, err := ValidBackupPath(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "/", "/etc", "..", "a/..", "../a", "a/../b", "a//b", "./a", "a/./b", "a*", "a?", "[a]", "a\\b", "a\x00", "a\nb", "a\tb", "a\x7f"} {
		if _, err := ValidBackupPath(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
	long := make([]byte, 513)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := ValidBackupPath(string(long)); err == nil {
		t.Error("accepted 513 bytes")
	}
	if d, err := ValidBackupDir(""); err != nil || d != "" {
		t.Error("root")
	}
	if d, err := ValidBackupDir("/"); err != nil || d != "" {
		t.Error("slash root")
	}
	if _, err := ValidBackupDir("../x"); err == nil {
		t.Error("dir traversal")
	}
}

func TestValidateBackupOp(t *testing.T) {
	good := []BackupOp{{Op: "create"}, {Op: "create", Scope: "db"}, {Op: "get_keep"}, {Op: "set_keep", Keep: 60},
		{Op: "entries", Name: "20260101000000.tar.gz"}, {Op: "restore_path", Name: "20260101000000-files.tar.gz", Path: "a/b"}}
	for _, op := range good {
		if err := ValidateBackupOp(op); err != nil {
			t.Errorf("%+v: %v", op, err)
		}
	}
	bad := []BackupOp{{}, {Op: "x"}, {Op: "create", Scope: "x"}, {Op: "set_keep"}, {Op: "set_keep", Keep: 61}, {Op: "entries"},
		{Op: "entries", Name: "20260101000000.tar.gz", Path: ".."}, {Op: "restore_path", Name: "20260101000000.tar.gz"}, {Op: "restore_path", Path: "a"}}
	for _, op := range bad {
		if err := ValidateBackupOp(op); err == nil {
			t.Errorf("accepted %+v", op)
		}
	}
}
