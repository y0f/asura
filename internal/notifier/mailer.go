package notifier

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	smtpDialTimeout = 15 * time.Second
	// smtpSessionTimeout bounds the whole SMTP conversation (greeting, TLS,
	// AUTH, DATA) when the caller's context has no earlier deadline.
	smtpSessionTimeout = 60 * time.Second
)

// TLSModeSTARTTLSRequired makes STARTTLS mandatory: delivery fails instead of
// falling back to plaintext when the server does not offer it. Every other
// tls_mode except "none" and "smtps" (including "starttls" and an empty value)
// upgrades opportunistically, as smtp.SendMail does.
const TLSModeSTARTTLSRequired = "starttls_required"

// mailer sends messages through one SMTP server.
type mailer struct {
	Host     string
	Port     int
	Username string
	Password string
	TLSMode  string
	// Control restricts where connections may go. Nil allows every address.
	Control func(network, address string, conn syscall.RawConn) error
	Logger  *slog.Logger
}

type mailMessage struct {
	// ID is stable across redeliveries, so receivers can drop duplicates.
	ID          string
	From        string
	To, Cc, Bcc []string
	Subject     string
	HTML        string
	Unsubscribe string
}

func (m *mailer) address() string {
	port := m.Port
	if port == 0 {
		switch m.TLSMode {
		case "smtps":
			port = 465
		case "none":
			port = 25
		default:
			port = 587
		}
	}
	return net.JoinHostPort(m.Host, strconv.Itoa(port))
}

func (m *mailer) send(ctx context.Context, message mailMessage) error {
	err := m.transmit(ctx, message)
	var reply *textproto.Error
	if errors.As(err, &reply) && reply.Code >= 500 {
		return permanent(err)
	}
	return err
}

func (m *mailer) transmit(ctx context.Context, message mailMessage) error {
	client, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if m.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.Username, m.Password, m.Host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(mailbox(message.From)); err != nil {
		return err
	}
	if err := m.addRecipients(client, slices.Concat(message.To, message.Cc, message.Bcc)); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(message.encode(time.Now())); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	// The server has accepted the message; how the session ends is irrelevant.
	_ = client.Quit()
	return nil
}

// addRecipients fails when the server accepts none of recipients. Sending the
// message again for the sake of a few would repeat it to all the others.
func (m *mailer) addRecipients(client *smtp.Client, recipients []string) error {
	var refused error
	accepted := 0
	for _, recipient := range recipients {
		err := client.Rcpt(mailbox(recipient))
		var reply *textproto.Error
		switch {
		case err == nil:
			accepted++
		case !errors.As(err, &reply):
			return err
		default:
			m.Logger.Warn("mail recipient refused", "host", m.Host, "recipient", mailbox(recipient), "error", err)
			// A temporary refusal is worth another attempt.
			if refused == nil || reply.Code < 500 {
				refused = err
			}
		}
	}
	if accepted == 0 {
		return refused
	}
	return nil
}

func (m *mailer) connect(ctx context.Context) (*smtp.Client, error) {
	conn, err := m.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("smtp dial: %w", err)
	}
	if m.TLSMode == "smtps" {
		secured := tls.Client(conn, &tls.Config{ServerName: m.Host})
		if err := secured.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, fmt.Errorf("smtps handshake: %w", err)
		}
		conn = secured
	}
	client, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("smtp greeting: %w", err)
	}
	if m.TLSMode != "smtps" && m.TLSMode != "none" {
		if err := m.startTLS(client); err != nil {
			client.Close()
			return nil, err
		}
	}
	return client, nil
}

// dial covers the whole conversation with one deadline, because net/smtp does
// not honor ctx once connected.
func (m *mailer) dial(ctx context.Context) (net.Conn, error) {
	d := &net.Dialer{Timeout: smtpDialTimeout, Control: m.Control}
	conn, err := d.DialContext(ctx, "tcp", m.address())
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(smtpSessionTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, err
	}
	// net/smtp has no context-aware commands after dialing. Closing the socket
	// interrupts a stalled greeting, AUTH or DATA immediately on cancellation.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	return &smtpConn{Conn: conn, stop: stop}, nil
}

type smtpConn struct {
	net.Conn
	stop func() bool
}

func (c *smtpConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

// startTLS upgrades the connection when the server offers it. Unless the mode
// requires TLS, a server without it keeps working in plaintext, as with
// smtp.SendMail. Requiring it defeats an on-path attacker who strips the
// capability to force that fallback.
func (m *mailer) startTLS(client *smtp.Client) error {
	if ok, _ := client.Extension("STARTTLS"); !ok {
		if m.TLSMode != TLSModeSTARTTLSRequired {
			return nil
		}
		return fmt.Errorf("starttls: server %s does not offer STARTTLS (set tls_mode to \"none\" to allow plaintext)", m.Host)
	}
	if err := client.StartTLS(&tls.Config{ServerName: m.Host}); err != nil {
		return fmt.Errorf("starttls failed: %w", err)
	}
	return nil
}

func (message mailMessage) encode(now time.Time) []byte {
	var b strings.Builder
	header := func(name, value string) {
		if value != "" {
			// Go puts all encoded words on one line, which servers may refuse
			// over 998 bytes.
			value = strings.ReplaceAll(value, "?= =?", "?=\r\n =?")
			b.WriteString(name + ": " + value + "\r\n")
		}
	}
	header("From", addressList(message.From))
	header("To", addressList(message.To...))
	header("Cc", addressList(message.Cc...))
	header("Date", now.UTC().Format(time.RFC1123Z))
	header("Message-ID", messageID(message.ID, message.From))
	header("Subject", mime.QEncoding.Encode("utf-8", sanitizeHeader(message.Subject)))
	if message.Unsubscribe != "" {
		header("List-Unsubscribe", "<"+sanitizeHeader(message.Unsubscribe)+">")
	}
	header("MIME-Version", "1.0")
	header("Content-Type", "text/html; charset=UTF-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	body := quotedprintable.NewWriter(&b)
	_, _ = body.Write([]byte(message.HTML))
	_ = body.Close()
	return []byte(b.String())
}

func messageID(id, from string) string {
	if id == "" {
		id = rand.Text()
	}
	domain := "asura.invalid"
	if _, host, ok := strings.Cut(mailbox(from), "@"); ok && host != "" {
		domain = host
	}
	return "<" + id + "@" + domain + ">"
}

// addressList encodes display names. A value that is not a valid address is
// passed on without line breaks, leaving the rejection to the mail server. Each
// address has a line of its own, as a long list would not fit on one.
func addressList(values ...string) string {
	var formatted []string
	for _, value := range values {
		address, err := mail.ParseAddress(value)
		switch {
		case err != nil:
			formatted = append(formatted, sanitizeHeader(value))
		case address.Name == "":
			formatted = append(formatted, address.Address)
		default:
			formatted = append(formatted, address.String())
		}
	}
	return strings.Join(formatted, ",\r\n ")
}

// mailbox returns the bare address for the SMTP envelope, which unlike a
// header takes no display name.
func mailbox(value string) string {
	if address, err := mail.ParseAddress(value); err == nil {
		return address.Address
	}
	return value
}

// sanitizeHeader strips CR and LF to prevent email header injection.
func sanitizeHeader(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}
