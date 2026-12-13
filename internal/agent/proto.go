package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/user"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// DefaultSocket is where panel-agent listens.
const DefaultSocket = "/run/bektos/agent.sock"

type Request struct {
	Op        string              `json:"op"` // provision | deploy | logs | wpinfo | deprovision | backup | backups | restore | delbackup | wpupdate | files | db | clone | push | remote | extradb
	Site      sites.Request       `json:"site"`
	Domain    string              `json:"domain,omitempty"`
	Name      string              `json:"name,omitempty"` // backup archive name
	Target    string              `json:"target,omitempty"`
	Dest      string              `json:"dest,omitempty"`    // clone: new domain
	Staging   bool                `json:"staging,omitempty"` // clone: noindex + password
	File      *sites.FileOp       `json:"file,omitempty"`
	Remote    *sites.RemoteOp     `json:"remote,omitempty"`
	Cron      *sites.CronOp       `json:"cron,omitempty"`
	PHP       *sites.PHPOp        `json:"php,omitempty"`
	FW        *sites.FirewallOp   `json:"firewall,omitempty"`
	Mail      *sites.MailOp       `json:"mail,omitempty"`
	Sec       *sites.SecurityOp   `json:"security,omitempty"`
	SFTPOp    *sites.SFTPOp       `json:"sftp,omitempty"`
	ExtraDBOp *sites.ExtraDBOp    `json:"extradb,omitempty"`
	CacheOp   *sites.CacheOp      `json:"cache,omitempty"`
	ImportOp  *sites.ImportOp     `json:"import,omitempty"`
	AppOp     *sites.AppOp        `json:"app,omitempty"`
	UpdOp     *sites.UpdOp        `json:"upd,omitempty"`
	ProtOp    *sites.ProtectOp    `json:"protect,omitempty"`
	ExtOp     *sites.ExtOp        `json:"ext,omitempty"`
	Slug      string              `json:"slug,omitempty"`
	BackupOp  *sites.BackupOp     `json:"backupop,omitempty"`
	RedirOp   *sites.RedirectOp   `json:"redirects,omitempty"`
	HostOp    *sites.HostOp       `json:"hosts,omitempty"`
	IPOp      *sites.IPBlockOp    `json:"ipblock,omitempty"`
	DBToolOp  *sites.DBToolOp     `json:"dbtools,omitempty"`
	DBRemOp   *sites.DBRemoteOp   `json:"dbremote,omitempty"`
	WPKitOp   *sites.WPKitOp      `json:"wpkit,omitempty"`
	MoveOp    *sites.MoveOp       `json:"move,omitempty"`
	PHPInstOp *sites.PHPInstallOp `json:"phpinst,omitempty"`
}

