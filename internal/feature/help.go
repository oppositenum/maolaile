package feature

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"strconv"
	"time"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func requireHelpTarget(session runtime.Session, target string) error {
	if err := requireZone(session); err != nil {
		return err
	}
	id, err := strconv.ParseUint(target, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != target || target == session.Account.ID {
		return fmt.Errorf("请指定其他玩家的有效数字 UID")
	}
	return nil
}

// HelpFriendBeach uses the selected account's shovels on one explicit target.
func HelpFriendBeach(ctx context.Context, session runtime.Session, target string) (any, error) {
	if err := requireHelpTarget(session, target); err != nil {
		return nil, err
	}
	for used := 0; used < 5; used++ {
		if used > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		if err := accepted(ctx, session, "useShovel", url.Values{"targetUid": {target}}); err != nil {
			return nil, fmt.Errorf("已使用 %d 把铲子，助力中止：%w", used, err)
		}
	}
	return map[string]any{"target": target, "used": 5}, nil
}

// BeachHelp sends one wave (42) or shovel (43) assist.
func BeachHelp(ctx context.Context, session runtime.Session, target string, shareType int) (any, error) {
	if err := requireHelpTarget(session, target); err != nil {
		return nil, err
	}
	if shareType == 0 {
		shareType = 43
	}
	if shareType != 42 && shareType != 43 {
		return nil, fmt.Errorf("助力类型必须是 42 或 43")
	}
	if err := accepted(ctx, session, "beachHelp", url.Values{"fuid": {target}, "shareType": {strconv.Itoa(shareType)}}); err != nil {
		return nil, err
	}
	return map[string]any{"target": target, "share_type": shareType, "helped": true}, nil
}

// HitCandy only visits the requested tree. A miss does not count towards amount.
func HitCandy(ctx context.Context, session runtime.Session, target string, quality, amount int) (any, error) {
	if err := requireHelpTarget(session, target); err != nil {
		return nil, err
	}
	if quality < 0 || quality > 3 || amount < 1 {
		return nil, fmt.Errorf("糖果树品质应为 0 至 3，数量应为正整数")
	}
	if quality != 0 {
		// Only the friend summary carries the legacy quality field.
		body, err := call(ctx, session, "getFriendsCandyTreeInfo", nil)
		if err != nil {
			return nil, err
		}
		list, ok := body["arr"].([]any)
		if !ok {
			return nil, fmt.Errorf("未获取好友糖果树品质")
		}
		matched := false
		for _, entry := range list {
			friend, _ := entry.(map[string]any)
			if idString(friend["uid"]) == target {
				matched = numberOf(friend["quality"]) == float64(quality)
				break
			}
		}
		if !matched {
			return map[string]any{"target": target, "hits": 0, "tries": 0, "reason": "好友列表中没有符合品质的目标糖果树"}, nil
		}
	}
	return hitCandyPositions(ctx, session, target, amount, 0)
}

// A self tree may have just one open box. Friend trees retain their
// minimum of six. Only count item IDs 17 through 22 on either tree.
func hitCandyPositions(ctx context.Context, session runtime.Session, target string, amount, attemptLimit int) (any, error) {
	body, err := islandCall(ctx, session, "getCandyTreeInfo", url.Values{"opUid": {target}})
	if err != nil {
		return nil, err
	}
	tree, _ := body["candyTree"].(map[string]any)
	boxes, ok := tree["candyBoxes"].([]any)
	if !ok {
		return nil, fmt.Errorf("未获取目标糖果树")
	}
	var positions []int
	seen := map[int]bool{}
	for _, entry := range boxes {
		box, _ := entry.(map[string]any)
		hit, ok := box["hitUid"].(float64)
		if !ok || hit != 0 {
			continue
		}
		n, ok := box["pos"].(float64)
		if !ok || n < 0 || float64(int(n)) != n {
			return nil, fmt.Errorf("糖果位置无效")
		}
		pos := int(n)
		if !seen[pos] {
			positions = append(positions, pos)
			seen[pos] = true
		}
	}
	if target != session.Account.ID && len(positions) < 6 {
		return map[string]any{"target": target, "hits": 0, "tries": 0, "reason": "剩余糖果位置不足 6 个"}, nil
	}
	rand.Shuffle(len(positions), func(i, j int) { positions[i], positions[j] = positions[j], positions[i] })
	if attemptLimit > 0 && len(positions) > attemptLimit {
		positions = positions[:attemptLimit]
	}
	hits, tries := 0, 0
	items := map[string]int{}
	for _, pos := range positions {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		reply, err := islandCall(ctx, session, "hitCandyTree", url.Values{"opUid": {target}, "pos": {strconv.Itoa(pos)}})
		if err != nil {
			return nil, err
		}
		got, ok := reply["getItem"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("已命中 %d 次，未收到下一次摘糖回执，已停止", hits)
		}
		tries++
		for id := 22; id >= 17; id-- {
			key := strconv.Itoa(id)
			if n := reportNumber(got[key]); n != nil && *n > 0 {
				items[key]++
				hits++
				break
			}
		}
		if hits >= amount {
			break
		}
	}
	return map[string]any{"target": target, "hits": hits, "tries": tries, "items": items}, nil
}
