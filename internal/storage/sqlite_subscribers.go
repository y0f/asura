package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
)

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func (s *SQLStore) CreateStatusPageSubscriber(ctx context.Context, sub *StatusPageSubscriber) error {
	created, err := insertSubscriber(ctx, s.writeDB, sub)
	if err != nil {
		return err
	}
	*sub = *created
	return nil
}

func insertSubscriber(ctx context.Context, writer insertIDExecutor, sub *StatusPageSubscriber) (*StatusPageSubscriber, error) {
	token, err := generateToken()
	if err != nil {
		return nil, err
	}

	confirmed := boolToInt(sub.Confirmed)
	id, err := insertID(ctx, writer,
		`INSERT INTO status_page_subscribers (status_page_id, type, email, webhook_url, confirmed, token)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		sub.StatusPageID, sub.Type, sub.Email, sub.WebhookURL, confirmed, token)
	if err != nil {
		return nil, fmt.Errorf("create subscriber: %w", err)
	}
	created := *sub
	created.ID, created.Token = id, token
	return &created, nil
}

func (s *SQLStore) GetSubscriberByToken(ctx context.Context, token string) (*StatusPageSubscriber, error) {
	row := s.readDB.QueryRowContext(ctx,
		`SELECT id, status_page_id, type, email, webhook_url, confirmed, token, created_at
		 FROM status_page_subscribers WHERE token = ?`, token)
	return scanSubscriber(row)
}

func (s *SQLStore) GetSubscriber(ctx context.Context, id int64) (*StatusPageSubscriber, error) {
	return scanSubscriber(s.readDB.QueryRowContext(ctx,
		`SELECT id, status_page_id, type, email, webhook_url, confirmed, token, created_at
		 FROM status_page_subscribers WHERE id = ?`, id))
}

func (s *SQLStore) CountSubscribersByPage(ctx context.Context, pageID int64) (int64, error) {
	var count int64
	err := s.readDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM status_page_subscribers WHERE status_page_id = ? AND confirmed = 1`,
		pageID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count subscribers: %w", err)
	}
	return count, nil
}

func (s *SQLStore) DeleteSubscriber(ctx context.Context, pageID, id int64) error {
	res, err := s.writeDB.ExecContext(ctx,
		`DELETE FROM status_page_subscribers WHERE id = ? AND status_page_id = ?`, id, pageID)
	if err != nil {
		return fmt.Errorf("delete subscriber: %w", err)
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

func scanSubscriber(row scanner) (*StatusPageSubscriber, error) {
	var sub StatusPageSubscriber
	var confirmed int
	var createdAt string
	err := row.Scan(&sub.ID, &sub.StatusPageID, &sub.Type, &sub.Email, &sub.WebhookURL, &confirmed, &sub.Token, &createdAt)
	if err != nil {
		return nil, err
	}
	sub.Confirmed = confirmed == 1
	sub.CreatedAt = parseTime(createdAt)
	return &sub, nil
}

func (s *SQLStore) ListConfirmedSubscribers(ctx context.Context, pageID int64) ([]*StatusPageSubscriber, error) {
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT id, status_page_id, type, email, webhook_url, confirmed, token, created_at
		 FROM status_page_subscribers
		 WHERE status_page_id = ? AND confirmed = 1 ORDER BY id`, pageID)
	if err != nil {
		return nil, fmt.Errorf("list confirmed subscribers: %w", err)
	}
	defer rows.Close()

	var subs []*StatusPageSubscriber
	for rows.Next() {
		sub, err := scanSubscriber(rows)
		if err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}
