package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type ImportStats struct{ Added, Merged, Settings, Bosses int }
type legacyRow map[string]*string

func (r legacyRow) value(key string) string {
	if r[key] == nil {
		return ""
	}
	return *r[key]
}

const tokenCols = "id,name,token,serverURL,zoneToken,pull_rows,init_animals,all_animals,password,beach_runner,add_firewood_types,hit_boss_nums,update_time,create_time,state,follow_uids,familyId,draw_status,attack_sub_id,is_show,proxy_addr"
const bossCols = "id,boss_id,hp,state,create_time,update_time"
const configCols = "id,conf_name,conf_key,conf_value"

func insertLegacy(ctx context.Context, tx *sql.Tx, owner, table, cols string, row legacyRow) error {
	fields := strings.Split(cols, ",")
	args := []any{owner}
	for _, field := range fields {
		v, ok := row[field]
		if !ok {
			return errors.New("备份字段缺失")
		}
		args = append(args, v)
	}
	// Table and column names are fixed constants, never taken from the dump.
	_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (owner_id,"+cols+") VALUES (?"+strings.Repeat(",?", len(fields))+")", args...)
	if err != nil {
		return fmt.Errorf("%s 写入失败，请检查主键及字段长度", table)
	}
	return nil
}

func (s *AccountStore) ImportLegacy(ctx context.Context, src io.Reader) (ImportStats, error) {
	var stats ImportStats
	if !validAccountID(s.owner) || s.aead == nil {
		return stats, ErrOwnership
	}
	var data struct {
		Tokens []legacyRow `json:"tokens"`
		Config []legacyRow `json:"config"`
		Boss   []legacyRow `json:"boss_list"`
	}
	dec := json.NewDecoder(src)
	dec.DisallowUnknownFields()
	if dec.Decode(&data) != nil || dec.Decode(new(any)) != io.EOF || len(data.Tokens) == 0 {
		return stats, errors.New("备份格式错误")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return stats, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET time_zone='+00:00'"); err != nil {
		return stats, err
	}
	var owner string
	if err = tx.QueryRowContext(ctx, "SELECT id FROM tokens WHERE id=? AND owner_id=id AND IFNULL(state,1)=1 FOR UPDATE", s.owner).Scan(&owner); err != nil {
		return stats, ErrOwnership
	}
	for _, r := range data.Tokens {
		id := r.value("id")
		if !validAccountID(id) || len(r) != len(strings.Split(tokenCols, ",")) || strings.TrimRight(r.value("serverURL"), "/") != "https://s147.11h5.com" {
			return stats, errors.New("账号结构或区服不符")
		}
		var current string
		err = tx.QueryRowContext(ctx, "SELECT owner_id FROM tokens WHERE id=? FOR UPDATE", id).Scan(&current)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			for _, key := range []string{"token", "zoneToken", "password"} {
				if v := r[key]; v != nil {
					if strings.HasPrefix(*v, sealedPrefix) {
						return stats, errors.New("不接受已加密的旧库")
					}
					sealed := s.seal(id, key, *v)
					r[key] = &sealed
				}
			}
			if err = insertLegacy(ctx, tx, owner, "tokens", tokenCols, r); err != nil {
				return stats, err
			}
			stats.Added++
		case err != nil:
			return stats, err
		case current != owner:
			return stats, ErrOwnership
		default:
			// Keep live identity, sessions, state, and any newer nonempty observations.
			_, err = tx.ExecContext(ctx, `UPDATE tokens SET pull_rows=IF(pull_rows='1,2,3,4,5,6',?,pull_rows),
 init_animals=COALESCE(NULLIF(init_animals,''),?),all_animals=COALESCE(NULLIF(all_animals,''),?),
 hit_boss_nums=IF(hit_boss_nums=5,?,hit_boss_nums),follow_uids=COALESCE(follow_uids,?),
 draw_status=COALESCE(draw_status,?),attack_sub_id=COALESCE(attack_sub_id,?),
 update_time=update_time WHERE id=? AND owner_id=?`, r["pull_rows"], r["init_animals"], r["all_animals"], r["hit_boss_nums"], r["follow_uids"], r["draw_status"], r["attack_sub_id"], id, owner)
			if err != nil {
				return stats, errors.New("合并账号失败")
			}
			stats.Merged++
		}
		var stored string
		if err = tx.QueryRowContext(ctx, "SELECT owner_id FROM tokens WHERE id=?", id).Scan(&stored); err != nil || stored != owner {
			return stats, ErrOwnership
		}
		if r.value("state") == "1" {
			if _, err = s.scanAccount(tx.QueryRowContext(ctx, accountSelect+" WHERE id=? AND owner_id=?", id, owner)); err != nil {
				return stats, errors.New("账号加密回读失败")
			}
		}
	}
	for _, row := range data.Config {
		key := row.value("conf_key")
		if key == "openid" || key == "wechatLoginQrcode" {
			v := s.seal(owner, "config/"+key, row.value("conf_value"))
			row["conf_value"] = &v
		}
		if err = insertLegacy(ctx, tx, owner, "config", "conf_name,conf_key,conf_value", row); err != nil {
			return stats, err
		}
		stats.Settings++
	}
	for _, row := range data.Boss {
		if err = insertLegacy(ctx, tx, owner, "boss_list", bossCols, row); err != nil {
			return stats, err
		}
		stats.Bosses++
	}
	return stats, tx.Commit()
}
