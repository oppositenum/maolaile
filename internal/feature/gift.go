package feature

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/oppositenum/maolaile/internal/runtime"
)

func GiftPiece(target string, piece, amount int) runtime.Action {
	return func(ctx context.Context, s runtime.Session) (any, error) {
		if err := requireHelpTarget(s, target); err != nil {
			return nil, err
		}
		if piece < 1 || piece > 10 || amount < 1 {
			return nil, errors.New("请提供有效拼图编号和数量")
		}
		for sent := 0; sent < amount; sent++ {
			if err := accepted(ctx, s, "giftPiece", url.Values{"id": {strconv.Itoa(piece)}, "targetUid": {target}}); err != nil {
				return nil, fmt.Errorf("已赠送 %d 片：%w", sent, err)
			}
		}
		return map[string]any{"target": target, "completed": amount}, nil
	}
}
