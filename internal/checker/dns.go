package checker

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/model"
)

type DNSChecker struct {
	AllowPrivate bool
}

func (c *DNSChecker) Type() string { return "dns" }

func (c *DNSChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.DNSSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	recordType := settings.RecordType
	if recordType == "" {
		recordType = "A"
	}

	dialFn := monitorDialer(monitor, c.AllowPrivate)

	timeout := time.Duration(monitor.Timeout) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resolver := net.DefaultResolver
	// The host's own resolvers are trusted, private addresses included.
	soa := soaLookup{dial: directDialer(timeout, true)}
	if settings.Server != "" {
		server := withDefaultPort(settings.Server, "53")
		dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
			if monitor.ProxyURL != "" {
				network = "tcp"
			}
			return dialFn(ctx, network, server)
		}
		resolver = &net.Resolver{PreferGo: true, Dial: dial}
		soa.servers, soa.dial = []string{server}, dial
	}

	start := time.Now()
	records, supported, err := lookupDNSRecords(ctx, resolver, soa, recordType, monitor.Target)
	elapsed := time.Since(start).Milliseconds()

	if !supported {
		return &Result{
			Status:  "down",
			Message: fmt.Sprintf("unsupported record type: %s", recordType),
		}, nil
	}

	if err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			Message:      fmt.Sprintf("DNS lookup failed: %v", err),
		}, nil
	}

	if len(records) == 0 {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			Message:      "no records found",
		}, nil
	}

	return &Result{
		Status:       "up",
		ResponseTime: elapsed,
		DNSRecords:   records,
		Message:      fmt.Sprintf("found %d record(s)", len(records)),
	}, nil
}

func lookupDNSRecords(ctx context.Context, resolver *net.Resolver, soa soaLookup, recordType, target string) (records []string, supported bool, err error) {
	switch recordType {
	case "A":
		var addrs []net.IP
		addrs, err = resolver.LookupIP(ctx, "ip4", target)
		for _, a := range addrs {
			records = append(records, a.String())
		}
	case "AAAA":
		var addrs []net.IP
		addrs, err = resolver.LookupIP(ctx, "ip6", target)
		for _, a := range addrs {
			records = append(records, a.String())
		}
	case "CNAME":
		var cname string
		cname, err = resolver.LookupCNAME(ctx, target)
		// Without a CNAME record, the answer is the name that was looked up.
		if cname != "" && !strings.EqualFold(strings.TrimSuffix(cname, "."), strings.TrimSuffix(target, ".")) {
			records = append(records, cname)
		}
	case "MX":
		var mxs []*net.MX
		mxs, err = resolver.LookupMX(ctx, target)
		for _, mx := range mxs {
			records = append(records, fmt.Sprintf("%d %s", mx.Pref, mx.Host))
		}
	case "TXT":
		records, err = resolver.LookupTXT(ctx, target)
	case "NS":
		var nss []*net.NS
		nss, err = resolver.LookupNS(ctx, target)
		for _, ns := range nss {
			records = append(records, ns.Host)
		}
	case "SOA":
		records, err = soa.lookup(ctx, target)
	default:
		return nil, false, nil
	}
	return records, true, err
}
