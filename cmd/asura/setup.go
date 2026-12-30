package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/totp"
)

func generateAPIKey() (key, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("generate random bytes: %w", err)
	}
	key = "ak_" + hex.EncodeToString(b)
	hash = config.HashAPIKey(key)
	return key, hash, nil
}

// minEncryptionKeyLength is the length below which a configured encryption key
// is reported as weak. Generated keys are 64 hexadecimal characters.
const minEncryptionKeyLength = 32

func generateEncryptionKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// printCredentials writes what --setup generates. install.sh finds the values by
// their labels, so no other line may contain one.
func printCredentials(w io.Writer) error {
	key, hash, err := generateAPIKey()
	if err != nil {
		return err
	}
	encryptionKey, err := generateEncryptionKey()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, `
  API Key        : %s
  Hash           : %s
  Encryption Key : %s

  Put the hash in config.yaml under auth.api_keys[].hash
  Save the API key — it cannot be recovered.

  Put the encryption key in config.yaml under database.encryption_key, but
  only if Asura has none yet. Never replace one in use: with another key, Asura
  cannot read its stored credentials and does not start.
  Back up the encryption key separately from the database.

`, key, hash, encryptionKey)
	return err
}

func handleTOTPCommands(configPath, setupName, verifyName, removeName string, args []string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}

	ctx := context.Background()
	store, err := storage.Open(ctx, storage.Options{
		Driver: cfg.Database.Driver, Path: cfg.Database.Path, DSN: cfg.Database.DSN,
		MaxReadConns: 1, EncryptionKey: cfg.Database.EncryptionKey,
	})
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer store.Close()

	switch {
	case setupName != "":
		return handleSetupTOTP(ctx, store, cfg, setupName)
	case verifyName != "":
		return handleVerifyTOTP(ctx, store, verifyName, args)
	case removeName != "":
		return handleRemoveTOTP(ctx, store, removeName)
	}
	return nil
}

func handleSetupTOTP(ctx context.Context, store storage.Store, cfg *config.Config, name string) error {
	apiKey := cfg.LookupAPIKeyByName(name)
	if apiKey == nil {
		return fmt.Errorf("API key %q not found in config", name)
	}
	if !apiKey.TOTP {
		return fmt.Errorf("API key %q does not have totp: true in config", name)
	}
	switch _, err := store.GetTOTPKey(ctx, name); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return fmt.Errorf("read TOTP key: %w", err)
	default:
		return fmt.Errorf("TOTP already configured for %q — remove first with --remove-totp %s", name, name)
	}

	secret, err := totp.GenerateSecret()
	if err != nil {
		return err
	}
	encoded := totp.EncodeSecret(secret)
	if err := store.CreateTOTPKey(ctx, &storage.TOTPKey{APIKeyName: name, Secret: encoded}); err != nil {
		return fmt.Errorf("store TOTP key: %w", err)
	}

	uri := totp.FormatKeyURI("Asura", name, secret)
	fmt.Println()
	fmt.Printf("  TOTP configured for %q\n", name)
	fmt.Println()
	fmt.Printf("  Secret : %s\n", encoded)
	fmt.Printf("  URI    : %s\n", uri)
	fmt.Println()
	printQR(uri)
	fmt.Println("  Scan the QR code or enter the secret in your authenticator app.")
	fmt.Println("  Verify with: asura --verify-totp", name, "CODE")
	fmt.Println()
	return nil
}

func handleVerifyTOTP(ctx context.Context, store storage.Store, name string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: asura --verify-totp %s CODE", name)
	}
	totpKey, err := store.GetTOTPKey(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("no TOTP key found for %q", name)
	}
	if err != nil {
		return fmt.Errorf("read TOTP key: %w", err)
	}
	secret, err := totp.DecodeSecret(totpKey.Secret)
	if err != nil {
		return fmt.Errorf("decode TOTP secret: %w", err)
	}
	if totp.Validate(secret, args[0], time.Now()) {
		fmt.Println("valid")
		return nil
	}
	fmt.Println("invalid")
	return fmt.Errorf("TOTP code is invalid")
}

func handleRemoveTOTP(ctx context.Context, store storage.Store, name string) error {
	err := store.DeleteTOTPKey(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("no TOTP key found for %q", name)
	}
	if err != nil {
		return fmt.Errorf("remove TOTP key: %w", err)
	}
	fmt.Printf("TOTP removed for %q\n", name)
	return nil
}

// readLine reads a secret that must not be in the process arguments, which
// other users of the host can read.
func readLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if line != "" {
		return line, nil
	}
	return "", cmp.Or(err, errors.New("nothing entered"))
}

// qrCommand passes data, which holds the secret, on standard input for the
// reason that readLine gives.
func qrCommand(data string) *exec.Cmd {
	cmd := exec.Command("qrencode", "-t", "ANSIUTF8")
	cmd.Stdin = strings.NewReader(data)
	return cmd
}

func printQR(data string) {
	cmd := qrCommand(data)
	cmd.Stdout = os.Stdout
	if err := cmd.Run(); err != nil {
		fmt.Println("  (install qrencode for a scannable QR code: apt install qrencode)")
		fmt.Println()
	}
}
