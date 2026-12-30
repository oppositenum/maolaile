package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Execute scopes observation to one real action. An animal board can arrive
// during pulling, a guild query, or a report. Persist each food ID only once.
func (d *Directory) Execute(ctx context.Context, rt *runtime.AccountRuntime, client *game.Client, name string, action runtime.Action) (any, error) {
	return rt.DoNamed(ctx, nil, name, func(ctx context.Context, s runtime.Session) (any, error) {
		g := &liveGame{client: client, account: s.Account, store: d.store, rt: rt}
		s.Game = &boardRecorder{liveGame: g, record: func(foods []any) error {
			seen := make(map[string]any)
			if g.account.AllAnimals != "" {
				if json.Unmarshal([]byte(g.account.AllAnimals), &seen) != nil || seen == nil {
					return errors.New("原动物记录格式异常，未覆盖")
				}
			}
			before := len(seen)
			for _, v := range foods {
				row, _ := v.(map[string]any)
				if row["id"] == nil || row["itemId"] == nil {
					continue
				}
				seen[fmt.Sprintf("%vitemId%v", row["id"], row["itemId"])] = row["itemId"]
			}
			if len(seen) == before {
				return nil
			}
			raw, err := json.Marshal(seen)
			if err != nil {
				return err
			}
			if err = d.store.SaveBoard(ctx, s.Account.ID, string(raw)); err != nil {
				return err
			}
			g.account.AllAnimals = string(raw)
			rt.ReplaceSession(g.account)
			return nil
		}}
		switch name {
		case "pull-animals", "auto-pull", "morning-pull", "cancel-pull":
			gate, _ := d.animalGates.LoadOrStore(s.Account.FamilyID, make(chan struct{}, 1))
			s.AnimalGate = gate.(chan struct{})
		}
		return action(ctx, s)
	})
}

type boardRecorder struct {
	*liveGame
	record func([]any) error
}

func (b *boardRecorder) Call(ctx context.Context, base, token, cmd string, args url.Values) (map[string]any, error) {
	data, err := b.liveGame.Call(ctx, base, token, cmd, args)
	if err == nil && cmd == "enterFamilyRob" {
		rob, _ := data["familyRob"].(map[string]any)
		if foods, _ := rob["foodList"].([]any); len(foods) > 0 {
			err = b.record(foods)
		}
	}
	return data, err
}
