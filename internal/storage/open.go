package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// Options contains connection and at-rest encryption settings. DSN and
// EncryptionKey are credentials and must not be included in logs.
type Options struct {
	Driver        string
	Path          string
	DSN           string
	MaxReadConns  int
	EncryptionKey string
	// NotifySubscribers queues incident messages to status page subscribers.
	NotifySubscribers bool
	Logger            *slog.Logger
	// RuntimeOwner is set by the server, not by offline account-maintenance
	// commands. PostgreSQL then requires exclusive runtime ownership.
	RuntimeOwner bool
	// OnOwnershipLoss must be nonblocking and must not call Close; the server
	// uses its cancel function so shutdown joins the observer from another goroutine.
	OnOwnershipLoss func()
}

var ErrBackendUnavailable = errors.New("database backend is not included in this build")

var (
	ErrDatabaseOwned         = errors.New("another Asura server owns this database")
	ErrDatabaseOwnershipLost = errors.New("database ownership was lost; restart Asura")
)

type initializableStore interface {
	EnsureKDFSalt(context.Context) ([]byte, error)
	SetEncryptor(*Encryptor)
	VerifyEncryptionKey(context.Context) error
	FinalizeLegacyAgentAssignments(context.Context) error
	SyncHeartbeatGraces(context.Context) error
	CleanReferences(context.Context) error
	FinalizeRequestLogPrivacy(context.Context) error
	Close() error
}

// An optional build registers its opener during package initialization. Keeping
// this nil in the default build avoids linking a second database driver.
var postgresOpener func(context.Context, Options) (*SQLStore, error)

// Open returns a fully initialized store. No caller may start readers or
// workers before encryption and the legacy assignment migration are ready.
// An omitted driver preserves the existing SQLite configuration contract.
func Open(ctx context.Context, options Options) (*SQLStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.MaxReadConns <= 0 {
		return nil, errors.New("database.max_read_conns must be positive")
	}
	var store *SQLStore
	var err error
	switch options.Driver {
	case "", "sqlite":
		if options.Path == "" {
			return nil, errors.New("database.path is required for SQLite")
		}
		if options.DSN != "" {
			return nil, errors.New("database.dsn is only supported by PostgreSQL")
		}
		store, err = NewSQLiteStore(options.Path, options.MaxReadConns)
	case "postgres":
		if strings.TrimSpace(options.DSN) == "" {
			return nil, errors.New("database.dsn is required for PostgreSQL")
		}
		if postgresOpener == nil {
			return nil, fmt.Errorf("%w: PostgreSQL requires a build with the postgres tag", ErrBackendUnavailable)
		}
		store, err = postgresOpener(ctx, options)
	default:
		return nil, errors.New("database.driver must be sqlite or postgres")
	}
	if err != nil {
		return nil, err
	}
	store.logger = options.Logger
	store.notifySubscribers = options.NotifySubscribers
	if err := initializeStore(ctx, store, options); err != nil {
		return nil, err
	}
	return store, nil
}

func initializeStore(ctx context.Context, store initializableStore, options Options) (err error) {
	defer func() {
		if err != nil {
			err = errors.Join(err, store.Close())
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	if key := options.EncryptionKey; key != "" {
		salt, saltErr := store.EnsureKDFSalt(ctx)
		if saltErr != nil {
			return fmt.Errorf("load encryption salt: %w", saltErr)
		}
		enc, encryptionErr := NewEncryptor(key, salt)
		if encryptionErr != nil {
			return fmt.Errorf("initialize encryption: %w", encryptionErr)
		}
		store.SetEncryptor(enc)
	}
	if err = store.VerifyEncryptionKey(ctx); err != nil {
		return err
	}
	if err = store.FinalizeLegacyAgentAssignments(ctx); err != nil {
		return fmt.Errorf("finalize legacy agent assignments: %w", err)
	}
	if err = store.SyncHeartbeatGraces(ctx); err != nil {
		return fmt.Errorf("update heartbeat grace periods: %w", err)
	}
	// Only the server may: an offline command can run beside a live one.
	if options.RuntimeOwner {
		if err = store.CleanReferences(ctx); err != nil {
			return fmt.Errorf("remove references to deleted objects: %w", err)
		}
	}
	if err = store.FinalizeRequestLogPrivacy(ctx); err != nil {
		return fmt.Errorf("sanitize legacy request history: %w", err)
	}
	return nil
}
