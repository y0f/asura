package checker

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/y0f/asura/v4/internal/model"
)

// soaServer answers over UDP, or truncates there and answers over TCP on the
// same port.
func soaServer(t *testing.T, truncate bool, answer func(dnsmessage.Message) dnsmessage.Message) string {
	t.Helper()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp", tcp.Addr().String())
	if err != nil {
		t.Skipf("no UDP port to match the TCP one: %v", err)
	}
	t.Cleanup(func() { tcp.Close(); udp.Close() })

	reply := func(raw []byte, truncated bool) []byte {
		var query dnsmessage.Message
		if err := query.Unpack(raw); err != nil || len(query.Questions) != 1 || query.Questions[0].Type != dnsmessage.TypeSOA {
			t.Errorf("not an SOA query: %+v %v", query, err)
			return nil
		}
		message := answer(query)
		message.Response = true
		if truncated {
			message.Truncated, message.Answers = true, nil
		}
		packed, err := message.Pack()
		if err != nil {
			t.Error(err)
		}
		return packed
	}
	go func() {
		buf := make([]byte, 512)
		for {
			n, peer, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			udp.WriteTo(reply(buf[:n], truncate), peer)
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			var length [2]byte
			io.ReadFull(conn, length[:])
			raw := make([]byte, binary.BigEndian.Uint16(length[:]))
			io.ReadFull(conn, raw)
			packed := reply(raw, false)
			conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(packed))), packed...))
			conn.Close()
		}
	}()
	return tcp.Addr().String()
}

func soaAnswer(query dnsmessage.Message) dnsmessage.Message {
	query.Answers = []dnsmessage.Resource{{
		Header: dnsmessage.ResourceHeader{Name: query.Questions[0].Name, Class: dnsmessage.ClassINET},
		Body: &dnsmessage.SOAResource{
			NS: dnsmessage.MustNewName("ns1.example.com."), MBox: dnsmessage.MustNewName("admin.example.com."),
			Serial: 2024010101, Refresh: 7200, Retry: 3600, Expire: 1209600, MinTTL: 300,
		},
	}}
	return query
}

func TestDNSCheckerSOA(t *testing.T) {
	const record = "ns1.example.com. admin.example.com. 2024010101 7200 3600 1209600 300"
	for _, tc := range []struct {
		name            string
		truncate        bool
		answer          func(dnsmessage.Message) dnsmessage.Message
		status, message string
	}{
		{"answer", false, soaAnswer, "up", "found 1 record(s)"},
		{"truncated answer is retried over TCP", true, soaAnswer, "up", "found 1 record(s)"},
		{"no records", false, func(m dnsmessage.Message) dnsmessage.Message { return m }, "down", "no records found"},
		{"unknown domain", false, func(m dnsmessage.Message) dnsmessage.Message {
			m.RCode = dnsmessage.RCodeNameError
			return m
		}, "down", "no such host"},
		{"server failure", false, func(m dnsmessage.Message) dnsmessage.Message {
			m.RCode = dnsmessage.RCodeServerFailure
			return m
		}, "down", "RCodeServerFailure"},
		{"another query's reply", false, func(m dnsmessage.Message) dnsmessage.Message { m.ID++; return m }, "down", "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (&DNSChecker{AllowPrivate: true}).Check(context.Background(), &model.Monitor{
				Type: "dns", Target: "example.com", Timeout: 5,
				Settings: mustJSON(t, model.DNSSettings{RecordType: "SOA", Server: soaServer(t, tc.truncate, tc.answer)}),
			})
			if err != nil || got.Status != tc.status || !strings.Contains(got.Message, tc.message) {
				t.Fatalf("result=%+v err=%v, want %s with %q", got, err, tc.status, tc.message)
			}
			if tc.status == "up" && (len(got.DNSRecords) != 1 || got.DNSRecords[0] != record) {
				t.Fatalf("records = %q", got.DNSRecords)
			}
		})
	}
}
