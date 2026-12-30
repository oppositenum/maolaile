package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalidSetting = errors.New("活动设置无效")

// Restrict both reads and writes. The old config table can also contain
// private account data and values which do not belong in the UI.
var eventSettings = map[string]func(string) (string, error){
	"material_donors": idList, "piece_donors": idList, "boss_helpers": idList,
	"piece_limit": func(v string) (string, error) {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 || n > 90 {
			return "", errors.New("上限应为 1 至 90")
		}
		return strconv.Itoa(n), nil
	},
	"auto_online_pet": choices("0", "1"), "auto_mining_after_prize": choices("0", "1"), "auto_steam_help": choices("0", "1"),
	"auto_boss_priority":     choices("0", "1"),
	"auto_draw_target":       energyLimit,
	"auto_material_exchange": choices("0", "1"),
	"auto_pet_upgrade":       choices("0", "1"),
	"auto_pet_draw":          choices("0", "1"),
	"auto_pet_active":        choices("0", "1"),
	"auto_box_help":          choices("0", "1"),
	"auto_draw_events":       choices("0", "1"),
	"auto_sign_draw":         choices("0", "1"),
	"auto_saturday_boss":     choices("0", "1"),
	"auto_boss_single":       choices("0", "1"), "auto_boss_late": choices("0", "1"),

	"active_name":           choices("骰子活动", "海滩活动", "汤圆活动", "水果大亨"),
	"active_name2":          choices("小岛寻宝", "糖果树"),
	"active_end_time":       eventTime,
	"piece_end_time":        eventTime,
	"daily_beach_energy":    energyLimit,
	"daily_steam_energy":    energyLimit,
	"setPieceUse10":         choices("0", "1"),
	"auto_beach_help":       choices("0", "1"),
	"auto_sign_help":        choices("0", "1"),
	"auto_sign_shop":        choices("0", "1"),
	"auto_sign_upgrade":     choices("0", "1"),
	"active_family_id":      familyID,
	"friendGiftFamily":      familyID,
	"throw_dice_familys":    idList,
	"firewood_out_user_ids": idList,
	"beachHelpUids":         idList,
	"outbeachneedhelps":     idList,
	"beachUidList":          idList,
	"mmBoss1":               idList,
	"cowBoss1":              idList,
	"boss3":                 idList,
	"newBoss1":              idList,
	"newBoss2":              idList,
	"newBoss3":              idList,
	"friendGiftUids":        idList,
}

func choices(allowed ...string) func(string) (string, error) {
	return func(value string) (string, error) {
		if !slices.Contains(allowed, value) {
			return "", fmt.Errorf("可选值为 %s", strings.Join(allowed, "、"))
		}
		return value, nil
	}
}

func eventTime(value string) (string, error) {
	parsed, err := time.ParseInLocation(time.DateTime, value, time.Local)
	if err != nil || parsed.Format(time.DateTime) != value || parsed.Year() < 1 {
		return "", errors.New("请使用本地时间 YYYY-MM-DD HH:MM:SS")
	}
	return value, nil
}

func energyLimit(value string) (string, error) {
	n, err := strconv.ParseUint(value, 10, 31)
	if err != nil {
		return "", errors.New("能量必须是非负整数")
	}
	return strconv.FormatUint(n, 10), nil
}

func familyID(value string) (string, error) {
	if value == "0" {
		return "", nil
	} // An unset legacy selection.
	if !validSettingID(value) {
		return "", errors.New("公会 ID 必须是正整数")
	}
	return value, nil
}

