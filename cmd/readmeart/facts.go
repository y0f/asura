package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/apidocs"
)

type checkGroup struct {
	name  string
	types []string
}

var checkGroups = []checkGroup{
	{"Web", []string{"http", "http_multi", "websocket", "grpc"}},
	{"Network", []string{"icmp", "tcp", "udp", "dns"}},
	{"Services", []string{"postgresql", "redis", "mqtt", "smtp", "ssh"}},
	{"Expiry", []string{"tls", "domain"}},
	{"On the server", []string{"docker", "command"}},
	{"Reported", []string{"heartbeat", "manual"}},
}

// validateGroups requires every valid check type to be in exactly one group.
func validateGroups(groups []checkGroup, valid map[string]bool) error {
	grouped := make(map[string]bool)
	for _, group := range groups {
		for _, kind := range group.types {
			if !valid[kind] || grouped[kind] {
				return fmt.Errorf("unknown or repeated check type %q in group %q", kind, group.name)
			}
			grouped[kind] = true
		}
	}
	var missing []string
	for kind := range valid {
		if !grouped[kind] {
			missing = append(missing, kind)
		}
	}
	if len(missing) != 0 {
		slices.Sort(missing)
		return fmt.Errorf("add to a group in cmd/readmeart: %s", strings.Join(missing, ", "))
	}
	return nil
}

func countChannels() (int, error) {
	spec, err := apidocs.Load()
	if err != nil {
		return 0, err
	}
	if input, ok := spec.Components.Schemas.Get("ChannelInput"); ok {
		if kind, ok := input.Properties.Get("type"); ok && len(kind.Enum) != 0 {
			return len(kind.Enum), nil
		}
	}
	return 0, errors.New("openapi.yaml does not list the channel types in ChannelInput")
}
