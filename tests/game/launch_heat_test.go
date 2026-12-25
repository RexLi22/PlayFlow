package game_test

import (
	"os"
	"playflow/internal/config"
	"playflow/internal/db"
	"playflow/internal/game"
	"testing"
)

func TestLaunchDatabaseReplay(t *testing.T) {
	if os.Getenv("PLAYFLOW_DB_TEST") != "1" {
		t.Skip("需要已完成迁移的独立测试库")
	}
	cfg, err := config.LoadConfig("../../configs/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.NewDB(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.CloseDB(database)
	// 事务内直接重放同一事件，不向真实队列投递测试消息。
	tx := database.Begin()
	defer tx.Rollback()
	g := game.Game{Username: "replay", Title: "重放验证"}
	if err := tx.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	e := game.OutboxMsg{GameID: g.ID, EventType: game.EventLaunch, Status: game.OutboxStatusPublished, HeatDelta: game.PlayHeat}
	if err := tx.Create(&e).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := game.ApplyLaunch(t.Context(), tx, nil, e.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.First(&g, g.ID).Error; err != nil {
		t.Fatal(err)
	}
	if g.PlayCount != 1 || g.Popularity != game.PlayHeat {
		t.Fatalf("重复累计启动次数或热度: %+v", g)
	}
}
