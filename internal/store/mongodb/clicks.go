package mongodb

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/skskuzan/rd-linkforge/internal/click"
)

const clickTTLSeconds = 90 * 24 * 60 * 60

// ClickStore stores raw click events in MongoDB.
// It is safe for concurrent use.
type ClickStore struct {
	collection *mongo.Collection
}

var _ click.Store = (*ClickStore)(nil)

type clickDocument struct {
	Code      string    `bson:"code"`
	At        time.Time `bson:"ts"`
	IPHash    string    `bson:"ip_hash"`
	Referer   string    `bson:"referer"`
	UserAgent string    `bson:"user_agent"`
	Country   string    `bson:"country"`
}

func NewClickStore(db *mongo.Database) *ClickStore {
	return &ClickStore{
		collection: db.Collection("clicks"),
	}
}

func (s *ClickStore) EnsureIndexes(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	indexes := []mongo.IndexModel{
		{
			Keys: bson.D{
				{Key: "code", Value: 1},
				{Key: "ts", Value: 1},
			},
		},
		{
			Keys: bson.D{
				{Key: "ts", Value: 1},
			},
			Options: options.Index().
				SetExpireAfterSeconds(clickTTLSeconds),
		},
	}

	if _, err := s.collection.Indexes().CreateMany(ctx, indexes); err != nil {
		return fmt.Errorf("mongodb: ensure indexes: %w", err)
	}

	return nil
}

func (s *ClickStore) Append(ctx context.Context, batch []click.Click) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if len(batch) == 0 {
		return nil
	}

	docs := make([]clickDocument, 0, len(batch))

	for _, c := range batch {
		docs = append(docs, clickDocument{
			Code:      c.Code,
			At:        c.At.UTC(),
			IPHash:    c.IPHash,
			Referer:   c.Referer,
			UserAgent: c.UserAgent,
			Country:   c.Country,
		})
	}

	if _, err := s.collection.InsertMany(ctx, docs); err != nil {
		return fmt.Errorf("mongodb: append clicks: %w", err)
	}

	return nil
}

func (s *ClickStore) Range(
	ctx context.Context,
	code string,
	w click.Window,
) ([]click.Click, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	filter := bson.D{
		{Key: "code", Value: code},
		{Key: "ts", Value: bson.D{
			{Key: "$gte", Value: w.From},
			{Key: "$lt", Value: w.To},
		}},
	}

	opts := options.Find().SetSort(
		bson.D{{Key: "ts", Value: 1}},
	)

	cursor, err := s.collection.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("mongodb: find clicks: %w", err)
	}

	var docs []clickDocument

	if err := cursor.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("mongodb: read clicks: %w", err)
	}

	result := make([]click.Click, 0, len(docs))

	for _, d := range docs {
		result = append(result, click.Click{
			Code:      d.Code,
			At:        d.At.UTC(),
			IPHash:    d.IPHash,
			Referer:   d.Referer,
			UserAgent: d.UserAgent,
			Country:   d.Country,
		})
	}

	return result, nil
}
