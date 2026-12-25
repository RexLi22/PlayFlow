package feed

import (
	"encoding/json"
	"testing"
	"time"

	"playflow/internal/game"
)

func TestGameFeedResponses(t *testing.T) {
	item := &game.Game{ID: 42, AuthorID: 7, GameURL: "/static/games/7/demo.zip", CreateTime: time.UnixMilli(1234567)}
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
			if len(body.Games) != 1 || body.Games[0].ID != item.ID || body.Games[0].URL != item.GameURL || !body.Games[0].Liked {
				t.Fatalf("unexpected game list: %s", data)
			}
		})
	}
}
