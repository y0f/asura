package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

// --setup also makes API keys for a server that already has an encryption key.
// Replacing that one stops the server.
func TestSetupKeepsAnEncryptionKeyInUse(t *testing.T) {
	var out strings.Builder
	if err := printCredentials(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"only if Asura has none yet", "Never replace one in use"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output does not say %q:\n%s", want, out.String())
		}
	}
	// install.sh reads the values by these labels.
	for _, label := range []string{"API Key", "Hash", "Encryption Key"} {
		if n := strings.Count(out.String(), label); n != 1 {
			t.Errorf("%q is in the output %d times, want 1:\n%s", label, n, out.String())
		}
	}
}

// With database.encryption_key set, --setup-totp must store the TOTP secret
// encrypted ("enc:" prefix), like the running server would.
func TestSetupTOTPEncryptsSecret(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "asura.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := "database:\n" +
		"  path: " + filepath.ToSlash(dbPath) + "\n" +
		"  encryption_key: \"test-encryption-key-0123456789abcdef\"\n" +
		"auth:\n" +
		"  api_keys:\n" +
		"    - name: admin\n" +
		"      hash: \"" + config.HashAPIKey("ak_test") + "\"\n" +
		"      super_admin: true\n" +
		"      totp: true\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// silence stdout (secret/QR output)
	devnull, _ := os.Open(os.DevNull)
	old := os.Stdout
	os.Stdout = devnull
	err := handleTOTPCommands(cfgPath, "admin", "", "", nil)
	os.Stdout = old
	devnull.Close()
	if err != nil {
		t.Fatalf("setup-totp: %v", err)
	}

	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var secret string
	if err := db.QueryRow(`SELECT secret FROM totp_keys WHERE api_key_name = 'admin'`).Scan(&secret); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "enc:") {
		t.Errorf("encryption_key is set but totp_keys.secret is stored in plaintext: %q", secret)
	}
}

// totpStore answers for the TOTP key of every API key.
type totpStore struct {
	storage.Store
	err error
}

func (s totpStore) GetTOTPKey(context.Context, string) (*storage.TOTPKey, error) {
	return &storage.TOTPKey{}, s.err
}

func (s totpStore) DeleteTOTPKey(context.Context, string) error { return s.err }

func TestTOTPCommandsReportTheirErrors(t *testing.T) {
	cfg := &config.Config{Auth: config.AuthConfig{APIKeys: []config.APIKeyConfig{{Name: "admin", TOTP: true}}}}
	broken := errors.New("database is broken")
	ctx := t.Context()
	for _, tc := range []struct {
		name string
		run  func(storage.Store) error
		err  error
		want string
	}{
		{"setup", func(s storage.Store) error { return handleSetupTOTP(ctx, s, cfg, "admin") }, broken, "database is broken"},
		{"verify", func(s storage.Store) error { return handleVerifyTOTP(ctx, s, "admin", []string{"123456"}) }, broken, "database is broken"},
		{"verify without a key", func(s storage.Store) error { return handleVerifyTOTP(ctx, s, "admin", []string{"123456"}) }, sql.ErrNoRows, "no TOTP key"},
		{"remove", func(s storage.Store) error { return handleRemoveTOTP(ctx, s, "admin") }, broken, "database is broken"},
		{"remove without a key", func(s storage.Store) error { return handleRemoveTOTP(ctx, s, "admin") }, sql.ErrNoRows, "no TOTP key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(totpStore{err: tc.err}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReadLine(t *testing.T) {
	for input, want := range map[string]string{"key\n": "key", "key\r\n": "key", "key": "key", "\n": "", "": ""} {
		if got, err := readLine(strings.NewReader(input)); got != want || (err == nil) != (want != "") {
			t.Errorf("readLine(%q) = %q, %v", input, got, err)
		}
	}
}

func TestTOTPSecretStaysOutOfProcessArguments(t *testing.T) {
	const secret = "otpauth://totp/Asura:admin?secret=PRIVATE"
	cmd := qrCommand(secret)
	if strings.Contains(strings.Join(cmd.Args, " "), "PRIVATE") {
		t.Errorf("arguments: %q", cmd.Args)
	}
	if got, err := io.ReadAll(cmd.Stdin); err != nil || string(got) != secret {
		t.Errorf("standard input: %q, %v", got, err)
	}
}
