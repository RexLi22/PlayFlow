package redis

import (
	"os"
	"playflow/internal/config"
	"strconv"
	"testing"
	"time"
)

func TestLaunchReplay(t *testing.T) {
	if os.Getenv("PLAYFLOW_STORAGE_TEST") != "1" {
		t.Skip("需要独立的测试服务")
	}
	cfg, err := config.LoadConfig("../../../configs/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c := NewFromConfig(cfg.Redis)
	defer c.Close()
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Minute)
	gameID := uint(at.UnixNano())
	id := strconv.FormatUint(uint64(gameID), 10)
	bucket := c.Key("hot:game:1m:%s", at.Format("200601021504"))
	defer c.rdb.ZRem(ctx, bucket, id)
	defer c.Del(ctx, c.Key("play:applied:%d", gameID))
	for i := 0; i < 3; i++ {
		if err := c.ApplyLaunchHeat(ctx, gameID, gameID, 1, at); err != nil {
			t.Fatal(err)
		}
	}
	score, err := c.rdb.ZScore(ctx, bucket, id).Result()
	if err != nil || score != 1 {
		t.Fatalf("重放后分数=%v, err=%v", score, err)
	}
	if err := c.ApplyLaunchHeat(ctx, gameID+1, gameID, 1, at.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c.rdb.Exists(ctx, c.Key("play:applied:%d", gameID+1)).Val() != 0 {
		t.Fatal("过期事件不应重新创建已失效的榜单")
	}
}
