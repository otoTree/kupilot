package lifecycle

import "fmt"

type Machine map[string]map[string]string

func (m Machine) Transition(current, event string) (string, error) {
	if next, ok := m[current][event]; ok {
		return next, nil
	}
	return current, fmt.Errorf("invalid transition: %s --%s--> ?", current, event)
}

var Operation = Machine{
	"pending":    {"start": "running", "cancel": "cancelled"},
	"running":    {"succeed": "succeeded", "fail": "failed", "cancel": "cancelling"},
	"cancelling": {"cancelled": "cancelled", "fail": "failed"},
}

var Provisioning = Machine{
	"draft":       {"precheck": "prechecking"},
	"prechecking": {"pass": "ready", "fail": "failed"},
	"ready":       {"start": "running"},
	"running":     {"pause": "paused", "cancel": "cancelling", "fail": "failed", "succeed": "succeeded"},
	"paused":      {"resume": "running", "cancel": "cancelling"},
	"cancelling":  {"cancelled": "cancelled", "fail": "failed"},
	"failed":      {"retry": "running"},
}

var Release = Machine{
	"draft":             {"precheck": "prechecking"},
	"prechecking":       {"fix": "draft", "approve": "awaiting_approval", "ready": "ready"},
	"awaiting_approval": {"approve": "ready", "reject": "rejected"},
	"ready":             {"schedule": "scheduled", "execute": "deploying"},
	"scheduled":         {"execute": "deploying"},
	"deploying":         {"observe": "observing", "pause": "paused", "fail": "failed", "rollback": "rolling_back"},
	"observing":         {"succeed": "succeeded", "pause": "paused", "fail": "failed"},
	"paused":            {"resume": "deploying", "rollback": "rolling_back"},
	"rolling_back":      {"succeed": "rolled_back", "fail": "rollback_failed"},
}

var Domain = Machine{
	"draft":               {"verify": "verifying"},
	"verifying":           {"pass": "verified", "fail": "verification_failed"},
	"verification_failed": {"verify": "verifying"},
	"verified":            {"provision": "provisioning"},
	"provisioning":        {"activate": "active", "fail": "provisioning_failed"},
	"provisioning_failed": {"provision": "provisioning"},
}

var Volume = Machine{
	"pending":      {"validate": "validating"},
	"validating":   {"create": "provisioning", "expand": "expanding", "delete": "deleting", "fail": "failed"},
	"provisioning": {"bind": "binding", "fail": "failed"},
	"binding":      {"mount": "mounted", "fail": "failed"},
	"mounted":      {"expand": "validating", "delete": "validating", "detach": "retained"},
	"expanding":    {"mount": "mounted", "fail": "failed"},
	"deleting":     {"retain": "retained", "delete": "deleted", "fail": "failed"},
}
