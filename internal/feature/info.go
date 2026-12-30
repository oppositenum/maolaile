package feature

import (
	"context"

	"github.com/oppositenum/maolaile/internal/runtime"
)

// AccountInfo is the first action. It reads the account runtime only and does not call the game server.
func AccountInfo(ctx context.Context, session runtime.Session) (any, error) {
	return map[string]any{
		"id":          session.Account.ID,
		"name":        session.Account.Name,
		"server_url":  session.Account.ServerURL,
		"family_id":   session.Account.FamilyID,
		"pull_rows":   session.Account.PullRows,
		"has_proxy":   session.Account.ProxyAddr != "",
		"draw_status": session.Account.DrawStatus,
		"follow_uids": session.Account.FollowUIDs,
		"has_token":   session.Account.Token != "",
		"has_zone":    session.Account.ZoneToken != "",
	}, nil
}
