package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"time"
)

const (
	ShareModeLive           = "live"
	ShareModeHistory        = "history"
	ShareModeLiveAndHistory = "live_and_history"
)

var shareSlugRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{4,48}$`)

const shareSlugAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
const defaultShareSlugLen = 20

type Share struct {
	ID             int64  `json:"id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Mode           string `json:"mode"` // "live" | "history" | "live_and_history"
	DeviceID       int64  `json:"device_id"`
	FromTst        int64  `json:"from_tst"`
	ToTst          int64  `json:"to_tst"`
	LiveTrailHours int    `json:"live_trail_hours"`
	PasswordHash        string `json:"-"`
	HasPassword         bool   `json:"has_password"`
	ShowPlaces          bool   `json:"show_places"`
	AllowAdvancedLayers bool   `json:"allow_advanced_layers"`
	ExpiresAt           int64  `json:"expires_at"`
	Enabled        bool   `json:"enabled"`
	ViewCount      int64  `json:"view_count"`
	LastViewedAt   int64  `json:"last_viewed_at"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

func (sh *Share) IsExpired(now int64) bool {
	return sh.ExpiresAt > 0 && now > sh.ExpiresAt
}

func (sh *Share) IsActive(now int64) bool {
	return sh.Enabled && !sh.IsExpired(now)
}

func GenerateShareSlug(length int) (string, error) {
	if length < 8 {
		length = defaultShareSlugLen
	}
	max := big.NewInt(int64(len(shareSlugAlphabet)))
	var b strings.Builder
	b.Grow(length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(shareSlugAlphabet[n.Int64()])
	}
	return b.String(), nil
}

func ValidateShareSlug(slug string) error {
	if !shareSlugRe.MatchString(slug) {
		return errors.New("공유 URL 경로는 4~48자의 영문, 숫자, -, _ 만 사용할 수 있습니다")
	}
	return nil
}

func NormalizeShareMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case ShareModeLive:
		return ShareModeLive, nil
	case ShareModeHistory:
		return ShareModeHistory, nil
	case ShareModeLiveAndHistory:
		return ShareModeLiveAndHistory, nil
	default:
		return "", errors.New("유효하지 않은 공유 모드입니다 (live, history, live_and_history)")
	}
}

func HashSharePassword(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	return HashPasswordArgon2id(password)
}

func VerifySharePassword(encodedHash, password string) bool {
	return VerifyPasswordHash(encodedHash, password)
}

// SharePasswordVersion returns a short opaque fingerprint of the password hash
// so viewer unlock cookies are automatically invalidated when the password changes.
func SharePasswordVersion(encodedHash string) string {
	if encodedHash == "" {
		return "none"
	}
	sum := sha256.Sum256([]byte(encodedHash))
	return hex.EncodeToString(sum[:6])
}

func validateShare(sh *Share) error {
	sh.Name = strings.TrimSpace(sh.Name)
	if sh.Name == "" {
		return errors.New("공유 이름을 입력하세요")
	}
	if len([]rune(sh.Name)) > 80 {
		return errors.New("공유 이름은 80자 이하여야 합니다")
	}
	mode, err := NormalizeShareMode(sh.Mode)
	if err != nil {
		return err
	}
	sh.Mode = mode

	if sh.LiveTrailHours < 0 {
		sh.LiveTrailHours = 0
	}
	if sh.LiveTrailHours > 168 {
		sh.LiveTrailHours = 168
	}
	if sh.DeviceID < 0 {
		sh.DeviceID = 0
	}
	if sh.Mode == ShareModeHistory {
		if sh.FromTst <= 0 || sh.ToTst <= 0 || sh.FromTst > sh.ToTst {
			return errors.New("과거 데이터 공유는 올바른 시작/종료 기간을 설정해야 합니다")
		}
	}
	if sh.Mode == ShareModeLiveAndHistory && sh.FromTst < 0 {
		sh.FromTst = 0
	}
	if sh.ExpiresAt < 0 {
		sh.ExpiresAt = 0
	}
	return nil
}

func scanShare(scanner interface{ Scan(...any) error }) (Share, error) {
	var sh Share
	var showPlaces, allowAdv, enabled int
	err := scanner.Scan(
		&sh.ID, &sh.Slug, &sh.Name, &sh.Mode, &sh.DeviceID,
		&sh.FromTst, &sh.ToTst, &sh.LiveTrailHours, &sh.PasswordHash,
		&showPlaces, &allowAdv, &sh.ExpiresAt, &enabled, &sh.ViewCount,
		&sh.LastViewedAt, &sh.CreatedAt, &sh.UpdatedAt,
	)
	if err != nil {
		return sh, err
	}
	sh.HasPassword = sh.PasswordHash != ""
	sh.ShowPlaces = showPlaces != 0
	sh.AllowAdvancedLayers = allowAdv != 0
	sh.Enabled = enabled != 0
	return sh, nil
}

const shareSelectCols = `
	id, slug, name, mode, device_id,
	from_tst, to_tst, live_trail_hours, password_hash,
	show_places, allow_advanced_layers, expires_at, enabled, view_count,
	last_viewed_at, created_at, updated_at
