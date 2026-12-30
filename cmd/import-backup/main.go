// Import validated legacy rows from tools/read_backup.py. The original SQL
// is never sent to MySQL and no game connection is made.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/oppositenum/maolaile/internal/config"
	"github.com/oppositenum/maolaile/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "导入失败，未确认提交。", err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) != 2 {
		return fmt.Errorf("请指定主账号")
	}
	cfg, err := config.Load("config.json")
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.MySQLDSN)
	if err != nil {
		return err
	}
	defer db.Close()
	s := store.NewAccountStore(db).ForOwner(os.Args[1])
	if err = s.UseKey(cfg.KeyFile); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	stats, err := s.ImportLegacy(ctx, os.Stdin)
	if err == nil {
		fmt.Printf("提交完成 %+v\n", stats)
	}
	return err
}