type Response struct {
	OK         bool                    `json:"ok"`
	Error      string                  `json:"error,omitempty"`
	Result     sites.Result            `json:"result,omitempty"`
	Text       string                  `json:"text,omitempty"`
	Info       *sites.WPInfo           `json:"info,omitempty"`
	DB         *sites.DBResult         `json:"db,omitempty"`
	RemoteRes  *sites.RemoteResult     `json:"remote_result,omitempty"`
	CronRes    *sites.CronResult       `json:"cron_result,omitempty"`
	PHPRes     *sites.PHPResult        `json:"php_result,omitempty"`
	FWRes      *sites.FirewallResult   `json:"firewall_result,omitempty"`
	CacheRes   *sites.CacheResult      `json:"cache_result,omitempty"`
	AppRes     *sites.AppResult        `json:"app_result,omitempty"`
	UpdRes     *sites.UpdResult        `json:"upd_result,omitempty"`
	Certs      []sites.CertInfo        `json:"certs,omitempty"`
	ProtRes    *sites.ProtectResult    `json:"protect_result,omitempty"`
	ExtRes     *sites.ExtResult        `json:"ext_result,omitempty"`
	SFTPRes    *sites.SFTPResult       `json:"sftp_result,omitempty"`
	ExtraDBRes *sites.ExtraDBResult    `json:"extradb_result,omitempty"`
	SecRes     *sites.SecurityResult   `json:"security_result,omitempty"`
	MailRes    *sites.MailResult       `json:"mail_result,omitempty"`
	UsageRes   []sites.SiteUsage       `json:"usage,omitempty"`
	Files      *sites.FileResult       `json:"files,omitempty"`
	Backup     *sites.BackupInfo       `json:"backup,omitempty"`
	Backups    []sites.BackupInfo      `json:"backups,omitempty"`
	BackupRes  *sites.BackupResult     `json:"backup_result,omitempty"`
	RedirRes   *sites.RedirectResult   `json:"redirects_result,omitempty"`
	HostRes    *sites.HostResult       `json:"hosts_result,omitempty"`
	IPRes      *sites.IPBlockResult    `json:"ipblock_result,omitempty"`
	DBToolRes  *sites.DBToolResult     `json:"dbtools_result,omitempty"`
	DBRemRes   *sites.DBRemoteStatus   `json:"dbremote_result,omitempty"`
	WPKitRes   *sites.WPKitResult      `json:"wpkit_result,omitempty"`
	MoveRes    *sites.MoveResult       `json:"move_result,omitempty"`
	PHPInstRes *sites.PHPInstallResult `json:"phpinst_result,omitempty"`
}

