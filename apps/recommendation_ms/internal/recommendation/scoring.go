package recommendation

import (
	"math"
	"sort"
	"time"

	commonpb "github.com/ecbDeveloper/netflix-architecture/gen/go/common/v1"
	recommendationpb "github.com/ecbDeveloper/netflix-architecture/gen/go/recommendation/v1"
)

const (
	weightGenre   = 0.55
	weightRating  = 0.30
	weightRecency = 0.15

	recencyPenaltyDays  = 30
	completedGenreBoost = 1.5
	historyFetchLimit   = 200

	defaultGenreAffinity = 0.5
	unknownGenreAffinity = 0.1
	topGenreThreshold    = 0.7
	highRatedThreshold   = 0.8
)

type historyItem struct {
	MovieID     string
	EpisodeID   string
	GenreID     *int32
	WatchedAt   time.Time
	IsCompleted bool
}

type scoredContent struct {
	ContentID   string
	ContentType commonpb.ContentType
	Score       float64
	Reason      string
}

func rankContents(candidates []*recommendationpb.TopRatedContent, history []historyItem, limit int, now time.Time) []scoredContent {
	genreProfile := buildGenreProfile(history)
	watchedIDs := extractWatchedContentIDs(history)
	recentlyWatchedIDs := extractRecentlyWatchedIDs(history, now.AddDate(0, 0, -recencyPenaltyDays))
	ratingMap := buildNormalizedRatingMap(candidates)

	scored := make([]scoredContent, 0, len(candidates))
	for _, content := range candidates {
		contentID := content.ContentId

		if _, recent := recentlyWatchedIDs[contentID]; recent {
			continue
		}

		genreScore := genreAffinityScore(content.GenreId, genreProfile)
		ratingScore := ratingMap[contentID]

		recencyScore := 1.0
		if _, watched := watchedIDs[contentID]; watched {
			recencyScore = 0.5
		}

		finalScore := weightGenre*genreScore + weightRating*ratingScore + weightRecency*recencyScore

		scored = append(scored, scoredContent{
			ContentID:   contentID,
			ContentType: content.ContentType,
			Score:       roundTo(finalScore, 4),
			Reason:      buildReason(ratingScore, content.GenreId, genreProfile),
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})

	if limit < 0 {
		limit = 0
	}
	if limit < len(scored) {
		scored = scored[:limit]
	}

	return scored
}

// buildGenreProfile returns each genre's affinity normalized to [0, 1],
// where completed items weigh more than partially watched ones.
func buildGenreProfile(history []historyItem) map[int32]float64 {
	raw := make(map[int32]float64)
	for _, item := range history {
		if item.GenreID == nil {
			continue
		}
		weight := 1.0
		if item.IsCompleted {
			weight = completedGenreBoost
		}
		raw[*item.GenreID] += weight
	}

	if len(raw) == 0 {
		return raw
	}

	maxCount := 0.0
	for _, count := range raw {
		maxCount = math.Max(maxCount, count)
	}

	for genreID, count := range raw {
		raw[genreID] = count / maxCount
	}

	return raw
}

func extractWatchedContentIDs(history []historyItem) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, item := range history {
		addContentIDs(ids, item)
	}
	return ids
}

func extractRecentlyWatchedIDs(history []historyItem, cutoff time.Time) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, item := range history {
		if item.WatchedAt.IsZero() || item.WatchedAt.Before(cutoff) {
			continue
		}
		addContentIDs(ids, item)
	}
	return ids
}

func addContentIDs(ids map[string]struct{}, item historyItem) {
	if item.MovieID != "" {
		ids[item.MovieID] = struct{}{}
	}
	if item.EpisodeID != "" {
		ids[item.EpisodeID] = struct{}{}
	}
}

// buildNormalizedRatingMap min-max normalizes avg_rating across candidates.
func buildNormalizedRatingMap(candidates []*recommendationpb.TopRatedContent) map[string]float64 {
	ratings := make(map[string]float64, len(candidates))
	if len(candidates) == 0 {
		return ratings
	}

	minRating, maxRating := candidates[0].AvgRating, candidates[0].AvgRating
	for _, c := range candidates {
		minRating = math.Min(minRating, c.AvgRating)
		maxRating = math.Max(maxRating, c.AvgRating)
	}

	span := maxRating - minRating
	for _, c := range candidates {
		if span == 0 {
			ratings[c.ContentId] = 1.0
			continue
		}
		ratings[c.ContentId] = (c.AvgRating - minRating) / span
	}

	return ratings
}

func genreAffinityScore(genreID int32, genreProfile map[int32]float64) float64 {
	if len(genreProfile) == 0 {
		return defaultGenreAffinity
	}
	if score, ok := genreProfile[genreID]; ok {
		return score
	}
	return unknownGenreAffinity
}

func buildReason(ratingScore float64, genreID int32, genreProfile map[int32]float64) string {
	affinity, ok := genreProfile[genreID]
	isTopGenre := ok && affinity >= topGenreThreshold
	isHighRated := ratingScore >= highRatedThreshold

	switch {
	case isTopGenre && isHighRated:
		return "Top no seu gênero favorito"
	case isTopGenre:
		return "Baseado no seu histórico"
	case isHighRated:
		return "Muito bem avaliado"
	default:
		return "Recomendado para você"
	}
}

func roundTo(value float64, decimals int) float64 {
	factor := math.Pow(10, float64(decimals))
	return math.Round(value*factor) / factor
}
