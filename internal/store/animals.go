package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// Keep imported runner flags dormant until the owner enables this installation.
type AnimalPlan struct {
	Periodic   bool   `json:"periodic"`
	Morning    bool   `json:"morning"`
	First      string `json:"auto_pull_1"`
	Second     string `json:"auto_pull_2"`
	Favored    string `json:"auto_pull_familyIds"`
	ResetThree string `json:"reset_three_guilds"`
	Priority   string `json:"-"`
}

func (s *AccountStore) AnimalPlan(ctx context.Context) (AnimalPlan, error) {
	var p AnimalPlan
	if !validAccountID(s.owner) {
		return p, ErrOwnership
	}
	rows, err := s.db.QueryContext(ctx, `SELECT conf_key,IFNULL(conf_value,'') FROM config WHERE owner_id=? AND conf_key IN ('animals_periodic','animals_morning','auto_pull_1','auto_pull_2','auto_pull_familyIds','reset_three_guilds','cannotdeleteusers')`, s.owner)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return p, err
		}
		switch k {
		case "animals_periodic":
			p.Periodic = v == "true"
		case "animals_morning":
			p.Morning = v == "true"
		case "auto_pull_1":
			p.First = v
		case "auto_pull_2":
			p.Second = v
		case "auto_pull_familyIds":
			p.Favored = v
		case "reset_three_guilds":
			p.ResetThree = v
		case "cannotdeleteusers":
			p.Priority = v
		}
	}
	return p, rows.Err()
}
func (s *AccountStore) SaveAnimalPlan(ctx context.Context, p AnimalPlan) error {
	if !validAccountID(s.owner) {
		return ErrOwnership
	}
	if p.ResetThree != "" {
		ids, err := idList(p.ResetThree)
		if err != nil || len(ids) > 800 {
			return errors.New("重置公会编号无效")
		}
		p.ResetThree = ids
	}
	if p.Favored != "" {
		ids, err := idList(p.Favored)
		if err != nil || len(ids) > 800 {
			return errors.New("优先公会编号无效")
		}
		p.Favored = ids
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	periodic := "0"
	if p.Periodic {
		periodic = "1"
	}
	values := [][2]string{
		{"animals_periodic", strconv.FormatBool(p.Periodic)},
		{"animals_morning", strconv.FormatBool(p.Morning)},
		{"auto_pull_1", p.First}, {"auto_pull_2", p.Second},
		{"auto_pull_familyIds", p.Favored},
		{"reset_three_guilds", p.ResetThree},
		{"pullAnimalGoStatus", periodic},
	}
	for _, kv := range values {
		if _, err = tx.ExecContext(ctx, `INSERT INTO config(owner_id,conf_key,conf_value) VALUES(?,?,?) ON DUPLICATE KEY UPDATE conf_value=VALUES(conf_value)`, s.owner, kv[0], strings.TrimSpace(kv[1])); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *AccountStore) SaveFamilyCount(ctx context.Context, family, value string) error {
	if !validAccountID(s.owner) || !validSettingID(family) {
		return ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO config(owner_id,conf_key,conf_value) VALUES(?,?,?) ON DUPLICATE KEY UPDATE conf_value=VALUES(conf_value)`, s.owner, "family_draw_"+family, value)
	return err
}