// Serve accepts one JSON request per connection. The socket is only reachable by
// root and the panel's group, and the peer's group is not otherwise trusted.
func Serve(sock, group string, p sites.Provisioner) error {
	if err := os.MkdirAll(dirOf(sock), 0o750); err != nil {
		return err
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	gid, err := lookupGID(group)
	if err != nil {
		return err
	}
	// the socket's directory must be traversable by the panel group too
	if err := os.Chown(dirOf(sock), 0, gid); err != nil {
		return err
	}
	if err := os.Chown(sock, 0, gid); err != nil {
		return err
	}
	if err := os.Chmod(sock, 0o660); err != nil {
		return err
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go handle(c, p)
	}
}

// recoverHandler: bir işlem paniklerse (nil/dizin hatası, crypto/rand hatası vb.) yalnız o bağlantı hata yanıtı alır;
// root ajan süreci ve diğer işlemler yaşar. `go handle` kendi gorutininde çalıştığı için yakalanmayan panik tüm
// süreci öldürürdü. Kilitler ve geri almalar işlemlerin kendi defer'leriyle açılır; yarım kalan dış etki (kısmen
// yazılmış dosya vb.) geri alınamaz, bu yüzden yanıt bunu söyler. Çağrı doğrudan ertelenen işlevden yapılmalı
// (recover yalnız orada işe yarar), bu yüzden değer parametre olarak gelir.
func recoverHandler(c net.Conn, r any) {
	if r == nil {
		return
	}
	log.Printf("agent: işlem paniği (yakalandı, süreç sürüyor): %v\n%s", r, debug.Stack())
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = json.NewEncoder(c).Encode(Response{Error: "ajan içinde beklenmeyen hata; işlem yarım kalmış olabilir, durumu kontrol edin (ayrıntı ajan günlüğünde)"})
}

func handle(c net.Conn, p sites.Provisioner) {
	defer c.Close()
	defer func() { recoverHandler(c, recover()) }()
	_ = c.SetDeadline(time.Now().Add(15 * time.Minute))
	var req Request
	dec := json.NewDecoder(limitReader(c))
	dec.DisallowUnknownFields()
	enc := json.NewEncoder(c)
	if err := dec.Decode(&req); err != nil {
		_ = enc.Encode(Response{Error: "geçersiz istek"})
		return
	}
	if isBackupLongOp(req) { // the 15 minute default would cut the answer of a big backup/restore/remote upload
		_ = c.SetDeadline(time.Now().Add(backupOpLimit + 5*time.Minute))
	}
	switch req.Op {
	case "ping": // canlılık yoklaması (panelin /health ucu): kilit ve sağlayıcıya dokunmaz, hemen yanıtlar
		_ = enc.Encode(Response{OK: true})
	case "provision":
		res, err := p.Provision(req.Site)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: res})
	case "deploy":
		res, err := p.Deploy(req.Site)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: res})
	case "wpinfo":
		info, err := p.WPInfo(req.Domain)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Info: &info})
	case "logs":
		txt, err := p.Logs(req.Domain)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Text: txt})
	case "backup":
		b, err := p.Backup(req.Domain)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Backup: &b})
	case "backups":
		l, err := p.Backups(req.Domain)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Backups: l})
	case "backupx":
		if req.BackupOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		br, err := p.BackupAdmin(req.Domain, *req.BackupOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, BackupRes: &br})
	case "backupdl":
		// Streaming reply: one JSON line (ok + size), then exactly that many raw archive bytes.
		rc, size, err := p.BackupOpen(req.Domain, req.Name)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		defer rc.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Hour)) // a multi-GB archive over a slow link
		if err := enc.Encode(Response{OK: true, Backup: &sites.BackupInfo{Name: req.Name, Size: size}}); err != nil {
			return
		}
		_, _ = io.Copy(c, io.LimitReader(rc, size))
	case "dbdump":
		// Streaming reply like backupdl: one JSON line (ok + size), then exactly that many raw bytes of gzip SQL.
		rc, size, err := p.DBDumpOpen(req.Domain, req.Name)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		defer rc.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Hour))
		if err := enc.Encode(Response{OK: true, Backup: &sites.BackupInfo{Name: req.Name, Size: size}}); err != nil {
			return
		}
		_, _ = io.Copy(c, io.LimitReader(rc, size))
	case "dbtools":
		if req.DBToolOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		if req.DBToolOp.Op == "import" || req.DBToolOp.Action == "optimize" || req.DBToolOp.Action == "repair" {
			_ = c.SetDeadline(time.Now().Add(3*time.Hour + 5*time.Minute)) // a multi-GB dump takes a while
		}
		dr, err := p.DBTools(req.Domain, *req.DBToolOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), DBToolRes: &dr}) // steps of a failed run still help
			return
		}
		_ = enc.Encode(Response{OK: true, DBToolRes: &dr})
	case "phpinst":
		if req.PHPInstOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		pr, err := p.PHPInstall(*req.PHPInstOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), PHPInstRes: &pr})
			return
		}
		_ = enc.Encode(Response{OK: true, PHPInstRes: &pr})
	case "dbremote":
		if req.DBRemOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		rr, err := p.DBRemote(*req.DBRemOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), DBRemRes: &rr})
			return
		}
		_ = enc.Encode(Response{OK: true, DBRemRes: &rr})
	case "restore":
		res, err := p.Restore(req.Domain, req.Name)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: res})
	case "firewall":
		if req.FW == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		fr, err := p.Firewall(*req.FW)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, FWRes: &fr})
	case "import":
		if req.ImportOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		ir, err := p.Import(req.Domain, *req.ImportOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: ir})
	case "ext":
		if req.ExtOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		var er sites.ExtResult
		var err error
		if req.ExtOp.Op == "catalog.install" {
			_ = c.SetDeadline(time.Now().Add(catalogInstallLimit)) // indirme + açma + composer dakikalar sürer
		}
		if req.ExtOp.Op == "links.sweep" {
			_ = c.SetDeadline(time.Now().Add(LinkSweepBudget + 5*time.Minute)) // a sweep over many sites has its own, longer budget
		}
		if ci, ok := p.(catalogInstaller); ok && req.ExtOp.Op == "catalog.install" {
			// panel bağlantıyı kapatırsa ya da süre dolarsa kurulum iptal edilir ve geri alınır (sahipsiz site kalmaz)
			ctx, cancel := connContext(c)
			er, err = ci.CatalogInstall(ctx, *req.ExtOp)
			cancel()
		} else {
			er, err = p.Ext(*req.ExtOp)
		}
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, ExtRes: &er})
	case "protect":
		if req.ProtOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		pr, err := p.Protect(req.Domain, *req.ProtOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, ProtRes: &pr})
	case "redirects":
		if req.RedirOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		rr, err := p.Redirects(req.Domain, *req.RedirOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, RedirRes: &rr})
	case "ipblock":
		if req.IPOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		ir, err := p.IPBlock(req.Domain, *req.IPOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, IPRes: &ir})
	case "hosts":
		if req.HostOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		hr, err := p.Hosts(req.Domain, *req.HostOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, HostRes: &hr})
	case "ssl":
		certs, err := p.SSL()
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Certs: certs})
	case "sysupdates":
		if req.UpdOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		ur, err := p.SysUpdates(*req.UpdOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, UpdRes: &ur})
	case "apps":
		if req.AppOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		ar, err := p.Apps(*req.AppOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, AppRes: &ar})
	case "cache":
		if req.CacheOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		cr, err := p.Cache(req.Domain, *req.CacheOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, CacheRes: &cr})
	case "sftp":
		if req.SFTPOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		fr, err := p.SFTP(req.Domain, *req.SFTPOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, SFTPRes: &fr})
	case "extradb":
		if req.ExtraDBOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		xr, err := p.ExtraDB(req.Domain, *req.ExtraDBOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, ExtraDBRes: &xr})
	case "security":
		if req.Sec == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		if req.Sec.Op == "scan" { // 15 dakikalık bağlantı bir taramayı taşıyamaz: iş kimliğiyle (scan_start/scan_status) çalışır
			_ = enc.Encode(Response{Error: "güvenlik taraması arka plan işi olarak başlatılır (scan_start), sonucu scan_status verir"})
			return
		}
		sr, err := p.Security(req.Domain, *req.Sec)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, SecRes: &sr})
	case "mail":
		if req.Mail == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		mr, err := p.Mail(*req.Mail)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, MailRes: &mr})
	case "usage":
		u, err := p.Usage()
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, UsageRes: u})
	case "php":
		if req.PHP == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		pr, err := p.PHP(req.Domain, *req.PHP)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, PHPRes: &pr})
	case "cron":
		if req.Cron == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		cr, err := p.Cron(req.Domain, *req.Cron)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, CronRes: &cr})
	case "remote":
		if req.Remote == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		rr, err := p.Remote(*req.Remote)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, RemoteRes: &rr})
	case "push":
		res, err := p.Push(req.Domain, req.Dest, req.Target)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), Result: res})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: res})
	case "clone":
		res, err := p.Clone(req.Domain, req.Dest, req.Name, req.Staging)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: res})
	case "db":
		r, err := p.DB(req.Domain, req.Target)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, DB: &r})
	case "files":
		if req.File == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		fr, err := p.Files(req.Domain, *req.File)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true, Files: &fr})
	case "wpupdate":
		res, err := p.WPUpdate(req.Domain, req.Target, req.Slug)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), Result: res})
			return
		}
		_ = enc.Encode(Response{OK: true, Result: res})
	case "wpkit":
		if req.WPKitOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		kr, err := p.WPKit(req.Domain, *req.WPKitOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), WPKitRes: &kr})
			return
		}
		_ = enc.Encode(Response{OK: true, WPKitRes: &kr})
	case "move":
		if req.MoveOp == nil {
			_ = enc.Encode(Response{Error: "geçersiz istek"})
			return
		}
		if req.MoveOp.Op == "rename" || req.MoveOp.Op == "import" {
			_ = c.SetDeadline(time.Now().Add(3*time.Hour + 5*time.Minute)) // yedek + kopya + geri alma, büyük sitelerde uzun sürer
		}
		mr, err := p.Move(req.Domain, *req.MoveOp)
		if err != nil {
			_ = enc.Encode(Response{Error: err.Error(), MoveRes: &mr})
			return
		}
		_ = enc.Encode(Response{OK: true, MoveRes: &mr})
	case "delbackup":
		if err := p.DeleteBackup(req.Domain, req.Name); err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true})
	case "deprovision":
		if err := p.Deprovision(req.Domain); err != nil {
			_ = enc.Encode(Response{Error: err.Error()})
			return
		}
		_ = enc.Encode(Response{OK: true})
	default:
		_ = enc.Encode(Response{Error: "bilinmeyen işlem"})
	}
}

