package notifier

import (
	"context"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestMailMessageEncode(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const subject = "Incident geöffnet für 東京"
	const body = "<p>Größe: " + "long " + "</p>"
	raw := mailMessage{
		ID: "delivery-1", From: "Ståtus <status@example.test>", To: []string{"a@example.test", "b@example.test"},
		Cc: []string{"c@example.test"}, Bcc: []string{"hidden@example.test"}, Subject: subject,
		HTML: strings.Repeat(body, 200), Unsubscribe: "https://status.test/unsubscribe?token=x",
	}.encode(at)
	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line %d is %d bytes long", i, len(line))
		}
	}
	for _, b := range raw {
		if b > 127 {
			t.Fatalf("message is not 7-bit: %s", raw)
		}
	}
	message, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	h := message.Header
	if date, err := h.Date(); err != nil || !date.Equal(at) {
		t.Errorf("Date: %v %v", date, err)
	}
	if got := h.Get("Message-ID"); got != "<delivery-1@example.test>" {
		t.Errorf("Message-ID: %q", got)
	}
	if got, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject")); err != nil || got != subject {
		t.Errorf("Subject: %q %v", got, err)
	}
	if from, err := h.AddressList("From"); err != nil || from[0].Name != "Ståtus" || from[0].Address != "status@example.test" {
		t.Errorf("From: %v %v", from, err)
	}
	if to, err := h.AddressList("To"); err != nil || len(to) != 2 {
		t.Errorf("To: %v %v", to, err)
	}
	if h.Get("Cc") != "c@example.test" || h.Get("List-Unsubscribe") != "<https://status.test/unsubscribe?token=x>" {
		t.Errorf("headers: %v", h)
	}
	if strings.Contains(string(raw), "hidden@example.test") {
		t.Error("message reveals a Bcc recipient")
	}
	if decoded, err := io.ReadAll(quotedprintable.NewReader(message.Body)); err != nil || strings.TrimSpace(string(decoded)) != strings.Repeat(body, 200) {
		t.Errorf("body was not preserved: %v", err)
	}
}

func TestMailMessageRejectsHeaderInjection(t *testing.T) {
	const attack = "value\r\nX-Injected: yes"
	raw := mailMessage{From: attack, To: []string{attack}, Cc: []string{attack}, Subject: attack, Unsubscribe: attack}.encode(time.Now())
	message, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := message.Header[textproto.CanonicalMIMEHeaderKey("X-Injected")]; ok {
		t.Fatalf("injected header: %s", raw)
	}
}

func TestMailMessageWithoutOptionalHeaders(t *testing.T) {
	message, err := mail.ReadMessage(strings.NewReader(string(mailMessage{From: "a@example.test", To: []string{"b@example.test"}}.encode(time.Now()))))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Cc", "Bcc", "List-Unsubscribe"} {
		if _, ok := message.Header[name]; ok {
			t.Errorf("empty %s header", name)
		}
	}
	if message.Header.Get("Message-ID") == "" {
		t.Error("no Message-ID")
	}
}

func TestMailerDefaultPorts(t *testing.T) {
	for mode, want := range map[string]string{"smtps": "465", "none": "25", "starttls": "587", TLSModeSTARTTLSRequired: "587", "": "587"} {
		relay := mailer{Host: "::1", TLSMode: mode}
		if _, port, err := net.SplitHostPort(relay.address()); err != nil || port != want {
			t.Errorf("%q: port %s, %v; want %s", mode, port, err, want)
		}
	}
}

func TestMailerClassifiesRejections(t *testing.T) {
	for reply, wantPermanent := range map[string]bool{"550 no such user": true, "450 greylisted": false} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			text := textproto.NewConn(conn)
			_ = text.PrintfLine("220 fixture")
			for {
				line, err := text.ReadLine()
				if err != nil {
					return
				}
				if strings.HasPrefix(line, "RCPT") {
					_ = text.PrintfLine("%s", reply)
				} else {
					_ = text.PrintfLine("250 OK")
				}
			}
		}()
		relay := mailer{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, TLSMode: "none", Logger: discard}
		err = relay.send(t.Context(), mailMessage{From: "a@example.test", To: []string{"b@example.test"}})
		ln.Close()
		if err == nil || isPermanent(err) != wantPermanent {
			t.Errorf("%s: permanent=%v, err=%v", reply, isPermanent(err), err)
		}
	}
}

