package recommendation

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ecbDeveloper/netflix-architecture/apps/recommendation_ms/internal/database/sqlc"
	commonpb "github.com/ecbDeveloper/netflix-architecture/gen/go/common/v1"
	recommendationpb "github.com/ecbDeveloper/netflix-architecture/gen/go/recommendation/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	recommendationpb.UnimplementedRecommendationServiceServer
	pool    *pgxpool.Pool
	queries *sqlc.Queries
	logger  *slog.Logger
}

func NewServer(pool *pgxpool.Pool, queries *sqlc.Queries, logger *slog.Logger) recommendationpb.RecommendationServiceServer {
	return &Server{
		pool:    pool,
		queries: queries,
		logger:  logger,
	}
}

func (s *Server) GetRecommendations(ctx context.Context, req *recommendationpb.GetRecommendationsRequest) (*recommendationpb.GetRecommendationsResponse, error) {
	profileID, err := uuid.Parse(req.ProfileId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid profile_id")
	}

	if len(req.TopRatedContents) == 0 {
		s.logger.Info("no candidates provided", slog.String("profile_id", req.ProfileId))
		return &recommendationpb.GetRecommendationsResponse{}, nil
	}

	history := s.fetchWatchHistory(ctx, req.ProfileId)
	ranked := rankContents(req.TopRatedContents, history, int(req.Limit), time.Now())

	s.persistToCache(ctx, profileID, ranked)

	s.logger.Info("recommendations generated",
		slog.String("profile_id", req.ProfileId),
		slog.Int("count", len(ranked)),
		slog.Int("history_size", len(history)),
	)

	result := make([]*recommendationpb.RecommendedContent, len(ranked))
	for i, rec := range ranked {
		result[i] = &recommendationpb.RecommendedContent{
			ContentId:   rec.ContentID,
			ContentType: rec.ContentType,
			Score:       rec.Score,
			Reason:      rec.Reason,
		}
	}

	return &recommendationpb.GetRecommendationsResponse{Recommendations: result}, nil
}

// fetchWatchHistory falls back to an empty history on failure so the
// ranking degrades to rating-only instead of failing the request.
func (s *Server) fetchWatchHistory(ctx context.Context, profileID string) []historyItem {
	rows, err := s.queries.ListRecommendationHistoryByProfile(ctx, sqlc.ListRecommendationHistoryByProfileParams{
		ProfileID: pgtype.Text{String: profileID, Valid: true},
		Limit:     historyFetchLimit,
	})
	if err != nil {
		s.logger.Warn("failed to fetch watch history, falling back to rating-only",
			slog.String("profile_id", profileID),
			slog.Any("error", err),
		)
		return nil
	}

	history := make([]historyItem, len(rows))
	for i, row := range rows {
		item := historyItem{
			MovieID:     row.MovieID.String,
			EpisodeID:   row.EpisodeID.String,
			IsCompleted: row.IsCompleted.Bool,
		}
		if row.GenreID.Valid {
			genreID := row.GenreID.Int32
			item.GenreID = &genreID
		}
		// Debezium encodes Postgres TIMESTAMP as epoch microseconds.
		if row.WatchedAt.Valid {
			item.WatchedAt = time.UnixMicro(row.WatchedAt.Int64)
		}
		history[i] = item
	}

	return history
}

// persistToCache replaces the profile's cached recommendations. Failures are
// logged only, since the cache must not break the response.
func (s *Server) persistToCache(ctx context.Context, profileID uuid.UUID, recommendations []scoredContent) {
	if len(recommendations) == 0 {
		return
	}

	if err := s.replaceCachedRecommendations(ctx, profileID, recommendations); err != nil {
		s.logger.Error("failed to persist recommendations cache",
			slog.String("profile_id", profileID.String()),
			slog.Any("error", err),
		)
	}
}

func (s *Server) replaceCachedRecommendations(ctx context.Context, profileID uuid.UUID, recommendations []scoredContent) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	qtx := s.queries.WithTx(tx)

	if err := qtx.DeleteRecommendationsByProfile(ctx, profileID); err != nil {
		return fmt.Errorf("failed to delete cached recommendations: %w", err)
	}

	for _, rec := range recommendations {
		contentID, err := uuid.Parse(rec.ContentID)
		if err != nil {
			return fmt.Errorf("invalid content_id %q: %w", rec.ContentID, err)
		}

		_, err = qtx.CreateRecommendation(ctx, sqlc.CreateRecommendationParams{
			ID:          uuid.New(),
			ProfileID:   profileID,
			ContentID:   contentID,
			ContentType: toDBContentType(rec.ContentType),
			Score:       rec.Score,
			Reason:      rec.Reason,
		})
		if err != nil {
			return fmt.Errorf("failed to create cached recommendation: %w", err)
		}
	}

	return tx.Commit(ctx)
}

func toDBContentType(contentType commonpb.ContentType) sqlc.ContentTypeEnum {
	if contentType == commonpb.ContentType_CONTENT_TYPE_SERIES {
		return sqlc.ContentTypeEnumSERIES
	}
	return sqlc.ContentTypeEnumMOVIE
}
