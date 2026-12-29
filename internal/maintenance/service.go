package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"bhm-be-go/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Record struct {
	ID          string     `json:"id"`
	RoomID      string     `json:"roomId"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	OpenedAt    time.Time  `json:"openedAt"`
	ResolvedAt  *time.Time `json:"resolvedAt"`
}

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

func (s *Service) Create(ctx context.Context, roomID, actorID, title, description string) (Record, error) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	fields := map[string]string{}
	if title == "" || len(title) > 120 {
		fields["title"] = "A maintenance title is required and must be at most 120 characters."
	}
	if len(description) > 2000 {
		fields["description"] = "Description must be at most 2000 characters."
	}
	if len(fields) > 0 {
		return Record{}, platform.ValidationError(fields)
	}
	var propertyID string
	err := s.pool.QueryRow(ctx, `SELECT property_id FROM rooms WHERE id = $1`, roomID).Scan(&propertyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, platform.NotFound("Room not found.")
	}
	if err != nil {
		return Record{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
		INSERT INTO maintenance_records (property_id, room_id, title, description, created_by)
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid)
		RETURNING id`, propertyID, roomID, title, description, actorID,
	).Scan(&id)
	if err != nil {
		return Record{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) Get(ctx context.Context, id string) (Record, error) {
	var (
		record     Record
		resolvedAt sql.NullTime
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, room_id, title, description, status, opened_at, resolved_at
		FROM maintenance_records WHERE id = $1`, id,
	).Scan(&record.ID, &record.RoomID, &record.Title, &record.Description, &record.Status, &record.OpenedAt, &resolvedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, platform.NotFound("Maintenance record not found.")
	}
	if err != nil {
		return Record{}, err
	}
	if resolvedAt.Valid {
		t := resolvedAt.Time
		record.ResolvedAt = &t
	}
	return record, nil
}

func (s *Service) Resolve(ctx context.Context, id string) (Record, error) {
	_, err := s.pool.Exec(ctx, `
		UPDATE maintenance_records
		SET status = 'RESOLVED', resolved_at = COALESCE(resolved_at, now())
		WHERE id = $1`, id)
	if err != nil {
		return Record{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) ListByRoom(ctx context.Context, roomID string) ([]Record, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, room_id, title, description, status, opened_at, resolved_at
		FROM maintenance_records
		WHERE room_id = $1
		ORDER BY opened_at DESC, id DESC`, roomID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []Record{}
	for rows.Next() {
		var (
			record     Record
			resolvedAt sql.NullTime
		)
		if err := rows.Scan(&record.ID, &record.RoomID, &record.Title, &record.Description, &record.Status, &record.OpenedAt, &resolvedAt); err != nil {
			return nil, err
		}
		if resolvedAt.Valid {
			t := resolvedAt.Time
			record.ResolvedAt = &t
		}
		records = append(records, record)
	}
	return records, rows.Err()
}
