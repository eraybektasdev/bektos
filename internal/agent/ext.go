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
	case "traffic":
		return l.extTraffic(op)
	case "adminer.status", "adminer.enable", "adminer.disable":
		return l.extAdminer(op)
	case "services":
		return l.extServices()
	}
	return sites.ExtResult{}, fmt.Errorf("bilinmeyen işlem")
}