`

func (s *Store) ListShares(ctx context.Context) ([]Share, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+shareSelectCols+` FROM shares ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Share{}
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func (s *Store) GetShareByID(ctx context.Context, id int64) (*Share, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT `+shareSelectCols+` FROM shares WHERE id = ?`, id)
	sh, err := scanShare(row)
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

func (s *Store) GetShareBySlug(ctx context.Context, slug string) (*Share, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT `+shareSelectCols+` FROM shares WHERE slug = ?`, slug)
	sh, err := scanShare(row)
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

func (s *Store) CreateShare(ctx context.Context, sh *Share) error {
	if err := validateShare(sh); err != nil {
		return err
	}
	sh.Slug = strings.TrimSpace(sh.Slug)
	if sh.Slug == "" {
		for attempt := 0; attempt < 5; attempt++ {
			gen, err := GenerateShareSlug(defaultShareSlugLen)
			if err != nil {
				return err
			}
			var exists int
			_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shares WHERE slug = ?`, gen).Scan(&exists)
			if exists == 0 {
				sh.Slug = gen
				break
			}
		}
		if sh.Slug == "" {
			return errors.New("공유 URL 생성에 실패했습니다")
		}
	} else {
		if err := ValidateShareSlug(sh.Slug); err != nil {
			return err
		}
	}

	now := time.Now().Unix()
	sh.CreatedAt = now
	sh.UpdatedAt = now
	sh.HasPassword = sh.PasswordHash != ""

	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO shares(
			slug, name, mode, device_id,
			from_tst, to_tst, live_trail_hours, password_hash,
			show_places, allow_advanced_layers, expires_at, enabled, view_count,
			last_viewed_at, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)
	`,
		sh.Slug, sh.Name, sh.Mode, sh.DeviceID,
		sh.FromTst, sh.ToTst, sh.LiveTrailHours, sh.PasswordHash,
		boolToInt(sh.ShowPlaces), boolToInt(sh.AllowAdvancedLayers), sh.ExpiresAt, boolToInt(sh.Enabled),
		sh.CreatedAt, sh.UpdatedAt,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return errors.New("이미 사용 중인 공유 URL 경로입니다")
		}
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	sh.ID = id
	return nil
}

func (s *Store) UpdateShare(ctx context.Context, sh *Share) error {
	if sh.ID <= 0 {
		return errors.New("invalid share id")
	}
	if err := validateShare(sh); err != nil {
		return err
	}
	sh.Slug = strings.TrimSpace(sh.Slug)
	if err := ValidateShareSlug(sh.Slug); err != nil {
		return err
	}
	sh.UpdatedAt = time.Now().Unix()
	sh.HasPassword = sh.PasswordHash != ""

	res, err := s.DB.ExecContext(ctx, `
		UPDATE shares
		SET slug = ?, name = ?, mode = ?, device_id = ?,
		    from_tst = ?, to_tst = ?, live_trail_hours = ?, password_hash = ?,
		    show_places = ?, allow_advanced_layers = ?, expires_at = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`,
		sh.Slug, sh.Name, sh.Mode, sh.DeviceID,
		sh.FromTst, sh.ToTst, sh.LiveTrailHours, sh.PasswordHash,
		boolToInt(sh.ShowPlaces), boolToInt(sh.AllowAdvancedLayers), sh.ExpiresAt, boolToInt(sh.Enabled), sh.UpdatedAt,
		sh.ID,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return errors.New("이미 사용 중인 공유 URL 경로입니다")
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteShare(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM shares WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) TouchShareView(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE shares SET view_count = view_count + 1, last_viewed_at = ? WHERE id = ?
	`, time.Now().Unix(), id)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
