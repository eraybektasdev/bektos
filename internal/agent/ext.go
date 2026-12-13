package agent

import (
	"encoding/json"
	"fmt"

	"github.com/bektos/bektos/internal/sites"
)

func jsonResult(v any, steps ...string) (sites.ExtResult, error) {
	b, err := json.Marshal(v)
	return sites.ExtResult{Data: b, Steps: steps}, err
}

// Ext dispatches the small features that share one agent call.
func (l *Linux) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	switch op.Op {
	case "limits.get", "limits.set":
		return l.extLimits(op)
	case "wizard.options":
		return l.extWizard()
	case "wp.settings", "wp.setting", "wp.plugin", "wp.theme", "wp.login":
		return l.extWP(op)
	case "domains.list", "domains.add", "domains.del":
		return l.extDomains(op)
	case "logs.site":
		return l.extSiteLogs(op)
	case "traffic":
		return l.extTraffic(op)
	case "traffic.collect":
		return l.extTrafficCollect(op)
	case "adminer.status", "adminer.enable", "adminer.disable":
		return l.extAdminer(op)
	case "suspend.status", "suspend.on", "suspend.off":
		return l.extSuspend(op)
	case "catalog.env", "catalog.install":
		return l.extCatalog(op)
	case "ssl.retry":
		return l.extSSLRetry(op)
	case "services":
		return l.extServices()
	case "links.sweep":
		return l.extLinkSweep(op)
	case "sftpx.list", "sftpx.add", "sftpx.update", "sftpx.password", "sftpx.key", "sftpx.keyclear", "sftpx.delete", "sftpx.sweep":
		return l.extSFTPX(op)
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}
