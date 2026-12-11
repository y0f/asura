package views

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/model"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

// proxyMonitorTypes lists the monitor types a proxy protocol can carry, using
// the same transport registry as writes and checks. DNS also needs a server,
// which the form checks against its current value.
func proxyMonitorTypes(protocol string) string {
	var types []string
	for kind := range validate.ValidMonitorTypes {
		monitor := &model.Monitor{Type: kind, Settings: json.RawMessage(`{"server":"dns.example.test"}`)}
		if model.ValidateProxyCompatibility(monitor, protocol) == nil {
			types = append(types, kind)
		}
	}
	slices.Sort(types)
	return strings.Join(types, " ")
}

func (p MonitorFormParams) proxyChoiceDisabled(proxy *storage.Proxy) bool {
	settings, _ := json.Marshal(model.DNSSettings{Server: p.DNS.Server})
	return model.ValidateProxyCompatibility(&model.Monitor{Type: p.monitorTypeOrDefault(), Settings: settings}, proxy.Protocol) != nil
}
