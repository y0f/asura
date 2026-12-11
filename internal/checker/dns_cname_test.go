package checker

import (
	"context"
	"net"
	"slices"
	"testing"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/y0f/asura/v4/internal/model"
)

// addressServer answers A queries with an address, for the target itself or
// for the last of its aliases.
func addressServer(t *testing.T, aliases ...string) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	answer := func(raw []byte) []byte {
		var message dnsmessage.Message
		if err := message.Unpack(raw); err != nil || len(message.Questions) != 1 {
			return nil
		}
		question := message.Questions[0]
		message.Response, message.RecursionAvailable, message.Additionals = true, true, nil
		if question.Type == dnsmessage.TypeA {
			name := question.Name
			add := func(body dnsmessage.ResourceBody) {
				message.Answers = append(message.Answers, dnsmessage.Resource{
					Header: dnsmessage.ResourceHeader{Name: name, Class: dnsmessage.ClassINET}, Body: body,
				})
			}
			for _, alias := range aliases {
				target := dnsmessage.MustNewName(alias)
				add(&dnsmessage.CNAMEResource{CNAME: target})
				name = target
			}
			add(&dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}})
		}
		packed, err := message.Pack()
		if err != nil {
			return nil
		}
		return packed
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, peer, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			conn.WriteTo(answer(buf[:n]), peer)
		}
	}()
	return conn.LocalAddr().String()
}

func TestDNSCheckerCNAME(t *testing.T) {
	for _, tc := range []struct {
		name    string
		target  string
		aliases []string
		status  string
		records []string
	}{
		{"address only", "www.example.com", nil, "down", nil},
		{"address only, spelled differently", "WWW.example.com.", nil, "down", nil},
		{"alias", "www.example.com", []string{"cdn.example.net."}, "up", []string{"cdn.example.net."}},
		{"alias that starts with the name", "www.example.com", []string{"www.example.com.cdn.example.net."}, "up", []string{"www.example.com.cdn.example.net."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (&DNSChecker{AllowPrivate: true}).Check(context.Background(), &model.Monitor{
				Type: "dns", Target: tc.target, Timeout: 5,
				Settings: mustJSON(t, model.DNSSettings{RecordType: "CNAME", Server: addressServer(t, tc.aliases...)}),
			})
			if err != nil || got.Status != tc.status || !slices.Equal(got.DNSRecords, tc.records) {
				t.Fatalf("result=%+v err=%v, want %s with %q", got, err, tc.status, tc.records)
			}
		})
	}
}
