package store

import (
	"context"
	"strconv"
)

type Family struct {
	ID       string `json:"id"`
	PullRows string `json:"pull_rows"`
	Draw     string `json:"draw"`
}

func (s *AccountStore) Families(ctx context.Context) ([]Family, error) {
	if !validAccountID(s.owner) {
		return nil, ErrOwnership
	}
	rows, err := s.db.QueryContext(ctx, `SELECT t.familyId, IFNULL(MAX(t.pull_rows),''), IFNULL(MAX(c.conf_value),'')
 FROM tokens t LEFT JOIN config c ON c.owner_id=t.owner_id AND CONVERT(c.conf_key USING utf8mb4) COLLATE utf8mb4_unicode_ci=CONCAT('family_draw_',t.familyId) COLLATE utf8mb4_unicode_ci
 WHERE t.owner_id=? AND IFNULL(t.state,1)=1 AND t.familyId<>'' AND t.familyId<>'0' GROUP BY t.familyId ORDER BY t.familyId`, s.owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Family{}
	for rows.Next() {
		var f Family
		if err = rows.Scan(&f.ID, &f.PullRows, &f.Draw); err != nil {
			return nil, err
		}
		if n, err := strconv.Atoi(f.Draw); err == nil {
			if n < 0 {
				f.Draw = "0"
			} else {
				f.Draw = strconv.Itoa(n + 5)
			}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *AccountStore) SetFamilyDraw(ctx context.Context, family string, n int) error {
	if !validAccountID(s.owner) {
		return ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO config(owner_id,conf_key,conf_value) VALUES(?,?,?) ON DUPLICATE KEY UPDATE conf_value=VALUES(conf_value)`, s.owner, "family_draw_"+family, strconv.Itoa(n))
	return err
}
func (s *AccountStore) SetDrawStatus(ctx context.Context, id, family string, on bool) (Account, error) {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return Account{}, ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, "UPDATE tokens SET draw_status=? WHERE id=? AND familyId=? AND owner_id=?", on, id, family, s.owner)
	if err != nil {
		return Account{}, err
	}
	return s.Get(ctx, id)
}
