package sites

import "fmt"

// MaxFileBytes bounds what the panel will read or write through the file manager.
const MaxFileBytes = 5 << 20

// FileOp is one file-manager operation inside a site's web root.
type FileOp struct {
	Op   string `json:"op"` // list | read | write | mkdir | rename | delete
	Path string `json:"path"`
	To   string `json:"to,omitempty"` // rename target
	Data []byte `json:"data,omitempty"`
}

type FileEntry struct {
	Name    string `json:"name"`
	Type    string `json:"type"` // dir | file | link | other
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	Mode    string `json:"mode"`
}

type FileResult struct {
	Entries []FileEntry `json:"entries,omitempty"`
	Data    []byte      `json:"data,omitempty"`
	Size    int64       `json:"size,omitempty"`
}

var errFilesDry = fmt.Errorf("dry-run modunda dosya yöneticisi çalışmaz (-agent-socket verin)")

func (DryRun) Files(string, FileOp) (FileResult, error) { return FileResult{}, errFilesDry }
