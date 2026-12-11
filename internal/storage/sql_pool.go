package storage

import (
	"context"
	"database/sql"
	"time"
)

type sqlDialect uint8

const (
	sqliteDialect sqlDialect = iota
	postgresDialect
)

func (dialect sqlDialect) bind(query string) string {
	if dialect == postgresDialect {
		return postgresBind(query)
	}
	return query
}

// sqlPool preserves database/sql's connection and statement management. Only
// positional parameter notation and explicit read-snapshot isolation differ.
type sqlPool struct {
	*sql.DB
	dialect sqlDialect
	guard   func() error
	// writer transactions survive cancellation of the context that began them.
	writer bool
}

// writeTimeout bounds a write that nothing else can interrupt. PostgreSQL's
// writer connection does not outlive a timeout, so it is far beyond any write
// that still makes progress.
const writeTimeout = 5 * time.Minute

// uninterrupted lets a write that has started finish without its caller.
func uninterrupted(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
}

func (pool *sqlPool) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := checkSQLGuard(pool.guard); err != nil {
		return nil, err
	}
	return pool.DB.ExecContext(ctx, pool.dialect.bind(query), cleanArgs(args)...)
}

func (pool *sqlPool) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := checkSQLGuard(pool.guard); err != nil {
		return nil, err
	}
	return pool.DB.QueryContext(ctx, pool.dialect.bind(query), cleanArgs(args)...)
}

func (pool *sqlPool) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	ctx = guardedSQLContext(ctx, pool.guard)
	return pool.DB.QueryRowContext(ctx, pool.dialect.bind(query), cleanArgs(args)...)
}

func (pool *sqlPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	if err := checkSQLGuard(pool.guard); err != nil {
		return nil, err
	}
	return pool.DB.PrepareContext(ctx, pool.dialect.bind(query))
}

func (pool *sqlPool) Exec(query string, args ...any) (sql.Result, error) {
	return pool.ExecContext(context.Background(), query, args...)
}

func (pool *sqlPool) Query(query string, args ...any) (*sql.Rows, error) {
	return pool.QueryContext(context.Background(), query, args...)
}

func (pool *sqlPool) QueryRow(query string, args ...any) *sql.Row {
	return pool.QueryRowContext(context.Background(), query, args...)
}

func (pool *sqlPool) Prepare(query string) (*sql.Stmt, error) {
	return pool.PrepareContext(context.Background(), query)
}

func (pool *sqlPool) BeginTx(ctx context.Context, options *sql.TxOptions) (*sqlTransaction, error) {
	if err := checkSQLGuard(pool.guard); err != nil {
		return nil, err
	}
	if pool.dialect == postgresDialect && options != nil && options.ReadOnly && options.Isolation == sql.LevelDefault {
		copy := *options
		copy.Isolation = sql.LevelRepeatableRead
		options = &copy
	}
	if pool.writer {
		return pool.beginWrite(ctx, options)
	}
	tx, err := pool.DB.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return &sqlTransaction{Tx: tx, dialect: pool.dialect, guard: pool.guard, release: func() {}}, nil
}

// beginWrite waits for the writer under ctx, then leaves ctx behind.
func (pool *sqlPool) beginWrite(ctx context.Context, options *sql.TxOptions) (*sqlTransaction, error) {
	conn, err := pool.DB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := uninterrupted(ctx)
	release := func() {
		cancel()
		_ = conn.Close()
	}
	tx, err := conn.BeginTx(ctx, options)
	if err != nil {
		release()
		return nil, err
	}
	return &sqlTransaction{Tx: tx, dialect: pool.dialect, guard: pool.guard, ctx: ctx, release: release}, nil
}

func (pool *sqlPool) Begin() (*sqlTransaction, error) {
	return pool.BeginTx(context.Background(), nil)
}

type sqlTransaction struct {
	*sql.Tx
	dialect sqlDialect
	guard   func() error
	// ctx replaces the caller's context in a write transaction.
	ctx     context.Context
	release func()
}

func (tx *sqlTransaction) context(ctx context.Context) context.Context {
	if tx.ctx != nil {
		return tx.ctx
	}
	return ctx
}

func checkSQLGuard(guard func() error) error {
	if guard != nil {
		return guard()
	}
	return nil
}

func guardedSQLContext(ctx context.Context, guard func() error) context.Context {
	if checkSQLGuard(guard) == nil {
		return ctx
	}
	// database/sql defers QueryRow errors until Scan and does not expose a row
	// constructor. A canceled private context blocks SQL execution while
	// preserving that API; the ownership callback reports the specific cause.
	blocked, cancel := context.WithCancel(ctx)
	cancel()
	return blocked
}

func (tx *sqlTransaction) Rollback() error {
	defer tx.release()
	return tx.Tx.Rollback()
}

func (tx *sqlTransaction) Commit() error {
	defer tx.release()
	if err := checkSQLGuard(tx.guard); err != nil {
		_ = tx.Tx.Rollback()
		return err
	}
	return tx.Tx.Commit()
}

func (tx *sqlTransaction) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := checkSQLGuard(tx.guard); err != nil {
		return nil, err
	}
	return tx.Tx.ExecContext(tx.context(ctx), tx.dialect.bind(query), cleanArgs(args)...)
}

func (tx *sqlTransaction) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := checkSQLGuard(tx.guard); err != nil {
		return nil, err
	}
	return tx.Tx.QueryContext(tx.context(ctx), tx.dialect.bind(query), cleanArgs(args)...)
}

func (tx *sqlTransaction) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	ctx = guardedSQLContext(tx.context(ctx), tx.guard)
	return tx.Tx.QueryRowContext(ctx, tx.dialect.bind(query), cleanArgs(args)...)
}

func (tx *sqlTransaction) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	if err := checkSQLGuard(tx.guard); err != nil {
		return nil, err
	}
	return tx.Tx.PrepareContext(tx.context(ctx), tx.dialect.bind(query))
}

func (tx *sqlTransaction) Exec(query string, args ...any) (sql.Result, error) {
	return tx.ExecContext(context.Background(), query, args...)
}

func (tx *sqlTransaction) Query(query string, args ...any) (*sql.Rows, error) {
	return tx.QueryContext(context.Background(), query, args...)
}

func (tx *sqlTransaction) QueryRow(query string, args ...any) *sql.Row {
	return tx.QueryRowContext(context.Background(), query, args...)
}

func (tx *sqlTransaction) Prepare(query string) (*sql.Stmt, error) {
	return tx.PrepareContext(context.Background(), query)
}
