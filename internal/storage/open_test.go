package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOpenSQLiteInitializesEncryptionBeforeReturning(t *testing.T) {
	ctx := context.Background()
	for _, driver := range []string{"", "sqlite"} {
		t.Run(driver, func(t *testing.T) {
			options := Options{Driver: driver, Path: filepath.Join(t.TempDir(), "asura.db"), MaxReadConns: 2, EncryptionKey: "synthetic-key"}
			store, err := Open(ctx, options)
			if err != nil {
				t.Fatal(err)
			}
			key := &TOTPKey{APIKeyName: "test", Secret: "synthetic-totp-secret"}
			if err := store.CreateTOTPKey(ctx, key); err != nil {
				store.Close()
				t.Fatal(err)
			}
			var encoded string
			if err := store.readDB.QueryRow("SELECT secret FROM totp_keys WHERE api_key_name='test'").Scan(&encoded); err != nil || !strings.HasPrefix(encoded, encPrefix) || strings.Contains(encoded, key.Secret) {
				store.Close()
				t.Fatalf("Open returned before encryption was installed: %v", err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = Open(ctx, options)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			got, err := store.GetTOTPKey(ctx, key.APIKeyName)
			if err != nil || got.Secret != key.Secret {
				t.Fatalf("reopening did not retain the key derivation salt: %v", err)
			}
		})
	}
}

func TestOpenRejectsInvalidOptionsBeforeCreatingDatabase(t *testing.T) {
	const credential = "synthetic-private-dsn"
	for _, options := range []Options{
		{Driver: credential, MaxReadConns: 1},
		{Driver: "sqlite", DSN: credential, MaxReadConns: 1},
		{Driver: "postgres", MaxReadConns: 1},
		{Driver: "sqlite", MaxReadConns: 0},
	} {
		options.Path = filepath.Join(t.TempDir(), "must-not-exist.db")
		store, err := Open(context.Background(), options)
		if err == nil || store != nil || strings.Contains(err.Error(), credential) {
			t.Fatalf("invalid options accepted or credential exposed: %v", err)
		}
		if _, err := os.Stat(options.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid options opened SQLite: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := filepath.Join(t.TempDir(), "cancelled.db")
	if store, err := Open(ctx, Options{Path: path, MaxReadConns: 1}); store != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled startup opened a database: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled startup created a database: %v", err)
	}
}

func TestOpenSanitizesExistingRequestHistoryBeforeReturning(t *testing.T) {
	ctx := context.Background()
	options := Options{Path: filepath.Join(t.TempDir(), "legacy.db"), MaxReadConns: 2}
	legacy, err := NewSQLiteStore(options.Path, options.MaxReadConns)
	if err != nil {
		t.Fatal(err)
	}
	legacyRequestLog(t, legacy, "/api/v1/heartbeat/legacy-private-token", "https://example.test/confirm?token=legacy-private-token")
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var path, referer string
	if err := store.readDB.QueryRow("SELECT path, referer FROM request_logs").Scan(&path, &referer); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(path, "legacy-private-token") || strings.Contains(referer, "legacy-private-token") {
		t.Fatal("Open exposed the store before sanitizing legacy credentials")
	}
}

type startupTestStore struct {
	events      []string
	saltErr     error
	verifyErr   error
	finalizeErr error
	privacyErr  error
	closeErr    error
}

func (s *startupTestStore) EnsureKDFSalt(context.Context) ([]byte, error) {
	s.events = append(s.events, "salt")
	return []byte("synthetic-salt-16"), s.saltErr
}

func (s *startupTestStore) SetEncryptor(*Encryptor) {
	s.events = append(s.events, "encryptor")
}

func (s *startupTestStore) VerifyEncryptionKey(context.Context) error {
	s.events = append(s.events, "verify")
	return s.verifyErr
}

func (s *startupTestStore) SyncHeartbeatGraces(context.Context) error {
	s.events = append(s.events, "sync")
	return nil
}

func (s *startupTestStore) CleanReferences(context.Context) error {
	s.events = append(s.events, "references")
	return nil
}

func (s *startupTestStore) FinalizeLegacyAgentAssignments(context.Context) error {
	s.events = append(s.events, "finalize")
	return s.finalizeErr
}

func (s *startupTestStore) Close() error {
	s.events = append(s.events, "close")
	return s.closeErr
}

func (s *startupTestStore) FinalizeRequestLogPrivacy(context.Context) error {
	s.events = append(s.events, "privacy")
	return s.privacyErr
}

func TestOpenInitializationOrderingAndFailureCleanup(t *testing.T) {
	failure := errors.New("injected startup failure")
	closeFailure := errors.New("injected close failure")
	for _, tc := range []struct {
		name    string
		store   startupTestStore
		offline bool
		want    []string
	}{
		{"offline command", startupTestStore{}, true, []string{"salt", "encryptor", "verify", "finalize", "sync", "privacy"}},
		{"success", startupTestStore{}, false, []string{"salt", "encryptor", "verify", "finalize", "sync", "references", "privacy"}},
		{"salt failure", startupTestStore{saltErr: failure}, false, []string{"salt", "close"}},
		{"key failure", startupTestStore{verifyErr: failure}, false, []string{"salt", "encryptor", "verify", "close"}},
		{"migration failure", startupTestStore{finalizeErr: failure, closeErr: closeFailure}, false, []string{"salt", "encryptor", "verify", "finalize", "close"}},
		{"privacy failure", startupTestStore{privacyErr: failure, closeErr: closeFailure}, false, []string{"salt", "encryptor", "verify", "finalize", "sync", "references", "privacy", "close"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := initializeStore(context.Background(), &tc.store, Options{EncryptionKey: "synthetic-key", RuntimeOwner: !tc.offline})
			if tc.store.saltErr != nil || tc.store.verifyErr != nil || tc.store.finalizeErr != nil || tc.store.privacyErr != nil {
				if !errors.Is(err, failure) || tc.store.closeErr != nil && !errors.Is(err, closeFailure) {
					t.Fatalf("failed startup lost its errors: %v", err)
				}
			} else if err != nil {
				t.Fatalf("initialization: %v", err)
			}
			if !reflect.DeepEqual(tc.store.events, tc.want) {
				t.Fatalf("startup ordering: %v, want %v", tc.store.events, tc.want)
			}
		})
	}
}

func TestOpenRequiresTheKeyOfStoredSecrets(t *testing.T) {
	secrets := map[string]string{
		"monitors":              `INSERT INTO monitors (name,type,target,settings) VALUES ('m','http','https://example.test',?)`,
		"notification_channels": `INSERT INTO notification_channels (name,type,settings) VALUES ('c','webhook',?)`,
		"proxies":               `INSERT INTO proxies (name,protocol,host,port,auth_pass) VALUES ('p','http','proxy.test',8080,?)`,
		"totp_keys":             `INSERT INTO totp_keys (api_key_name,secret) VALUES ('k',?)`,
	}
	for table, insert := range secrets {
		for _, tc := range []struct {
			name, stored, key string
			ok                bool
		}{
			{"same key", "key-one", "key-one", true},
			{"other key", "key-one", "key-two", false},
			{"key removed", "key-one", "", false},
			{"never encrypted", "", "", true},
			{"newly encrypted", "", "key-one", true},
		} {
			t.Run(table+"/"+tc.name, func(t *testing.T) {
				options := Options{Path: filepath.Join(t.TempDir(), "asura.db"), MaxReadConns: 1, EncryptionKey: tc.stored}
				s, err := Open(t.Context(), options)
				if err != nil {
					t.Fatal(err)
				}
				secret, err := s.encryptSettings(`{"password":"do-not-log"}`)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.writeDB.Exec(insert, secret); err != nil {
					t.Fatal(err)
				}
				s.Close()
				options.EncryptionKey = tc.key
				s, err = Open(t.Context(), options)
				if err == nil {
					s.Close()
				}
				if (err == nil) != tc.ok || (err != nil && !strings.Contains(err.Error(), "encryption_key")) {
					t.Fatalf("open: %v", err)
				}
			})
		}
	}
}

func TestOpenToleratesOneUnreadableSecret(t *testing.T) {
	options := Options{Path: filepath.Join(t.TempDir(), "asura.db"), MaxReadConns: 1, EncryptionKey: "key"}
	s, err := Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	readable, err := s.encryptSettings("secret")
	if err != nil {
		t.Fatal(err)
	}
	for name, secret := range map[string]string{"broken": "enc:broken", "readable": readable} {
		if _, err := s.writeDB.Exec("INSERT INTO totp_keys (api_key_name,secret) VALUES (?,?)", name, secret); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s, err = Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}
