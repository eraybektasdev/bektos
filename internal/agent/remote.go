package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/bektos/bektos/internal/remote"
	"github.com/bektos/bektos/internal/s3"
	"github.com/bektos/bektos/internal/sites"
)

// remoteConf is root-only; the panel can set it but never read it back (a variable so tests can point it elsewhere).
var remoteConf = "/etc/bektos/remote.json"

const remoteQuickLimit = 10 * time.Minute

func (l *Linux) remoteFor(cfg remote.Config) *remote.Remote {
	var st remote.ObjectStore = s3.New(cfg.S3())
	if l.NewStore != nil {
		st = l.NewStore(cfg)
	}
	return &remote.Remote{Store: st, Cfg: cfg, Dir: backupRoot}
}

func statusOf(c remote.Config, ok bool) *sites.RemoteStatus {
	if !ok {
		return &sites.RemoteStatus{}
	}
	return &sites.RemoteStatus{Configured: true, Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, Prefix: c.Prefix,
		AccessKey: c.AccessKey, Encrypted: c.Passphrase != "", Keep: c.Keep}
}

// Remote handles off-server backup configuration and transfers.
func (l *Linux) Remote(op sites.RemoteOp) (res sites.RemoteResult, err error) {
	// set, test, list, delete: a stalled depot must not hang them for hours. The upload has no fixed ceiling: it is cut
	// only when it stops moving (uploadIdle); the panel normally starts it as a background job (backupjob.go).
	ctx, cancel := context.WithTimeout(context.Background(), remoteQuickLimit)
	defer cancel()
	cfg, ok, err := remote.Load(remoteConf)
	if err != nil {
		return res, fmt.Errorf("uzak yedek ayarı okunamadı: %w", err)
	}
	switch op.Op {
	case "status":
		return sites.RemoteResult{Status: statusOf(cfg, ok)}, nil
	case "set":
		if op.Config == nil {
			return res, fmt.Errorf("ayar eksik")
		}
		n := remote.Config{Endpoint: op.Config.Endpoint, Region: op.Config.Region, Bucket: op.Config.Bucket, Prefix: op.Config.Prefix,
			AccessKey: op.Config.AccessKey, SecretKey: op.Config.SecretKey, Passphrase: op.Config.Passphrase, Keep: op.Config.Keep}
		if n.SecretKey == "" && ok {
			n.SecretKey = cfg.SecretKey
		}
		// The panel never gets the passphrase back, so a form that leaves it blank means "unchanged", not "off": taking
		// blank literally silently turned encryption off on the next unrelated save (new copies uploaded in the clear,
		// the old .enc copies no longer openable). Turning it off needs its own explicit flag.
		if op.Config.ClearPassphrase {
			if op.Config.Passphrase != "" {
				return res, fmt.Errorf("şifreleme parolası girilip aynı anda şifreleme kapatılamaz")
			}
		} else if n.Passphrase == "" && ok {
			n.Passphrase = cfg.Passphrase
		}
		if err := n.Validate(); err != nil {
			return res, err
		}
		if err := l.remoteFor(n).Test(ctx); err != nil { // never save settings that do not work
			return res, fmt.Errorf("bağlantı denemesi başarısız, ayarlar kaydedilmedi: %w", err)
		}
		if err := remote.Save(remoteConf, n); err != nil {
			return res, err
		}
		return sites.RemoteResult{Status: statusOf(n, true)}, nil
	case "clear":
		return sites.RemoteResult{Status: &sites.RemoteStatus{}}, l.H.Remove(remoteConf)
	}
	if !ok {
		return res, fmt.Errorf("uzak yedek ayarlı değil")
	}
	r := l.remoteFor(cfg)
	if op.Op == "test" {
		if err := r.Test(ctx); err != nil {
			return res, err
		}
		return sites.RemoteResult{Status: statusOf(cfg, true)}, nil
	}
	domain, err := sites.ValidateDomain(op.Domain)
	if err != nil {
		return res, err
	}
	switch op.Op {
	case "upload":
		return res, l.uploadIdle(domain, op.Name)
	case "delete":
		return res, r.Delete(ctx, domain, op.Name)
	case "list":
		ents, err := r.List(ctx, domain)
		if err != nil {
			return res, err
		}
		for _, e := range ents {
			bi := sites.BackupInfo{Name: e.Name, Size: e.Size, Remote: true, Scope: sites.BackupScopeOf(e.Name)}
			if t, e := time.Parse("20060102150405", e.Name[:14]); e == nil {
				bi.CreatedAt = t
			}
			res.Backups = append(res.Backups, bi)
		}
		return res, nil
	}
	return res, fmt.Errorf("bilinmeyen uzak yedek işlemi")
}

// ensureArchive makes sure a backup archive is on local disk, fetching it from remote storage
// (and decrypting it) when only the remote copy exists.
func (l *Linux) ensureArchive(ctx context.Context, domain, name string) error {
	archive := backupRoot + "/" + domain + "/" + name
	if _, e := l.H.Run(ctx, "", "test", "-f", archive); e == nil {
		return nil
	}
	cfg, ok, err := remote.Load(remoteConf)
	if err != nil || !ok {
		return fmt.Errorf("yedek bulunamadı")
	}
	if err := l.remoteFor(cfg).Fetch(ctx, domain, name); err != nil {
		return fmt.Errorf("yedek yerelde yok, uzaktan alınamadı: %w", err)
	}
	return nil
}
