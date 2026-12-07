-- name: UpsertRecommendationHistory :exec
INSERT INTO recommendation_history (
  id,
  profile_id,
  movie_id,
  episode_id,
  genre_id,
  watched_at,
  is_completed
) VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (id) DO UPDATE SET
  movie_id = EXCLUDED.movie_id,
  episode_id = EXCLUDED.episode_id,
  genre_id = EXCLUDED.genre_id,
  watched_at = EXCLUDED.watched_at,
  is_completed = EXCLUDED.is_completed;

-- name: DeleteRecommendationHistory :exec
DELETE FROM recommendation_history WHERE id = $1;

-- name: ListRecommendationHistoryByProfile :many
SELECT movie_id, episode_id, genre_id, watched_at, is_completed
FROM recommendation_history
WHERE profile_id = $1
ORDER BY watched_at DESC
LIMIT $2;
