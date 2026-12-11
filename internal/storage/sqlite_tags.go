package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrTagNameConflict = errors.New("tag name already in use")

func tagWriteError(err error) error {
	// Match only the database's unique-constraint classification. The tags
	// insert/update statements have a single caller-controlled unique field.
	var sqliteCode interface{ Code() int }
	var postgresCode interface{ SQLState() string }
	if (errors.As(err, &sqliteCode) && sqliteCode.Code() == 2067) ||
		(errors.As(err, &postgresCode) && postgresCode.SQLState() == "23505") {
		return fmt.Errorf("%w: %w", ErrTagNameConflict, err)
	}
	return err
}

func (s *SQLStore) CreateTag(ctx context.Context, t *Tag) error {
	now := formatTime(time.Now())
	id, err := insertID(ctx, s.writeDB,
		`INSERT INTO tags (name, color, created_at) VALUES (?, ?, ?)`,
		t.Name, t.Color, now)
	if err != nil {
		return fmt.Errorf("create tag: %w", tagWriteError(err))
	}
	t.ID = id
	t.CreatedAt = parseTime(now)
	return nil
}

func (s *SQLStore) ListTags(ctx context.Context) ([]*Tag, error) {
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT id, name, color, created_at FROM tags ORDER BY `+s.readDB.dialect.noCase("name")+` ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []*Tag
	for rows.Next() {
		var t Tag
		var createdAt string
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &createdAt); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTime(createdAt)
		tags = append(tags, &t)
	}
	if tags == nil {
		tags = []*Tag{}
	}
	return tags, rows.Err()
}

func (s *SQLStore) UpdateTag(ctx context.Context, t *Tag) error {
	var createdAt string
	err := s.writeDB.QueryRowContext(ctx,
		`UPDATE tags SET name = ?, color = ? WHERE id = ? RETURNING created_at`,
		t.Name, t.Color, t.ID).Scan(&createdAt)
	if err != nil {
		return tagWriteError(err)
	}
	t.CreatedAt = parseTime(createdAt)
	return nil
}

func (s *SQLStore) DeleteTag(ctx context.Context, id int64) error {
	result, err := s.writeDB.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *SQLStore) GetMonitorTags(ctx context.Context, monitorID int64, access ...MonitorAccess) ([]MonitorTag, error) {
	reader, release, err := s.monitorReader(ctx, monitorID, access...)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := reader.QueryContext(ctx,
		`SELECT mt.tag_id, t.name, t.color, mt.value
		 FROM monitor_tags mt
		 JOIN tags t ON t.id = mt.tag_id
		 WHERE mt.monitor_id = ?
		 ORDER BY `+s.readDB.dialect.noCase("t.name")+` ASC`, monitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []MonitorTag
	for rows.Next() {
		var mt MonitorTag
		if err := rows.Scan(&mt.TagID, &mt.Name, &mt.Color, &mt.Value); err != nil {
			return nil, err
		}
		tags = append(tags, mt)
	}
	if tags == nil {
		tags = []MonitorTag{}
	}
	return tags, rows.Err()
}

func (s *SQLStore) GetMonitorTagsBatch(ctx context.Context, monitorIDs []int64, access ...MonitorAccess) (map[int64][]MonitorTag, error) {
	if len(monitorIDs) == 0 {
		return map[int64][]MonitorTag{}, nil
	}

	placeholders, args := bulkArgs(monitorIDs)
	clause, accessArgs := monitorOwnerAccessSQL("mt.monitor_id", access)
	args = append(args, accessArgs...)
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT mt.monitor_id, mt.tag_id, t.name, t.color, mt.value
		 FROM monitor_tags mt
		 JOIN tags t ON t.id = mt.tag_id
		 WHERE mt.monitor_id IN (`+placeholders+`)`+clause+`
		 ORDER BY `+s.readDB.dialect.noCase("t.name")+` ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[int64][]MonitorTag)
	for rows.Next() {
		var monID int64
		var mt MonitorTag
		if err := rows.Scan(&monID, &mt.TagID, &mt.Name, &mt.Color, &mt.Value); err != nil {
			return nil, err
		}
		result[monID] = append(result[monID], mt)
	}
	return result, rows.Err()
}
