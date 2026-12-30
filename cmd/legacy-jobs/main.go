// Inspect the imported schedule settings. No game client is created.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	_ "github.com/go-sql-driver/mysql"
	"github.com/oppositenum/maolaile/internal/config"
	"github.com/oppositenum/maolaile/internal/store"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}

type member struct {
	id, family string
	draw       bool
	shots      int
}

func main() {
	owner := flag.String("owner", "", "existing owner ID")
	apply := flag.Bool("apply", false, "save while server is stopped")
	focus := flag.String("focus", "", "legacy focus guild")
	exclude := flag.String("exclude-material", "", "legacy material donor exclusions")
	flag.Parse()
	if _, e := strconv.ParseUint(*focus, 10, 32); e != nil || *focus == "0" {
		log.Fatal("specify focus guild")
	}
	n, e := strconv.ParseUint(*owner, 10, 32)
	if e != nil || n == 0 || strconv.FormatUint(n, 10) != *owner {
		log.Fatal("invalid owner")
	}
	cfg, e := config.Load("config.json")
	check(e)
	db, e := store.Open(cfg.MySQLDSN)
	check(e)
	defer db.Close()
	ctx := context.Background()
	repo := store.NewAccountStore(db).ForOwner(*owner)
	check(repo.CheckOwner(ctx, *owner))
	rows, e := db.QueryContext(ctx, "SELECT id,IFNULL(familyId,''),IFNULL(draw_status,0),IFNULL(hit_boss_nums,5) FROM tokens WHERE owner_id=? AND IFNULL(state,1)=1 ORDER BY id", *owner)
	check(e)
	var members []member
	for rows.Next() {
		var m member
		check(rows.Scan(&m.id, &m.family, &m.draw, &m.shots))
		members = append(members, m)
	}
	check(rows.Err())
	rows.Close()
	settings, e := repo.Settings(ctx)
	check(e)
	rows, e = db.QueryContext(ctx, "SELECT conf_key,conf_value FROM config WHERE owner_id=? AND (conf_key LIKE 'family_draw_%' OR conf_key IN ('cannotdeleteusers','exchangeRiceCakeStatus','animalUids','maxDraw','steamBoxStatus','drawStatus','beachStatus','ProcDailyTask','SaturdayAttackMyBossStatus','AttackTaskStatus','PlayLuckyWheelGo','AttackBossGo','checkTokenStatus','pullAnimalGoStatus','reset_three_guilds','animals_morning','animals_periodic','checkPiece','getMiningScoreRewardAfter12'))", *owner)
	check(e)
	for rows.Next() {
		var k, v string
		check(rows.Scan(&k, &v))
		settings[k] = v
	}
	check(rows.Err())
	rows.Close()
	path := filepath.Join(cfg.RunDir, "owners", *owner, "jobs.json")
	raw, e := os.ReadFile(path)
	check(e)
	jobs := map[string]map[string]bool{}
	check(json.Unmarshal(raw, &jobs))
	if len(members) == 0 || settings["maxDraw"] == "" {
		log.Fatal("no legacy settings")
	}
	ids, donors := []string{}, []string{}
	excluded := strings.Split(*exclude, ",")
	counts := map[string]int{}
	draws := map[string]int{}
	focusCount := 0
	for _, m := range members {
		ids = append(ids, m.id)
		if !slices.Contains(excluded, m.id) {
			donors = append(donors, m.id)
		}
		flags := jobs[m.id]
		if flags == nil {
			flags = map[string]bool{}
			jobs[m.id] = flags
		}
		set := func(key string, on bool) {
			if on {
				flags[key] = true
			} else {
				delete(flags, key)
			}
		}
		for _, key := range []string{"auto-sign", "animal-baseline", "auto-exchange-daily", "auto-exchange-last", "auto-shovels", "reset-rows"} {
			set(key, true)
		}
		set("auto-online", settings["checkTokenStatus"] != "0")
		set("reward-sweep", flags["auto-online"])
		set("auto-pull", settings["pullAnimalGoStatus"] != "0" && settings["animals_periodic"] != "true")
		set("morning-pull", settings["animals_morning"] != "true")
		set("auto-draw", settings["drawStatus"] != "0" && m.draw && settings["family_draw_"+m.family] != "-1")
		if flags["auto-draw"] {
			draws[m.family]++
		}
		set("auto-beach", settings["beachStatus"] != "0")
		set("auto-steam", settings["steamBoxStatus"] != "0")
		set("auto-dragon", m.shots < 6 || slices.Contains(strings.Split(settings["cannotdeleteusers"], ","), m.id))
		set("auto-boss-prize", true)
		set("auto-pieces", true)
		set("auto-wheel", settings["PlayLuckyWheelGo"] == "1")
		set("full-daily", settings["ProcDailyTask"] == "1")
		set("morning-exchange", settings["exchangeRiceCakeStatus"] == "1")
		set("monday-mining", true)
		if m.family == *focus {
			focusCount++
			set("guild-daily", true)
		}
		for k, on := range flags {
			if on {
				counts[k]++
			}
		}
	}
	if focusCount == 0 {
		log.Fatal("focus guild has no accounts")
	}
	boolstr := func(ok bool) string {
		if ok {
			return "1"
		}
		return "0"
	}
	changes := map[string]string{
		"auto_sign_help": "1", "auto_beach_help": "1", "auto_sign_shop": "1", "auto_sign_upgrade": "1",
		"auto_steam_help": "1", "auto_boss_priority": "1", "auto_boss_single": "1",
		"auto_draw_target": settings["maxDraw"], "auto_draw_events": "1", "auto_box_help": "1", "auto_pet_draw": "1", "auto_pet_upgrade": "1", "auto_pet_active": "1",
		"auto_sign_draw": boolstr(settings["AttackTaskStatus"] == "1"), "auto_saturday_boss": boolstr(settings["SaturdayAttackMyBossStatus"] == "1"),
		"auto_boss_late": boolstr(settings["AttackBossGo"] != ""), "active_family_id": *focus,
		"piece_limit": "90", "piece_donors": strings.Join(ids, ","), "material_donors": strings.Join(donors, ","), "boss_helpers": strings.Join(ids, ","),
		"auto_material_exchange": "1", "auto_online_pet": "1", "auto_mining_after_prize": boolstr(settings["getMiningScoreRewardAfter12"] == "1"),
	}
	prior := map[string]string{}
	for key := range changes {
		old, ok := settings[key]
		if !ok {
			log.Fatal("unsupported setting ", key)
		}
		prior[key] = old
	}
	folder := filepath.Dir(path)
	dailyPath := filepath.Join(folder, "guild-daily.json")
	daily, e := os.ReadFile(dailyPath)
	fresh := os.IsNotExist(e)
	if !fresh {
		check(e)
	}
	if !fresh {
		var curr struct {
			Plan struct {
				Types     []string
				Threshold int
				Spins     int
			}
		}
		check(json.Unmarshal(daily, &curr))
		if curr.Plan.Spins != 0 || curr.Plan.Threshold != 0 || !slices.Equal(curr.Plan.Types, []string{"2"}) {
			log.Fatal("existing guild plan differs; refusing to overwrite")
		}
	}
	fmt.Println("accounts", len(members), "job counts", counts, "draw by guild", draws, "donors", len(donors), "settings", len(changes), "settings already match", maps.Equal(prior, changes))
	if !*apply {
		return
	}
	if conn, err := net.DialTimeout("tcp", cfg.Listen, time.Second); err == nil {
		conn.Close()
		log.Fatal("stop console before applying")
	}
	backup := filepath.Join(folder, "history", time.Now().Format("20060102-150405"))
	check(os.MkdirAll(backup, 0700))
	write := func(name string, b []byte) { check(os.WriteFile(filepath.Join(backup, name), b, 0600)) }
	write("jobs.json", raw)
	prev, e := json.MarshalIndent(prior, "", "  ")
	check(e)
	write("settings.json", prev)
	if !fresh {
		write("guild-daily.json", daily)
	}
	newJobs, e := json.MarshalIndent(jobs, "", "  ")
	check(e)
	check(os.WriteFile(path+".plan", newJobs, 0600))
	if fresh {
		check(os.WriteFile(dailyPath+".plan", []byte(`{"plan":{"threshold":0,"spins":0,"types":["2"]},"done":{}}`), 0600))
	}
	check(repo.SetSettings(ctx, changes))
	live, e := repo.Settings(ctx)
	check(e)
	for k, v := range changes {
		if live[k] != v {
			check(repo.SetSettings(ctx, prior))
			log.Fatal("failed readback ", k)
		}
	}
	if fresh {
		check(os.Rename(dailyPath+".plan", dailyPath))
	}
	check(os.Rename(path+".plan", path))
	fmt.Println("backup", backup)
}
