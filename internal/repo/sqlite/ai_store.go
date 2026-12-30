package sqlite

import (
	"context"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
)

func (s *Store) UpdateTrackAIEnrich(ctx context.Context, trackID, aiSummary, aiVersionTag string, cleanedAt, taggedAt int64) error {
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks
		SET ai_summary = CASE WHEN ? != '' THEN ? ELSE ai_summary END,
		    ai_version_tag = CASE WHEN ? != '' THEN ? ELSE ai_version_tag END,
		    ai_cleaned_at = CASE WHEN ? > 0 THEN ? ELSE ai_cleaned_at END,
		    ai_tagged_at = CASE WHEN ? > 0 THEN ? ELSE ai_tagged_at END,
		    updated_at = ?
		WHERE id = ?
	`, aiSummary, aiSummary, aiVersionTag, aiVersionTag, cleanedAt, cleanedAt, taggedAt, taggedAt, now, trackID)
	return err
}

func (s *Store) UpsertTrackEmbedding(ctx context.Context, emb *domain.TrackEmbedding) error {
	if emb.UpdatedAt == 0 {
		emb.UpdatedAt = pkg.NowMillis()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO track_embeddings(track_id, model, dim, doc_hash, doc_text, vector_blob, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(track_id) DO UPDATE SET
			model = excluded.model,
			dim = excluded.dim,
			doc_hash = excluded.doc_hash,
			doc_text = excluded.doc_text,
			vector_blob = excluded.vector_blob,
			updated_at = excluded.updated_at
	`, emb.TrackID, emb.Model, emb.Dim, emb.DocHash, emb.DocText, emb.VectorBlob, emb.UpdatedAt)
	return err
}

func (s *Store) ListTrackEmbeddings(ctx context.Context, model string, dim int) ([]domain.TrackEmbedding, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT track_id, model, dim, doc_hash, doc_text, vector_blob, updated_at
		FROM track_embeddings
		WHERE model = ? AND dim = ?
	`, model, dim)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.TrackEmbedding, 0)
	for rows.Next() {
		var e domain.TrackEmbedding
		if err := rows.Scan(&e.TrackID, &e.Model, &e.Dim, &e.DocHash, &e.DocText, &e.VectorBlob, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ForEachTrackEmbedding(ctx context.Context, model string, dim int, fn func(trackID, docHash string, vectorBlob []byte) error) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT track_id, doc_hash, vector_blob
		FROM track_embeddings
		WHERE model = ? AND dim = ?
	`, model, dim)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var trackID, docHash string
		var vectorBlob []byte
		if err := rows.Scan(&trackID, &docHash, &vectorBlob); err != nil {
			return err
		}
		if err := fn(trackID, docHash, vectorBlob); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) GetAIStats(ctx context.Context, model string, dim int) (*domain.AIEmbeddingStats, error) {
	st := &domain.AIEmbeddingStats{
		Model: model,
		Dim:   dim,
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks`).Scan(&st.TotalTracks); err != nil {
		return nil, err
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks WHERE ai_cleaned_at > 0`).Scan(&st.CleanedTracks)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks WHERE ai_tagged_at > 0`).Scan(&st.TaggedTracks)
	if model != "" && dim > 0 {
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM track_embeddings WHERE model = ? AND dim = ?`, model, dim).Scan(&st.IndexedTracks)
	}
	return st, nil
}

func (s *Store) DeleteTrackEmbeddingsNotMatching(ctx context.Context, model string, dim int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM track_embeddings WHERE model != ? OR dim != ?`, model, dim)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