func validSettingID(value string) bool {
	n, err := strconv.ParseUint(value, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == value
}

func idList(value string) (string, error) {
	if value == "0" {
		return "", nil
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, part := range strings.Split(strings.ReplaceAll(value, "，", ","), ",") {
		id := strings.TrimSpace(part)
		if !validSettingID(id) {
			return "", errors.New("请填写用逗号分隔的正整数 ID")
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return strings.Join(ids, ","), nil
}

// Legacy MySQL records are 800 characters wide. Keep the three long
// allowlists in two rows inside the same transaction, without schema changes.
func extendedList(key string) bool {
	return key == "material_donors" || key == "piece_donors" || key == "boss_helpers"
}

func normalizeSetting(key, value string) (string, error) {
	normalize, allowed := eventSettings[key]
	if !allowed {
		return "", fmt.Errorf("%w，包含未开放的配置项", ErrInvalidSetting)
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	limit := 800
	if extendedList(key) {
		limit = 1600
	}
	if utf8.RuneCountInString(value) > limit {
		return "", fmt.Errorf("%w，%s 超过 %d 个字符", ErrInvalidSetting, key, limit)
	}
	normalized, err := normalize(value)
	if err != nil {
		return "", fmt.Errorf("%w，%s %v", ErrInvalidSetting, key, err)
	}
	return normalized, nil
}

func (s *AccountStore) Settings(ctx context.Context) (map[string]string, error) {
	if !validAccountID(s.owner) {
		return nil, ErrOwnership
	}
	out := make(map[string]string, len(eventSettings))
	args := make([]any, 1, len(eventSettings)+1)
	args[0] = s.owner
	for key := range eventSettings {
		out[key] = ""
		args = append(args, key)
		if extendedList(key) {
			args = append(args, key+"_tail")
		}
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)-1), ",")
	rows, err := s.db.QueryContext(ctx, "SELECT conf_key, IFNULL(conf_value,'') FROM config WHERE owner_id=? AND BINARY conf_key IN ("+placeholders+")", args...)
	if err != nil {
		return nil, fmt.Errorf("读取活动配置失败：%w", err)
	}
	defer rows.Close()
	tails := map[string]string{}
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		if base, ok := strings.CutSuffix(key, "_tail"); ok && extendedList(base) {
			tails[base] = value
			continue
		}
		if _, allowed := eventSettings[key]; !allowed {
			continue
		}
		// Keep stale legacy values editable instead of hiding the entire form.
		if normalized, e := normalizeSetting(key, value); e == nil {
			value = normalized
		}
		out[key] = value
	}
	for key, tail := range tails {
		if out[key] != "" && tail != "" {
			out[key] += "," + tail
		}
	}
	return out, rows.Err()
}

// SetSettings is a partial update. Validate every key before opening the
// transaction and take locks in a consistent order for concurrent edits.
func (s *AccountStore) SetSettings(ctx context.Context, values map[string]string) error {
	if !validAccountID(s.owner) {
		return ErrOwnership
	}
	if len(values) == 0 {
		return fmt.Errorf("%w，未提供配置项", ErrInvalidSetting)
	}
	keys := slices.Sorted(maps.Keys(values))
	normalized := make([]string, len(keys))
	for i, key := range keys {
		value, err := normalizeSetting(key, values[key])
		if err != nil {
			return err
		}
		normalized[i] = value
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, key := range keys {
		value := normalized[i]
		if extendedList(key) {
			tail := ""
			if len(value) > 800 {
				split := strings.LastIndex(value[:801], ",")
				if split < 1 || len(value)-split-1 > 800 {
					return fmt.Errorf("%w，名单过长", ErrInvalidSetting)
				}
				value, tail = value[:split], value[split+1:]
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO config(owner_id,conf_key,conf_value) VALUES (?,?,?) ON DUPLICATE KEY UPDATE conf_value=VALUES(conf_value)`, s.owner, key+"_tail", tail); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO config (owner_id,conf_key,conf_value) VALUES (?,?,?)
 ON DUPLICATE KEY UPDATE conf_key=VALUES(conf_key),conf_value=VALUES(conf_value)`, s.owner, key, value)
		if err != nil {
			return fmt.Errorf("写入活动配置 %s 失败：%w", key, err)
		}
	}
	return tx.Commit()
}

// UpdateActivityDates locks only the pre-existing activity settings and
// never inserts defaults. Lock order matches SetSettings, so a concurrent
// edit either precedes the snapshot or takes effect after this transaction.
func (s *AccountStore) UpdateActivityDates(ctx context.Context, rotate func(map[string]string)) error {
	if !validAccountID(s.owner) {
		return ErrOwnership
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keys := [...]string{"active_end_time", "active_name", "active_name2", "piece_end_time"}
	current := make(map[string]string, len(keys))
	for _, key := range keys {
		var value string
		err = tx.QueryRowContext(ctx, "SELECT IFNULL(conf_value,'') FROM config WHERE owner_id=? AND conf_key=? FOR UPDATE", s.owner, key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if value != "" {
			current[key] = value
		}
	}
	if len(current) == 0 {
		return nil
	}
	next := maps.Clone(current)
	rotate(next)
	for _, key := range keys {
		if current[key] == "" || next[key] == "" || next[key] == current[key] {
			continue
		}
		value, err := normalizeSetting(key, next[key])
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE config SET conf_value=? WHERE owner_id=? AND conf_key=?", value, s.owner, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}
