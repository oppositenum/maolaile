package account

import (
	"context"
	"os"
	"testing"

	"github.com/oppositenum/maolaile/internal/feature"
	"github.com/oppositenum/maolaile/internal/game"
	"github.com/oppositenum/maolaile/internal/runtime"
)

// Use only during maintenance with a selected real account. The two writes
// require independent opt-ins. Never trigger chat, purchase, mail or draws.
func TestLiveDailyProgress(t *testing.T) {
	if os.Getenv("MAOLAILE_LIVE_DAILY") != "1" {
		t.Skip("explicit task query required")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		progress := func() feature.DailyReceipt {
			v, err := dir.Execute(ctx, rt, client, "daily-progress", feature.DailyProgress)
			if issue := runtime.OutcomeError(v, err); issue != nil {
				t.Fatal(issue)
			}
			r := v.(feature.DailyReceipt)
			t.Log("previously claimed", r.Already, "pending", len(r.Pending), "available", len(r.Available))
			return r
		}
		before := progress()
		if os.Getenv("MAOLAILE_DAILY_CLAIM") == "1" {
			if len(before.Available) > 1 {
				t.Fatal("too many available daily tasks for a small check")
			}
			v, err := dir.Execute(ctx, rt, client, "claim-daily-tasks", feature.ClaimDailyTasks)
			if issue := runtime.OutcomeError(v, err); issue != nil {
				t.Fatal(issue)
			}
			receipt := v.(feature.DailyReceipt)
			t.Log("daily awards", receipt.Claimed, "pending", len(receipt.Pending), "gift replies", receipt.Gifts)
			after := progress()
			if after.Already != before.Already+receipt.Claimed {
				t.Fatal("award count not verified")
			}
		}
		if os.Getenv("MAOLAILE_SIGN_REWARDS") == "1" {
			v, err := dir.Execute(ctx, rt, client, "sign-rewards", feature.SignRewards)
			if v != nil {
				r := v.(feature.SignReceipt)
				t.Log("tier requests", r.Steps, "previously claimed", r.PriorPrizes, "confirmed tiers", r.Prizes, "other replies", r.Notes, "issues", r.Issues)
				if r.Steps+len(r.PriorPrizes) != 3 {
					t.Fatal("incomplete tier check")
				}
				if os.Getenv("MAOLAILE_EXPECT_CLAIMED") == "1" && (r.Steps != 0 || len(r.PriorPrizes) != 3 || len(r.Prizes) != 0) {
					t.Fatal("expected all three tiers previously claimed and no reward writes")
				}
			}
			if issue := runtime.OutcomeError(v, err); issue != nil {
				t.Fatal(issue)
			}
		}
	})
}

// Opt in to one real account during maintenance. No inventory is fabricated.
// Exercise read paths first. Never batch, claim mail, build or give items.
func TestLiveDailyFlow(t *testing.T) {
	if os.Getenv("MAOLAILE_LIVE_FLOW") != "1" {
		t.Skip("requires one real account")
	}
	withLiveMember(t, func(ctx context.Context, dir *Directory, rt *runtime.AccountRuntime, client *game.Client) {
		run := func(name string, action runtime.Action) any {
			v, err := dir.Execute(ctx, rt, client, name, action)
			if issue := runtime.OutcomeError(v, err); issue != nil {
				t.Fatalf("%s: %v", name, issue)
			}
			t.Log(name, "ok")
			return v
		}
		run("check-online", feature.CheckOnline)
		before := run("daily-progress", feature.DailyProgress).(feature.DailyReceipt)
		guild := run("family-day-task", feature.FamilyDayTask).(feature.TaskReport)
		t.Log("待完成", before.Pending, "可领", before.Available, "公会待领", guild.Available)
		if os.Getenv("MAOLAILE_LIVE_SWEEP") == "1" {
			if len(before.Available)+len(guild.Available) > 0 {
				t.Fatal("仍有待领任务，不进行重复测试")
			}
			result := run("reward-sweep", feature.RewardSweep).(feature.SignReceipt)
			t.Log("签到此前已领", result.PriorPrizes, "签到新领", result.Prizes, "个人", result.Claimed, "公会", result.GuildClaimed, "礼盒", result.Gifts)
			if len(result.Gifts) != 0 {
				t.Error("意外操作礼盒")
			}
			return
		}
		if os.Getenv("MAOLAILE_LIVE_FLOW_WRITE") == "1" {
			if len(before.Available)+len(guild.Available) > 1 {
				t.Fatal("待领取过多，停止")
			}
			result := run("run-daily", feature.DailyOptions{DrawLimit: 1}.Run).(feature.DailyRunReceipt)
			t.Log("转盘", result.Drawn, "攻击", result.Attacks, "偷取", result.Steals, "日常", result.Claimed, "公会", result.GuildClaimed, "明细", result.Notes)
			after := run("daily-progress", feature.DailyProgress).(feature.DailyReceipt)
			t.Log("复查", after.Pending, after.Available)
			if result.Drawn > 1 || after.Already != before.Already+result.Claimed {
				t.Fatal("请核对回执")
			}
			return
		}
		for _, q := range []struct {
			name   string
			action runtime.Action
		}{
			{"guild-status", feature.LoadGuildStatus}, {"event-status", feature.EventStatus}, {"beach-status", feature.BeachStatus}, {"mining-status", feature.MiningStatus}, {"boss-status", feature.BossStatus},
		} {
			v, err := dir.Execute(ctx, rt, client, q.name, q.action)
			if issue := runtime.OutcomeError(v, err); issue != nil {
				t.Error(q.name, issue)
				continue
			}
			result, _ := v.(map[string]any)
			t.Log(q.name, "ok", "缺失", result["unavailable"], "说明", result["reason"])
		}
	})
}