// A server that accepts TCP but never answers must not block a send, and
// cancellation must interrupt it at once.
func TestMailerStalledServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 16)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	for _, mode := range []string{"none", "starttls", TLSModeSTARTTLSRequired, "smtps"} {
		for _, cancelled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(t.Context())
			if !cancelled {
				ctx, cancel = context.WithTimeout(t.Context(), 200*time.Millisecond)
			}
			relay := mailer{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, TLSMode: mode}
			done := make(chan error, 1)
			go func() { done <- relay.send(ctx, mailMessage{From: "a@example.test", To: []string{"b@example.test"}}) }()
			conn := <-accepted
			if cancelled {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Errorf("%s: delivered to a stalled server", mode)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("%s: cancelled=%v was ignored", mode, cancelled)
			}
			cancel()
			conn.Close()
		}
	}
}

func TestMailerSendsToAcceptedRecipients(t *testing.T) {
	for name, tc := range map[string]struct {
		replies       map[string]string
		sent          bool
		wantPermanent bool
	}{
		"one refused":            {map[string]string{"a@example.test": "250 OK", "b@example.test": "550 no such user", "c@example.test": "250 OK"}, true, false},
		"all refused":            {map[string]string{"a@example.test": "550 no", "b@example.test": "550 no", "c@example.test": "551 no"}, false, true},
		"all refused, one later": {map[string]string{"a@example.test": "550 no", "b@example.test": "450 later", "c@example.test": "550 no"}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			received := make(chan bool, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				text := textproto.NewConn(conn)
				_ = text.PrintfLine("220 fixture")
				for {
					line, err := text.ReadLine()
					if err != nil {
						received <- false
						return
					}
					reply := "250 OK"
					switch {
					case strings.HasPrefix(line, "RCPT"):
						reply = tc.replies[strings.Trim(strings.TrimPrefix(line, "RCPT TO:"), "<>")]
					case line == "DATA":
						_ = text.PrintfLine("354 go on")
						if _, err := text.ReadDotBytes(); err == nil {
							_ = text.PrintfLine("250 OK")
							received <- true
							return
						}
					}
					_ = text.PrintfLine("%s", reply)
				}
			}()
			relay := mailer{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, TLSMode: "none", Logger: discard}
			err = relay.send(t.Context(), mailMessage{From: "from@example.test",
				To: []string{"a@example.test"}, Cc: []string{"b@example.test"}, Bcc: []string{"c@example.test"}})
			if (err == nil) != tc.sent || isPermanent(err) != tc.wantPermanent {
				t.Fatalf("send: %v (permanent %v)", err, isPermanent(err))
			}
			if got := <-received; got != tc.sent {
				t.Fatalf("message received: %v, want %v", got, tc.sent)
			}
		})
	}
}

func TestMailMessageKeepsLongHeadersWithinTheLineLimit(t *testing.T) {
	to := make([]string, 1000)
	for i := range to {
		to[i] = fmt.Sprintf("on-call-engineer-%d@example.test", i)
	}
	subject := strings.Repeat("監視", 127)
	raw := mailMessage{From: subject + " <a@example.test>", To: to, Cc: to, Subject: subject}.encode(time.Now())
	for line := range strings.SplitSeq(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Errorf("a line of %d bytes: %.30s", len(line), line)
		}
	}
	message, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"To", "Cc"} {
		list, err := message.Header.AddressList(name)
		if err != nil || len(list) != len(to) || list[999].Address != to[999] {
			t.Errorf("%s: %d addresses, %v", name, len(list), err)
		}
	}
	if got, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject")); err != nil || got != subject {
		t.Errorf("Subject: %q %v", got, err)
	}
	if from, err := message.Header.AddressList("From"); err != nil || from[0].Name != subject {
		t.Errorf("From: %v %v", from, err)
	}
}
