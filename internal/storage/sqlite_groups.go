package storage

import (
	"context"
	"errors"
	"time"
)

var ErrGroupNameConflict = errors.New("group name already in use")

// groupNameTaken looks for another group with the name. Older versions allowed
// duplicates, so the database has no unique index that refuses one.
func groupNameTaken(ctx context.Context, tx *sqlTransaction, name string, id int64) error {
	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM monitor_groups WHERE name=? AND id<>?)`, name, id).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return ErrGroupNameConflict
	}
	return nil
}

func (s *SQLStore) CreateMonitorGroup(ctx context.Context, g *MonitorGroup) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := groupNameTaken(ctx, tx, g.Name, 0); err != nil {
		return err
	}
	now := formatTime(time.Now())
	id, err := insertID(ctx, tx,
		`INSERT INTO monitor_groups (name, sort_order, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		g.Name, g.SortOrder, now, now)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	g.ID = id
	g.CreatedAt = parseTime(now)
	g.UpdatedAt = parseTime(now)
	return nil
}

func (s *SQLStore) GetMonitorGroup(ctx context.Context, id int64) (*MonitorGroup, error) {
	var g MonitorGroup
	var createdAt, updatedAt string
	err := s.readDB.QueryRowContext(ctx,
		`SELECT id, name, sort_order, created_at, updated_at FROM monitor_groups WHERE id=?`, id).
		Scan(&g.ID, &g.Name, &g.SortOrder, &createdAt, &updatedAt)
	if err != nil {
		return nil, err
	}
	g.CreatedAt = parseTime(createdAt)
	g.UpdatedAt = parseTime(updatedAt)
	return &g, nil
}

func (s *SQLStore) ListMonitorGroups(ctx context.Context) ([]*MonitorGroup, error) {
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT id, name, sort_order, created_at, updated_at FROM monitor_groups ORDER BY sort_order, `+s.readDB.dialect.noCase("name"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []*MonitorGroup
	for rows.Next() {
		var g MonitorGroup
		var createdAt, updatedAt string
		if err := rows.Scan(&g.ID, &g.Name, &g.SortOrder, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		g.CreatedAt = parseTime(createdAt)
		g.UpdatedAt = parseTime(updatedAt)
		groups = append(groups, &g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if groups == nil {
		groups = []*MonitorGroup{}
	}
	return groups, nil
}

func (s *SQLStore) UpdateMonitorGroup(ctx context.Context, g *MonitorGroup) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM monitor_groups WHERE id=?`, g.ID).Scan(&name); err != nil {
		return err
	}
	if CleanText(g.Name) != name {
		if err := groupNameTaken(ctx, tx, g.Name, g.ID); err != nil {
			return err
		}
	}
	now := formatTime(time.Now())
	var createdAt, updatedAt string
	if err := tx.QueryRowContext(ctx,
		`UPDATE monitor_groups SET name=?, sort_order=?, updated_at=? WHERE id=? RETURNING created_at, updated_at`,
		g.Name, g.SortOrder, now, g.ID).Scan(&createdAt, &updatedAt); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	g.CreatedAt, g.UpdatedAt = parseTime(createdAt), parseTime(updatedAt)
	return nil
}
