// 只向本机隔离环境发送请求。每个并发客户端等上一个请求结束后才发下一个。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type plan struct {
	Case                    string
	Clients, Seconds, Count int
	Asset                   string
	AsOf                    int64
}

var data = bytes.Repeat([]byte("0123456789abcdef"), 4096)

type page struct {
	Games []struct{ ID int } `json:"game_list"`
	AsOf  int64              `json:"as_of"`
}

func valid(name string, b []byte) bool {
	switch name {
	case "asset":
		return bytes.Equal(b, data)
	case "detail":
		var g struct{ ID int }
		return json.Unmarshal(b, &g) == nil && g.ID == 1
	case "launch":
		var r struct {
			Game    int    `json:"game_id"`
			Entry   string `json:"entry_url"`
			Version int
		}
		return json.Unmarshal(b, &r) == nil && r.Game == 1 && r.Version == 1 && strings.Contains(r.Entry, "X-Amz-Signature=")
	default:
		var p page
		if json.Unmarshal(b, &p) != nil || len(p.Games) != 20 || (name == "hot" && p.AsOf == 0) {
			return false
		}
		for i, g := range p.Games {
			if g.ID != 10000-i {
				return false
			}
		}
		return true
	}
}

func main() {
	var p plan
	if err := json.NewDecoder(os.Stdin).Decode(&p); err != nil {
		log.Fatal(err)
	}
	if p.Clients < 1 || p.Clients > 128 || p.Seconds > 60 || p.Count > 5000 || (p.Seconds <= 0 && p.Count <= 0) {
		log.Fatal("压测参数超出范围")
	}
	const api = "http://127.0.0.1:18765"
	method, addr, body := "POST", api+"/feed/listLatest", `{"limit":20}`
	switch p.Case {
	case "latest":
	case "detail":
		addr, body = api+"/game/getDetail", `{"id":1}`
	case "hot":
		addr = api + "/feed/listByPopularity"
		// 连接池对照实验固定同一份快照，避免测量跨分钟时触发重建。
		if p.AsOf > 0 {
			body = fmt.Sprintf(`{"limit":20,"as_of":%d}`, p.AsOf)
		}
	case "launch":
		addr, body = api+"/game/play", `{"game_id":1}`
	case "asset":
		if !strings.HasPrefix(p.Asset, "http://127.0.0.1:8081/games/releases/") {
			log.Fatal("资源地址非本机")
		}
		method, addr, body = "GET", p.Asset, ""
	default:
		log.Fatal("未知场景")
	}
	tr := &http.Transport{MaxIdleConns: 256, MaxIdleConnsPerHost: 128, DisableCompression: true}
	client := http.Client{Timeout: 5 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer tr.CloseIdleConnections()
	// 每个客户端单独收集样本，计时覆盖从发请求到读完整个响应体。
	samples := make([][]float64, p.Clients)
	failures := make([]map[string]int, p.Clients)
	totals := make([]int64, p.Clients)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	var start, end time.Time
	for id := range p.Clients {
		wg.Go(func() {
			failures[id] = map[string]int{}
			<-gate
			for n := id; (p.Count > 0 && n < p.Count) || (p.Count == 0 && time.Now().Before(end)); n += p.Clients {
				req, err := http.NewRequest(method, addr, strings.NewReader(body))
				if err != nil {
					log.Fatal(err)
				}
				if method == "POST" {
					req.Header.Set("Content-Type", "application/json")
				}
				t := time.Now()
				r, err := client.Do(req)
				if err != nil {
					failures[id]["network"]++
					continue
				}
				b, err := io.ReadAll(r.Body)
				r.Body.Close()
				ms := float64(time.Since(t)) / 1e6
				switch {
				case err != nil:
					failures[id]["read"]++
				case r.StatusCode != 200:
					failures[id][fmt.Sprint(r.StatusCode)]++
				case !valid(p.Case, b):
					// 热榜回退也会返回 200，单独统计以区分榜单回退与内容异常。
					var result page
					if p.Case == "hot" && json.Unmarshal(b, &result) == nil && result.AsOf == 0 && len(result.Games) > 0 {
						failures[id]["hot_fallback"]++
					} else {
						failures[id]["payload"]++
					}
				default:
					samples[id] = append(samples[id], ms)
					totals[id] += int64(len(b))
				}
			}
		})
	}
	start = time.Now()
	end = start.Add(time.Duration(p.Seconds) * time.Second)
	close(gate)
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	var lat []float64
	errors := map[string]int{}
	var size int64
	bad := 0
	for i := range samples {
		lat = append(lat, samples[i]...)
		size += totals[i]
		for k, n := range failures[i] {
			errors[k] += n
			bad += n
		}
	}
	slices.Sort(lat)
	q := func(frac float64) float64 {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(math.Ceil(frac*float64(len(lat))))-1]
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{
		"case": p.Case, "clients": p.Clients, "elapsed": elapsed, "success": len(lat), "failed": bad,
		"errors": errors, "rps": float64(len(lat)) / elapsed, "p50": q(.50), "p95": q(.95), "p99": q(.99), "max": q(1), "bytes": size,
	})
}
