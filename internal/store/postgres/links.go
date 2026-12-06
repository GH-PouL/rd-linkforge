package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/skskuzan/rd-linkforge/internal/link"
)

// LinkStore stores links in PostgreSQL.
// It is safe for concurrent use.
type LinkStore struct {
	pool *pgxpool.Pool
}

var _ link.Store = (*LinkStore)(nil)

func NewLinkStore(pool *pgxpool.Pool) *LinkStore {
	return &LinkStore{pool: pool}
}

func (s *LinkStore) Create(ctx context.Context, l link.Link) (link.Link, error) {
	if err := ctx.Err(); err != nil {
		return link.Link{}, err
	}

	var expiresAt *time.Time
	if !l.ExpiresAt.IsZero() {
		expiresAt = &l.ExpiresAt
	}

	if l.CreatedAt.IsZero() {
		l.CreatedAt = time.Now().UTC()
	}

	const query = `
		INSERT INTO links
			(code, target_url, owner_id, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at
	`

	var id int64

	err := s.pool.QueryRow(ctx, query,
		l.Code,
		l.Target,
		l.OwnerID,
		expiresAt,
		l.CreatedAt,
	).Scan(&id, &l.CreatedAt)

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) &&
			pgErr.Code == "23505" &&
			pgErr.ConstraintName == "links_code_key" {
			return link.Link{}, fmt.Errorf("postgres: create link: %w", link.ErrAliasTaken)
		}

		return link.Link{}, fmt.Errorf("postgres: create link: %w", err)
	}

	l.ID = uint64(id)
	l.CreatedAt = l.CreatedAt.UTC()
	l.ExpiresAt = l.ExpiresAt.UTC()

	return l, nil
}

func (s *LinkStore) ByCode(ctx context.Context, code string) (link.Link, error) {
	if err := ctx.Err(); err != nil {
		return link.Link{}, err
	}

	const query = `
		SELECT id, code, target_url, owner_id, expires_at, created_at
		FROM links
		WHERE code = $1
	`

	l, err := scanLink(s.pool.QueryRow(ctx, query, code))
	if errors.Is(err, pgx.ErrNoRows) {
		return link.Link{}, link.ErrNotFound
	}
	if err != nil {
		return link.Link{}, fmt.Errorf("postgres: find link: %w", err)
	}

	return l, nil
}

func (s *LinkStore) ListByOwner(
	ctx context.Context,
	ownerID string,
	page link.Page,
) ([]link.Link, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	page = page.Normalize()

	afterID, err := page.AfterID()
	if err != nil {
		return nil, err
	}

	if afterID > math.MaxInt64 {
		return []link.Link{}, nil
	}

	const query = `
		SELECT id, code, target_url, owner_id, expires_at, created_at
		FROM links
		WHERE owner_id = $1
		  AND id > $2
		ORDER BY id
		LIMIT $3
	`

	rows, err := s.pool.Query(ctx, query,
		ownerID,
		int64(afterID),
		page.Limit,
	)
	if err != nil {
		return nil, fmt.Errorf("postgres: list links: %w", err)
	}
	defer rows.Close()

	result := make([]link.Link, 0, page.Limit)

	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan link: %w", err)
		}

		result = append(result, l)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read links: %w", err)
	}

	return result, nil
}

func (s *LinkStore) Delete(ctx context.Context, id uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if id > math.MaxInt64 {
		return link.ErrNotFound
	}

	const query = `DELETE FROM links WHERE id = $1`

	tag, err := s.pool.Exec(ctx, query, int64(id))
	if err != nil {
		return fmt.Errorf("postgres: delete link: %w", err)
	}

	if tag.RowsAffected() == 0 {
		return link.ErrNotFound
	}

	return nil
}

func scanLink(row pgx.Row) (link.Link, error) {
	var l link.Link
	var id int64
	var expiresAt *time.Time

	err := row.Scan(
		&id,
		&l.Code,
		&l.Target,
		&l.OwnerID,
		&expiresAt,
		&l.CreatedAt,
	)
	if err != nil {
		return link.Link{}, err
	}

	l.ID = uint64(id)
	l.CreatedAt = l.CreatedAt.UTC()

	if expiresAt != nil {
		l.ExpiresAt = expiresAt.UTC()
	}

	return l, nil
}
