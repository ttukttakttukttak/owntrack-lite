package db

import (
	"context"
	"database/sql"
)

type DailyProof struct {
	Day                string `json:"day"`
	TZ                 string `json:"tz"`
	FromTst            int64  `json:"from_tst"`
	ToTst              int64  `json:"to_tst"`
	PointCount         int64  `json:"point_count"`
	PointsSHA256       string `json:"points_sha256"`
	PrevManifestSHA256 string `json:"prev_manifest_sha256,omitempty"`
	ManifestJSON       string `json:"-"`
	ManifestSHA256     string `json:"manifest_sha256"`
	TSAURL             string `json:"tsa_url"`
	TSRBlob            []byte `json:"-"`
	SealedAt           int64  `json:"sealed_at"`
}

func (s *Store) GetDailyProof(ctx context.Context, day string) (*DailyProof, error) {
	var p DailyProof
	err := s.DB.QueryRowContext(ctx, `
		SELECT day, tz, from_tst, to_tst, point_count, points_sha256,
		       prev_manifest_sha256, manifest_json, manifest_sha256, tsa_url, tsr_blob, sealed_at
		FROM daily_proofs
		WHERE day = ?
	`, day).Scan(
		&p.Day, &p.TZ, &p.FromTst, &p.ToTst, &p.PointCount, &p.PointsSHA256,
		&p.PrevManifestSHA256, &p.ManifestJSON, &p.ManifestSHA256, &p.TSAURL, &p.TSRBlob, &p.SealedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) GetPrevManifestHash(ctx context.Context, beforeDay string) (string, error) {
	var h string
	err := s.DB.QueryRowContext(ctx, `
		SELECT manifest_sha256
		FROM daily_proofs
		WHERE day < ?
		ORDER BY day DESC
		LIMIT 1
	`, beforeDay).Scan(&h)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return h, err
}

func (s *Store) SaveDailyProof(ctx context.Context, p *DailyProof) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO daily_proofs(
			day, tz, from_tst, to_tst, point_count, points_sha256,
			prev_manifest_sha256, manifest_json, manifest_sha256, tsa_url, tsr_blob, sealed_at
		)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(day) DO UPDATE SET
			tz=excluded.tz,
			from_tst=excluded.from_tst,
			to_tst=excluded.to_tst,
			point_count=excluded.point_count,
			points_sha256=excluded.points_sha256,
			prev_manifest_sha256=excluded.prev_manifest_sha256,
			manifest_json=excluded.manifest_json,
			manifest_sha256=excluded.manifest_sha256,
			tsa_url=excluded.tsa_url,
			tsr_blob=excluded.tsr_blob,
			sealed_at=excluded.sealed_at
	`, p.Day, p.TZ, p.FromTst, p.ToTst, p.PointCount, p.PointsSHA256,
		p.PrevManifestSHA256, p.ManifestJSON, p.ManifestSHA256, p.TSAURL, p.TSRBlob, p.SealedAt)
	return err
}

func (s *Store) ListDailyProofsInRange(ctx context.Context, fromDay, toDay string) ([]DailyProof, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT day, tz, from_tst, to_tst, point_count, points_sha256,
		       prev_manifest_sha256, manifest_json, manifest_sha256, tsa_url, tsr_blob, sealed_at
		FROM daily_proofs
		WHERE day >= ? AND day <= ?
		ORDER BY day ASC
	`, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DailyProof
	for rows.Next() {
		var p DailyProof
		if err := rows.Scan(
			&p.Day, &p.TZ, &p.FromTst, &p.ToTst, &p.PointCount, &p.PointsSHA256,
			&p.PrevManifestSHA256, &p.ManifestJSON, &p.ManifestSHA256, &p.TSAURL, &p.TSRBlob, &p.SealedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ListRecentDailyProofs(ctx context.Context, limit int) ([]DailyProof, error) {
	if limit <= 0 || limit > 365 {
		limit = 60
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT day, tz, from_tst, to_tst, point_count, points_sha256,
		       prev_manifest_sha256, manifest_json, manifest_sha256, tsa_url, tsr_blob, sealed_at
		FROM daily_proofs
		ORDER BY day DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DailyProof
	for rows.Next() {
		var p DailyProof
		if err := rows.Scan(
			&p.Day, &p.TZ, &p.FromTst, &p.ToTst, &p.PointCount, &p.PointsSHA256,
			&p.PrevManifestSHA256, &p.ManifestJSON, &p.ManifestSHA256, &p.TSAURL, &p.TSRBlob, &p.SealedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CountDailyProofs(ctx context.Context) (int, error) {
	var cnt int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM daily_proofs`).Scan(&cnt)
	return cnt, err
}

// ListUnsealedPastDays returns all distinct past dates (YYYY-MM-DD, strictly before beforeDay)
// that have at least one point and do not yet exist in daily_proofs, ordered oldest-first.
func (s *Store) ListUnsealedPastDays(ctx context.Context, tzOffsetSec int64, beforeDay string, beforeTst int64) ([]string, error) {
	sealedRows, err := s.DB.QueryContext(ctx, `SELECT day FROM daily_proofs`)
	if err != nil {
		return nil, err
	}
	sealed := map[string]struct{}{}
	for sealedRows.Next() {
		var d string
		if sealedRows.Scan(&d) == nil {
			sealed[d] = struct{}{}
		}
	}
	sealedRows.Close()

	rows, err := s.DB.QueryContext(ctx, `
		SELECT strftime('%Y-%m-%d', tst + ?, 'unixepoch') AS d
		FROM points
		WHERE tst > 0 AND tst < ?
		GROUP BY d
		ORDER BY d ASC
	`, tzOffsetSec, beforeTst)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		if d == "" || d >= beforeDay {
			continue
		}
		if _, ok := sealed[d]; !ok {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}
