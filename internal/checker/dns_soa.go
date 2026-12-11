package checker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const resolvConf = "/etc/resolv.conf"

// soaLookup queries SOA records, which package net cannot look up.
type soaLookup struct {
	servers []string // host:port; the host's configured resolvers if empty
	dial    dialFunc
}

func (l soaLookup) lookup(ctx context.Context, target string) ([]string, error) {
	query, id, err := soaQuery(target)
	if err != nil {
		return nil, err
	}
	servers := l.servers
	if len(servers) == 0 {
		if servers, err = systemDNSServers(); err != nil {
			return nil, err
		}
	}
	for i, server := range servers {
		var records []string
		records, err = l.askWithin(ctx, len(servers)-i, server, query, id)
		if err == nil {
			return records, nil
		}
	}
	return nil, err
}

// askWithin queries one server, using at most its share of the time left so a
// silent server does not keep the remaining ones from being asked.
func (l soaLookup) askWithin(ctx context.Context, remaining int, server string, query []byte, id uint16) ([]string, error) {
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
		defer cancel()
	}
	reply, err := l.exchange(ctx, "udp", server, query)
	if err != nil {
		return nil, err
	}
	header, records, err := parseSOAReply(reply, id)
	if err == nil && header.Truncated {
		if reply, err = l.exchange(ctx, "tcp", server, query); err != nil {
			return nil, err
		}
		_, records, err = parseSOAReply(reply, id)
	}
	return records, err
}

func (l soaLookup) exchange(ctx context.Context, network, server string, query []byte) ([]byte, error) {
	conn, err := l.dial(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer closeConnOnCancel(ctx, conn)()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}

	// Through a proxy the connection is a stream whatever network was asked for.
	if _, datagram := conn.(net.PacketConn); datagram {
		if _, err := conn.Write(query); err != nil {
			return nil, err
		}
		reply := make([]byte, 4096)
		n, err := conn.Read(reply)
		return reply[:n], err
	}

	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(query))), query...)); err != nil {
		return nil, err
	}
	var length [2]byte
	if _, err := io.ReadFull(conn, length[:]); err != nil {
		return nil, err
	}
	reply := make([]byte, binary.BigEndian.Uint16(length[:]))
	_, err = io.ReadFull(conn, reply)
	return reply, err
}

func soaQuery(target string) (query []byte, id uint16, err error) {
	name, err := dnsmessage.NewName(strings.TrimSuffix(target, ".") + ".")
	if err != nil {
		return nil, 0, fmt.Errorf("invalid domain name: %w", err)
	}
	id = uint16(rand.Uint32())
	message := dnsmessage.Message{
		Header: dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{
			{Name: name, Type: dnsmessage.TypeSOA, Class: dnsmessage.ClassINET},
		},
	}
	query, err = message.Pack()
	if err != nil {
		return nil, 0, fmt.Errorf("invalid domain name: %w", err)
	}
	return query, id, nil
}

// parseSOAReply returns the records in zone file order: primary name server,
// mailbox, serial, refresh, retry, expire and minimum TTL.
func parseSOAReply(reply []byte, id uint16) (dnsmessage.Header, []string, error) {
	var message dnsmessage.Message
	if err := message.Unpack(reply); err != nil {
		return dnsmessage.Header{}, nil, fmt.Errorf("malformed DNS reply: %w", err)
	}
	if message.ID != id || !message.Response {
		return dnsmessage.Header{}, nil, errors.New("DNS reply does not match the query")
	}
	switch message.RCode {
	case dnsmessage.RCodeSuccess:
	case dnsmessage.RCodeNameError:
		return dnsmessage.Header{}, nil, errors.New("no such host")
	default:
		return dnsmessage.Header{}, nil, fmt.Errorf("DNS server answered %s", message.RCode)
	}
	var records []string
	for _, answer := range message.Answers {
		if soa, ok := answer.Body.(*dnsmessage.SOAResource); ok {
			records = append(records, fmt.Sprintf("%s %s %d %d %d %d %d",
				soa.NS, soa.MBox, soa.Serial, soa.Refresh, soa.Retry, soa.Expire, soa.MinTTL))
		}
	}
	return message.Header, records, nil
}

func systemDNSServers() ([]string, error) {
	config, err := os.ReadFile(resolvConf)
	if err != nil {
		return nil, fmt.Errorf("find the system DNS servers: %w", err)
	}
	var servers []string
	for line := range strings.Lines(string(config)) {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "nameserver" {
			servers = append(servers, net.JoinHostPort(fields[1], "53"))
		}
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("%s names no DNS servers", resolvConf)
	}
	return servers, nil
}
