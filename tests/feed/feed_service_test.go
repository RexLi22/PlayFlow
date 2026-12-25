package feed

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"playflow/internal/config"
	"playflow/internal/db"
	"playflow/internal/game"
	"playflow/internal/middleware/redis"
)

func TestPopularityEntityCache(t *testing.T) {
	if os.Getenv("PLAYFLOW_STORAGE_TEST") != "1" || os.Getenv("PLAYFLOW_DB_TEST") != "1" {
		t.Skip("需要独立的 Redis 和已迁移的 MySQL 测试库")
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
	tx := database.Begin()
	defer tx.Rollback()
	cache := redis.NewFromConfig(cfg.Redis)
	defer cache.Close()
	ctx := t.Context()
	fs := NewFeedService(NewFeedRepo(tx), nil, cache)

	// 仅中间一条在数据库里，另外两条分别只存在于本地缓存和 Redis。
	middle := game.Game{Title: "回源", Username: "test"}
	if err := tx.Create(&middle).Error; err != nil {
		t.Fatal(err)
	}
	first := game.Game{ID: uint(time.Now().UnixNano()), Title: "本地"}
	last := game.Game{ID: first.ID + 1, Title: "共享", Popularity: 17, CreateTime: time.Unix(12345, 0)}
	fs.localCache.Set(entityLocalKey(first.ID), first, time.Minute)
	data, err := json.Marshal(last)
	if err != nil {
		t.Fatal(err)
	}
	lastKey := cache.Key("game:entity:%d", last.ID)
	defer cache.Del(ctx, lastKey)
	defer cache.Del(ctx, cache.Key("game:entity:%d", middle.ID))
	if err := cache.SetBytes(ctx, lastKey, data, time.Minute); err != nil {
		t.Fatal(err)
	}
	// 使用远离当前热榜的快照，按分数排序的结果与 ID 顺序不同。
	at := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	key := cache.Key("hot:game:merge:1m:%s", at.Format("200601021504"))
	defer cache.Del(ctx, key)
	for i, id := range []uint{first.ID, middle.ID, last.ID} {
		if err := cache.ZAdd(ctx, key, float64(3-i), strconv.FormatUint(uint64(id), 10)); err != nil {
			t.Fatal(err)
		}
	}
	page, err := fs.ListByPopularity(ctx, 3, at.Unix(), 0, 0, 0, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	items := page.GameList
	if len(items) != 3 || items[0].Title != first.Title || items[1].Title != middle.Title || items[2].Title != last.Title {
		t.Fatalf("热榜混合命中后的顺序或详情错误: %+v", items)
	}
	if page.AsOf != at.Unix() || page.NextOffset != 3 || !page.HasMore ||
		page.NextLatestIDBefore == nil || *page.NextLatestIDBefore != last.ID ||
		page.NextLatestPopularity == nil || *page.NextLatestPopularity != last.Popularity ||
		page.NextLatestBefore == nil || !page.NextLatestBefore.Equal(last.CreateTime) {
		t.Fatalf("热榜游标错误: %+v", page)
	}
	// 删除事务中的记录并换一个服务实例，验证回源结果已写入共享缓存。
	if err := tx.Delete(&middle).Error; err != nil {
		t.Fatal(err)
	}
	other := NewFeedService(NewFeedRepo(tx), nil, cache)
	next, err := other.ListByPopularity(ctx, 3, page.AsOf, 1, 0, 0, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.GameList) != 2 || next.GameList[0].ID != middle.ID || next.GameList[1].ID != last.ID || next.NextOffset != 3 || next.HasMore {
		t.Fatalf("共享缓存回填或分页错误: %+v", next)
	}
}

func TestGameFeedResponses(t *testing.T) {
	item := &game.Game{ID: 42, AuthorID: 7, LegacyURL: "/static/games/7/demo.zip", CreateTime: time.UnixMilli(1234567)}
	games := []*game.Game{item}
	liked := map[uint]bool{item.ID: true}
	latest := buildListLatestResponse(games, true, liked)
	if latest.NextID != item.ID || latest.NextTime != item.CreateTime.UnixMilli() || !latest.HasMore {
		t.Fatalf("unexpected latest cursor: %+v", latest)
	}
	items := buildFeedItemsWithSeconds(games, liked)
	for name, response := range map[string]any{
		"latest":     latest,
		"following":  ListByFollowingResponse{GameList: items},
		"likes":      ListLikesCountResponse{GameList: items},
		"popularity": ListByPopularityResponse{GameList: items},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Games []struct {
					ID    uint   `json:"id"`
					URL   string `json:"game_url"`
					Liked bool   `json:"is_liked"`
				} `json:"game_list"`
			}
			if err := json.Unmarshal(data, &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Games) != 1 || body.Games[0].ID != item.ID || body.Games[0].URL != "" || !body.Games[0].Liked {
				t.Fatalf("unexpected game list: %s", data)
			}
		})
	}
}