// Client implements sites.Provisioner by talking to panel-agent.
type Client struct{ Socket string }

func (c Client) call(req Request) (Response, error) { return c.callFor(req, 15*time.Minute) }

// backupCallLimit is how long the panel waits for a backup, restore, backup-manager or remote-upload answer: a little
// longer than the agent's own bound (backupOpLimit), so the agent never keeps working after the panel gave up.
const backupCallLimit = backupOpLimit + 10*time.Minute

// isBackupLongOp tells the requests that may legitimately run for hours: archiving, restoring or copying a multi-GB site.
func isBackupLongOp(req Request) bool {
	switch req.Op {
	case "backup", "restore", "backupx":
		return true
	case "remote":
		return req.Remote != nil && req.Remote.Op == "upload"
	}
	return false
}

// callFor is call with its own deadline (a multi-GB SQL import runs far longer than the usual 15 minutes).
func (c Client) callFor(req Request, d time.Duration) (Response, error) {
	conn, err := net.DialTimeout("unix", c.Socket, 5*time.Second)
	if err != nil {
		return Response{}, fmt.Errorf("panel-agent'a bağlanılamadı: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(d))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Response{}, err
	}
	if !resp.OK {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

// pingTimeout: ajan bu sürede yanıt vermezse panel /health ucu "degraded" der.
var pingTimeout = 3 * time.Second // var: tests shorten it

// Ping asks the agent whether it is alive: nil when it answered (an older agent that does not know the op still
// answers, with an error text, and counts as alive); an error when the socket is missing, refused or silent.
func (c Client) Ping() error {
	resp, err := c.callFor(Request{Op: "ping"}, pingTimeout)
	if err != nil && resp.Error != "" {
		return nil // the agent replied
	}
	return err
}

func (c Client) Provision(r sites.Request) (sites.Result, error) {
	resp, err := c.call(Request{Op: "provision", Site: r})
	return resp.Result, err
}

func (c Client) Deploy(r sites.Request) (sites.Result, error) {
	resp, err := c.call(Request{Op: "deploy", Site: r})
	return resp.Result, err
}

func (c Client) WPInfo(domain string) (sites.WPInfo, error) {
	resp, err := c.call(Request{Op: "wpinfo", Domain: domain})
	if err != nil || resp.Info == nil {
		return sites.WPInfo{}, err
	}
	return *resp.Info, nil
}

func (c Client) Logs(domain string) (string, error) {
	resp, err := c.call(Request{Op: "logs", Domain: domain})
	return resp.Text, err
}

func (c Client) Deprovision(domain string) error {
	_, err := c.call(Request{Op: "deprovision", Domain: domain})
	return err
}

func (c Client) Backup(domain string) (sites.BackupInfo, error) {
	resp, err := c.callFor(Request{Op: "backup", Domain: domain}, backupCallLimit)
	if err != nil || resp.Backup == nil {
		return sites.BackupInfo{}, err
	}
	return *resp.Backup, nil
}

// SupportsBackupJobs: the agent runs backup, restore and the remote copy as background jobs (backupjob.go).
func (Client) SupportsBackupJobs() bool { return true }

func (c Client) Backups(domain string) ([]sites.BackupInfo, error) {
	resp, err := c.call(Request{Op: "backups", Domain: domain})
	return resp.Backups, err
}

func (c Client) BackupAdmin(domain string, op sites.BackupOp) (sites.BackupResult, error) {
	resp, err := c.callFor(Request{Op: "backupx", Domain: domain, BackupOp: &op}, backupCallLimit)
	if err != nil || resp.BackupRes == nil {
		return sites.BackupResult{}, err
	}
	return *resp.BackupRes, nil
}

// BackupOpen streams an archive from the agent: a JSON status line, then the raw bytes. The caller closes the reader.
func (c Client) BackupOpen(domain, name string) (io.ReadCloser, int64, error) {
	return c.openStream(Request{Op: "backupdl", Domain: domain, Name: name})
}

// DBDumpOpen streams a gzip SQL dump the same way; the agent deletes its temporary copy when the stream ends.
func (c Client) DBDumpOpen(domain, db string) (io.ReadCloser, int64, error) {
	return c.openStream(Request{Op: "dbdump", Domain: domain, Name: db})
}

func (c Client) openStream(req Request) (io.ReadCloser, int64, error) {
	conn, err := net.DialTimeout("unix", c.Socket, 5*time.Second)
	if err != nil {
		return nil, 0, fmt.Errorf("panel-agent'a bağlanılamadı: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Hour))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		conn.Close()
		return nil, 0, err
	}
	br := bufio.NewReader(conn)
	line, err := br.ReadBytes('\n')
	if err != nil {
		conn.Close()
		return nil, 0, fmt.Errorf("panel-agent yanıtı okunamadı: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		conn.Close()
		return nil, 0, err
	}
	if !resp.OK || resp.Backup == nil {
		conn.Close()
		return nil, 0, errors.New(resp.Error)
	}
	return &streamBody{Reader: io.LimitReader(br, resp.Backup.Size), c: conn}, resp.Backup.Size, nil
}

type streamBody struct {
	io.Reader
	c net.Conn
}

func (s *streamBody) Close() error { return s.c.Close() }

func (c Client) Restore(domain, name string) (sites.Result, error) {
	resp, err := c.callFor(Request{Op: "restore", Domain: domain, Name: name}, backupCallLimit)
	return resp.Result, err
}

func (c Client) Firewall(op sites.FirewallOp) (sites.FirewallResult, error) {
	resp, err := c.call(Request{Op: "firewall", FW: &op})
	if err != nil || resp.FWRes == nil {
		return sites.FirewallResult{}, err
	}
	return *resp.FWRes, nil
}

func (c Client) Import(domain string, op sites.ImportOp) (sites.Result, error) {
	resp, err := c.call(Request{Op: "import", Domain: domain, ImportOp: &op})
	if err != nil {
		return sites.Result{}, err
	}
	return resp.Result, nil
}

func (c Client) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	d := 15 * time.Minute
	if op.Op == "catalog.install" {
		d = catalogInstallLimit
	}
	if op.Op == "links.sweep" {
		d = LinkSweepBudget + 10*time.Minute
	}
	resp, err := c.callFor(Request{Op: "ext", ExtOp: &op}, d)
	if err != nil || resp.ExtRes == nil {
		return sites.ExtResult{}, err
	}
	return *resp.ExtRes, nil
}

func (c Client) Protect(domain string, op sites.ProtectOp) (sites.ProtectResult, error) {
	resp, err := c.call(Request{Op: "protect", Domain: domain, ProtOp: &op})
	if err != nil || resp.ProtRes == nil {
		return sites.ProtectResult{}, err
	}
	return *resp.ProtRes, nil
}

func (c Client) Redirects(domain string, op sites.RedirectOp) (sites.RedirectResult, error) {
	resp, err := c.call(Request{Op: "redirects", Domain: domain, RedirOp: &op})
	if err != nil || resp.RedirRes == nil {
		return sites.RedirectResult{}, err
	}
	return *resp.RedirRes, nil
}

func (c Client) IPBlock(domain string, op sites.IPBlockOp) (sites.IPBlockResult, error) {
	resp, err := c.call(Request{Op: "ipblock", Domain: domain, IPOp: &op})
	if err != nil || resp.IPRes == nil {
		return sites.IPBlockResult{}, err
	}
	return *resp.IPRes, nil
}

func (c Client) DBTools(domain string, op sites.DBToolOp) (sites.DBToolResult, error) {
	d := 15 * time.Minute
	if op.Op == "import" || op.Action == "optimize" || op.Action == "repair" {
		d = 3*time.Hour + 10*time.Minute
	}
	resp, err := c.callFor(Request{Op: "dbtools", Domain: domain, DBToolOp: &op}, d)
	var out sites.DBToolResult
	if resp.DBToolRes != nil {
		out = *resp.DBToolRes
	}
	return out, err
}

func (c Client) PHPInstall(op sites.PHPInstallOp) (sites.PHPInstallResult, error) {
	resp, err := c.call(Request{Op: "phpinst", PHPInstOp: &op})
	var out sites.PHPInstallResult
	if resp.PHPInstRes != nil {
		out = *resp.PHPInstRes
	}
	return out, err
}

func (c Client) DBRemote(op sites.DBRemoteOp) (sites.DBRemoteStatus, error) {
	resp, err := c.call(Request{Op: "dbremote", DBRemOp: &op})
	var out sites.DBRemoteStatus
	if resp.DBRemRes != nil {
		out = *resp.DBRemRes
	}
	return out, err
}

func (c Client) Hosts(domain string, op sites.HostOp) (sites.HostResult, error) {
	resp, err := c.call(Request{Op: "hosts", Domain: domain, HostOp: &op})
	if err != nil || resp.HostRes == nil {
		return sites.HostResult{}, err
	}
	return *resp.HostRes, nil
}

func (c Client) SSL() ([]sites.CertInfo, error) {
	resp, err := c.call(Request{Op: "ssl"})
	if err != nil {
		return nil, err
	}
	return resp.Certs, nil
}

func (c Client) SysUpdates(op sites.UpdOp) (sites.UpdResult, error) {
	resp, err := c.call(Request{Op: "sysupdates", UpdOp: &op})
	if err != nil || resp.UpdRes == nil {
		return sites.UpdResult{}, err
	}
	return *resp.UpdRes, nil
}

func (c Client) Apps(op sites.AppOp) (sites.AppResult, error) {
	resp, err := c.call(Request{Op: "apps", AppOp: &op})
	if err != nil || resp.AppRes == nil {
		return sites.AppResult{}, err
	}
	return *resp.AppRes, nil
}

func (c Client) Cache(domain string, op sites.CacheOp) (sites.CacheResult, error) {
	resp, err := c.call(Request{Op: "cache", Domain: domain, CacheOp: &op})
	if err != nil || resp.CacheRes == nil {
		return sites.CacheResult{}, err
	}
	return *resp.CacheRes, nil
}

func (c Client) SFTP(domain string, op sites.SFTPOp) (sites.SFTPResult, error) {
	resp, err := c.call(Request{Op: "sftp", Domain: domain, SFTPOp: &op})
	if err != nil || resp.SFTPRes == nil {
		return sites.SFTPResult{}, err
	}
	return *resp.SFTPRes, nil
}

func (c Client) ExtraDB(domain string, op sites.ExtraDBOp) (sites.ExtraDBResult, error) {
	resp, err := c.call(Request{Op: "extradb", Domain: domain, ExtraDBOp: &op})
	if err != nil || resp.ExtraDBRes == nil {
		return sites.ExtraDBResult{}, err
	}
	return *resp.ExtraDBRes, nil
}

func (c Client) Security(domain string, op sites.SecurityOp) (sites.SecurityResult, error) {
	resp, err := c.call(Request{Op: "security", Domain: domain, Sec: &op})
	if err != nil || resp.SecRes == nil {
		return sites.SecurityResult{}, err
	}
	return *resp.SecRes, nil
}

func (c Client) Mail(op sites.MailOp) (sites.MailResult, error) {
	resp, err := c.call(Request{Op: "mail", Mail: &op})
	if err != nil || resp.MailRes == nil {
		return sites.MailResult{}, err
	}
	return *resp.MailRes, nil
}

func (c Client) Usage() ([]sites.SiteUsage, error) {
	resp, err := c.call(Request{Op: "usage"})
	if err != nil {
		return nil, err
	}
	return resp.UsageRes, nil
}

func (c Client) PHP(domain string, op sites.PHPOp) (sites.PHPResult, error) {
	resp, err := c.call(Request{Op: "php", Domain: domain, PHP: &op})
	if err != nil || resp.PHPRes == nil {
		return sites.PHPResult{}, err
	}
	return *resp.PHPRes, nil
}

func (c Client) Cron(domain string, op sites.CronOp) (sites.CronResult, error) {
	resp, err := c.call(Request{Op: "cron", Domain: domain, Cron: &op})
	if err != nil || resp.CronRes == nil {
		return sites.CronResult{}, err
	}
	return *resp.CronRes, nil
}

func (c Client) Remote(op sites.RemoteOp) (sites.RemoteResult, error) {
	req := Request{Op: "remote", Remote: &op}
	d := 15 * time.Minute
	if isBackupLongOp(req) {
		d = backupCallLimit
	}
	resp, err := c.callFor(req, d)
	if err != nil || resp.RemoteRes == nil {
		return sites.RemoteResult{}, err
	}
	return *resp.RemoteRes, nil
}

func (c Client) Push(src, dst, what string) (sites.Result, error) {
	resp, err := c.call(Request{Op: "push", Domain: src, Dest: dst, Target: what})
	return resp.Result, err
}

func (c Client) Clone(src, dst, backup string, staging bool) (sites.Result, error) {
	resp, err := c.call(Request{Op: "clone", Domain: src, Dest: dst, Name: backup, Staging: staging})
	return resp.Result, err
}

func (c Client) DB(domain, op string) (sites.DBResult, error) {
	resp, err := c.call(Request{Op: "db", Domain: domain, Target: op})
	if err != nil || resp.DB == nil {
		return sites.DBResult{}, err
	}
	return *resp.DB, nil
}

func (c Client) Files(domain string, op sites.FileOp) (sites.FileResult, error) {
	resp, err := c.call(Request{Op: "files", Domain: domain, File: &op})
	if err != nil || resp.Files == nil {
		return sites.FileResult{}, err
	}
	return *resp.Files, nil
}

func (c Client) WPUpdate(domain, target, slug string) (sites.Result, error) {
	resp, err := c.call(Request{Op: "wpupdate", Domain: domain, Target: target, Slug: slug})
	return resp.Result, err
}

// WPKit: search, users and dry runs answer quickly; installs, replaces and policy updates may take a while.
func (c Client) Move(domain string, op sites.MoveOp) (sites.MoveResult, error) {
	d := 5 * time.Minute
	if op.Op == "rename" || op.Op == "import" {
		d = 3*time.Hour + 10*time.Minute
	}
	resp, err := c.callFor(Request{Op: "move", Domain: domain, MoveOp: &op}, d)
	var out sites.MoveResult
	if resp.MoveRes != nil {
		out = *resp.MoveRes
	}
	return out, err
}

func (c Client) WPKit(domain string, op sites.WPKitOp) (sites.WPKitResult, error) {
	d := 5 * time.Minute
	if op.Op == "replace" || op.Op == "policy_run" || op.Op == "install" {
		d = 3*time.Hour + 10*time.Minute
	}
	resp, err := c.callFor(Request{Op: "wpkit", Domain: domain, WPKitOp: &op}, d)
	var out sites.WPKitResult
	if resp.WPKitRes != nil {
		out = *resp.WPKitRes
	}
	return out, err
}

func (c Client) DeleteBackup(domain, name string) error {
	_, err := c.call(Request{Op: "delbackup", Domain: domain, Name: name})
	return err
}

func lookupGID(name string) (int, error) {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(g.Gid)
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

func limitReader(c net.Conn) *limited { return &limited{c: c, n: 8 << 20} }

type limited struct {
	c net.Conn
	n int
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("istek çok büyük")
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.c.Read(p)
	l.n -= n
	return n, err
}
