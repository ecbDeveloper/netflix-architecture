package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ecbDeveloper/netflix-architecture/apps/recommendation_ms/internal/database/sqlc"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/segmentio/kafka-go"
)

// watchHistoryRow mirrors the watch_histories columns as serialized by Debezium.
type watchHistoryRow struct {
	ID          string  `json:"id"`
	ProfileID   string  `json:"profile_id"`
	MovieID     *string `json:"movie_id"`
	EpisodeID   *string `json:"episode_id"`
	GenreID     *int32  `json:"genre_id"`
	WatchedAt   *int64  `json:"watched_at"`
	IsCompleted *bool   `json:"is_completed"`
}

type debeziumEnvelope struct {
	Payload *struct {
		Op     string           `json:"op"`
		Before *watchHistoryRow `json:"before"`
		After  *watchHistoryRow `json:"after"`
	} `json:"payload"`
}

const (
	opCreate   = "c"
	opUpdate   = "u"
	opSnapshot = "r"
	opDelete   = "d"

	fetchRetryDelay = 2 * time.Second
)

// HistoryConsumer replicates watch_histories CDC events from the history
// service into the local recommendation_history table.
type HistoryConsumer struct {
	reader  *kafka.Reader
	queries *sqlc.Queries
	logger  *slog.Logger
}

func NewHistoryConsumer(brokers []string, topic, groupID string, queries *sqlc.Queries, logger *slog.Logger) *HistoryConsumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		Topic:       topic,
		GroupID:     groupID,
		StartOffset: kafka.FirstOffset,
	})

	return &HistoryConsumer{
		reader:  reader,
		queries: queries,
		logger:  logger,
	}
}

func (c *HistoryConsumer) Start(ctx context.Context) {
	c.logger.Info("started kafka consumer", slog.String("topic", c.reader.Config().Topic))
	defer c.reader.Close()

	for {
		msg, err := c.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.logger.Error("failed to fetch kafka message", slog.Any("error", err))

			select {
			case <-ctx.Done():
				return
			case <-time.After(fetchRetryDelay):
			}
			continue
		}

		if err := c.processMessage(ctx, msg); err != nil {
			// Offset is not committed, but a later successful commit moves past it.
			c.logger.Error("failed to process message",
				slog.Int64("offset", msg.Offset),
				slog.Any("error", err),
			)
			continue
		}

		if err := c.reader.CommitMessages(ctx, msg); err != nil && !errors.Is(err, context.Canceled) {
			c.logger.Error("failed to commit kafka message", slog.Any("error", err))
		}
	}
}

func (c *HistoryConsumer) processMessage(ctx context.Context, msg kafka.Message) error {
	// Debezium emits an empty-valued tombstone after every delete.
	if len(msg.Value) == 0 {
		return nil
	}

	var envelope debeziumEnvelope
	if err := json.Unmarshal(msg.Value, &envelope); err != nil {
		return fmt.Errorf("failed to decode debezium payload: %w", err)
	}

	if envelope.Payload == nil {
		return nil
	}

	payload := envelope.Payload

	switch payload.Op {
	case opCreate, opUpdate, opSnapshot:
		return c.upsert(ctx, payload.After)
	case opDelete:
		return c.delete(ctx, payload.Before)
	}

	return nil
}

func (c *HistoryConsumer) upsert(ctx context.Context, row *watchHistoryRow) error {
	if row == nil || row.ID == "" || row.ProfileID == "" {
		return nil
	}

	err := c.queries.UpsertRecommendationHistory(ctx, sqlc.UpsertRecommendationHistoryParams{
		ID:          row.ID,
		ProfileID:   pgtype.Text{String: row.ProfileID, Valid: true},
		MovieID:     toText(row.MovieID),
		EpisodeID:   toText(row.EpisodeID),
		GenreID:     toInt4(row.GenreID),
		WatchedAt:   toInt8(row.WatchedAt),
		IsCompleted: toBool(row.IsCompleted),
	})
	if err != nil {
		return fmt.Errorf("failed to upsert recommendation history: %w", err)
	}

	c.logger.Info("processed upsert",
		slog.String("profile_id", row.ProfileID),
		slog.String("record_id", row.ID),
	)

	return nil
}

func (c *HistoryConsumer) delete(ctx context.Context, row *watchHistoryRow) error {
	if row == nil || row.ID == "" {
		return nil
	}

	if err := c.queries.DeleteRecommendationHistory(ctx, row.ID); err != nil {
		return fmt.Errorf("failed to delete recommendation history: %w", err)
	}

	c.logger.Info("processed delete", slog.String("record_id", row.ID))

	return nil
}

func toText(v *string) pgtype.Text {
	if v == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *v, Valid: true}
}

func toInt4(v *int32) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *v, Valid: true}
}

func toInt8(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

func toBool(v *bool) pgtype.Bool {
	if v == nil {
		return pgtype.Bool{}
	}
	return pgtype.Bool{Bool: *v, Valid: true}
}
