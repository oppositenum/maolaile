package feature

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/oppositenum/maolaile/internal/runtime"
)

type pieceStock struct {
	family      string
	need, spare [10]int
}

func pieceBalance(ctx context.Context, s runtime.Session) (pieceStock, error) {
	var p pieceStock
	v, e := DoneUserPiece(ctx, s)
	if e != nil {
		return p, e
	}
	data := v.(map[string]any)
	p.family = s.Account.FamilyID
	for i := 1; i <= 9; i++ {
		n := data["stock"].(map[string]int)[strconv.Itoa(i)] - data["remaining"].(int)
		p.need[i] = max(0, -n)
		p.spare[i] = max(0, n)
	}
	return p, nil
}

func pieceRead(ctx context.Context, q QueueAction, id string) (pieceStock, error) {
	v, e := q(ctx, id, "piece-stock", func(c context.Context, s runtime.Session) (any, error) { return pieceBalance(c, s) })
	if e != nil {
		return pieceStock{}, e
	}
	return v.(pieceStock), nil
}

// A transport error cannot authorize a second donation. A numeric rejection
// before donor acceptance permits the ordinary friend-gift fallback.
func pieceRequest(ctx context.Context, s runtime.Session, cmd string, args url.Values) (map[string]any, bool, error) {
	b, e := call(ctx, s, cmd, args)
	if e != nil {
		return nil, false, e
	}
	if b == nil {
		return nil, false, fmt.Errorf("%s 回执不明", cmd)
	}
	if code := reportNumber(b["error"]); code != nil && *code > 0 && *code < 10000 {
		return b, false, nil
	}
	if e = islandError(cmd, b); e != nil {
		return nil, false, e
	}
	return b, true, nil
}

func requestPiece(ctx context.Context, q QueueAction, target string, i int) (string, error) {
	v, e := q(ctx, target, "piece-request", func(c context.Context, s runtime.Session) (any, error) {
		pos := url.Values{"pos": {"1"}}
		for _, cmd := range []string{"recvFamilyDonate", "cancelFamilyDonate"} {
			if _, _, e := pieceRequest(c, s, cmd, pos); e != nil {
				return nil, e
			}
		}
		stock, e := pieceBalance(c, s)
		if e != nil {
			return nil, e
		}
		if stock.need[i] == 0 {
			return "filled", nil
		}
		pos.Set("itemId", strconv.Itoa(i+82))
		b, ok, e := pieceRequest(c, s, "requestFamilyDonate", pos)
		if e != nil || !ok {
			return "", e
		}
		id := idString(b["id"])
		if id == "" || id == "0" {
			return nil, fmt.Errorf("未确认求赠编号，停止赠送")
		}
		return id, nil
	})
	if e != nil {
		return "", e
	}
	return v.(string), nil
}

// PieceTransfer coordinates one owner-scoped recipient. Each donor rechecks
// its own ten-set reserve inside the same queued turn as the write.
func PieceTransfer(ctx context.Context, q QueueAction, target string, donors []string, limit int) (any, error) {
	if limit < 1 || limit > 90 {
		return nil, fmt.Errorf("本次补片上限应为 1 至 90")
	}
	ids, e := coopIDs(donors)
	if e != nil || len(ids) == 0 {
		return nil, fmt.Errorf("请设置拼图供料账号")
	}
	v, e := q(ctx, target, "piece-friends", func(c context.Context, s runtime.Session) (any, error) {
		return rankedPlayers(c, s, "friendsRank", "friends")
	})
	if e != nil {
		return nil, e
	}
	current, e := pieceRead(ctx, q, target)
	if e != nil {
		return nil, e
	}
	count := 0
	notes := []string{}
	for _, donor := range v.([]string) {
		if count >= limit || current.need == [10]int{} {
			break
		}
		if donor == target || !slices.Contains(ids, donor) {
			continue
		}
		stock, e := pieceRead(ctx, q, donor)
		if e != nil {
			return nil, fmt.Errorf("已核实 %d 片，供料账户 %s：%w", count, donor, e)
		}
		for i := 1; i <= 9; i++ {
			for current.need[i] > 0 && stock.spare[i] > 0 && count < limit {
				req := ""
				if current.family != "" && current.family != "0" && current.family == stock.family {
					req, e = requestPiece(ctx, q, target, i)
					if e != nil {
						return nil, e
					}
					if req == "filled" {
						current.need[i] = 0
						break
					}
				}
				before, e := pieceRead(ctx, q, target)
				if e != nil {
					return nil, e
				}
				current = before
				if before.need[i] == 0 {
					break
				}
				sent, e := q(ctx, donor, "piece-donate", func(c context.Context, s runtime.Session) (any, error) {
					latest, e := pieceBalance(c, s)
					if e != nil {
						return nil, e
					}
					if latest.spare[i] < 1 {
						return "", nil
					}
					if req != "" && latest.family == before.family {
						_, ok, e := pieceRequest(c, s, "responseFamilyDonate", url.Values{"id": {req}})
						if e != nil {
							return nil, e
						}
						if ok {
							return "公会捐赠", nil
						}
					}
					b, ok, e := pieceRequest(c, s, "giftPiece", url.Values{"id": {strconv.Itoa(i)}, "targetUid": {target}})
					if e != nil {
						return nil, e
					}
					if !ok {
						if idString(b["error"]) == "49" {
							return "", nil
						}
						return nil, islandError("好友赠送", b)
					}
					return "好友赠送", nil
				})
				if e != nil {
					return nil, fmt.Errorf("已确认 %d 片，%s 赠送异常：%w", count, donor, e)
				}
				if sent == "" {
					break
				}
				if sent == "公会捐赠" {
					_, e = q(ctx, target, "piece-receive", func(c context.Context, s runtime.Session) (any, error) {
						return nil, accepted(c, s, "recvFamilyDonate", url.Values{"pos": {"1"}})
					})
					if e != nil {
						return nil, fmt.Errorf("公会已受理，接收未确认：%w", e)
					}
				}
				current, e = pieceRead(ctx, q, target)
				if e != nil {
					return nil, e
				}
				if current.need[i] >= before.need[i] {
					return nil, fmt.Errorf("已确认 %d 片，%s 拼图 %d 未确认入库，未重复赠送", count, sent, i)
				}
				count++
				stock.spare[i]--
				notes = append(notes, fmt.Sprintf("%s %s 拼图 %d", donor, sent, i))
			}
		}
	}
	shortage := 0
	for _, n := range current.need {
		shortage += n
	}
	return map[string]any{"completed": count, "piece_shortage": shortage, "piece_notes": notes}, nil
}
