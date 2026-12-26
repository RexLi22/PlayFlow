# PlayFlow 压测复现

[热榜实体缓存对照与混合压测](../../docs/hot-feed-cache.md) · [单接口原始记录](results/hot-cache.jsonl) · [混合流量原始记录](results/hot-cache-mixed.json)

复现旧的连接池实验请使用 `e77392f`。当前版本的热榜已复用实体缓存，同一请求的 MySQL 查询量会显著不同。

[实测报告](../../docs/load-test.md) · [单接口采样](results/requests.jsonl) · [混合场景采样](results/mixed.json)

## 环境

先按[项目说明](../../README.md)在仓库根目录配置 `.env`。Compose 解析配置时需要 `JWT_SECRET`，压测脚本启动的 API 会单独生成临时密钥。请为压测使用示例文件中的本机 MinIO 配置。

从仓库根目录运行。以下命令适用于 Windows PowerShell、Go 1.27、Docker Compose 和 Python 3.12。脚本使用独立 Compose 项目 `pf-bench-18765` 与默认开发配置，只连接本机。请使用空的临时数据卷，确保 3307、6380、5673、15673、19000、8081、18765 端口空闲。不要将脚本指向业务数据。压测会产生大量短连接，建议使用空闲机器，避开其他开发任务。

```powershell
python -m pip install requests psutil pymysql redis
docker compose -p pf-bench-18765 up -d --wait --wait-timeout 120 minio game-assets mysql redis rabbitmq
New-Item -ItemType Directory -Force backend/.run | Out-Null
go -C backend build -o .run/ ./cmd/...
go build -o backend/.run/load.exe tests/load/bench.go
python -u tests/load/run.py
```

脚本在临时目录启动 API 和 Worker，用新生成的 JWT 密钥和测试账号准备一份可启动的游戏包，以及 9,999 条仅供查询的游戏数据。数据集里的游戏 ID 从 1 开始。API 和 Worker 在脚本退出时关闭。一次只运行一个场景脚本，复测可复用同一套测试卷。

## 分开运行

默认顺序为最新 Feed、详情、热榜、素材、启动、缓存复测及禁用 Redis 的对照组。若启动记录在 75 秒内仍未追平，脚本写入本档结果后停止，避免把后续数据混在一起。连续高压时先检查本机连接状态，等待连接回落后再单独运行后续场景。

```powershell
# 只读查看本机连接状态
netsh interface ipv4 show dynamicport tcp
Get-NetTCPConnection -RemotePort 3307 | Group-Object State
# 复测素材与启动，并完成缓存开关对照
python -u tests/load/run.py --recheck
# 60 秒混合流量
python -u tests/load/run.py --mixed
# 最后单独复测热榜，避免挤占其他场景的本地端口
python -u tests/load/run.py --hot
```

每档单接口记录追加到 `backend/.run/results.jsonl`。混合负载写入 `backend/.run/mixed.json`，重复运行会替换上次混合结果。该目录已被 Git 忽略。需要做跨版本对比时，先按运行日期分别保存输出。API 和 Worker 日志也在该目录，压测客户端不记录令牌或签名 URL。

## 数据字段

- `success` 仅包含状态码 200 且内容通过校验的请求。`errors` 区分 HTTP 状态码、网络异常、读失败和响应内容不符。热榜回退到 MySQL 时返回非空列表且 `as_of=0`，仍算校验失败。采用 C 组后，压测客户端将这类响应从 `payload` 中拆出，单列为 `hot_fallback`。
- `elapsed` 单位为秒，`rps` 是成功数除以实测时间。延迟单位为毫秒，分位数取成功样本排序后第 ⌈n×p⌉ 个。客户端在下一次请求前校验响应，校验耗时计入吞吐量分母。
- `selects`、`redis_ops` 和 `mysql_connections` 分别来自 MySQL 的 Com_select、Redis 的 total_commands_processed 和 MySQL 的 Connections 计数差。包含轮询、采集等背景流量。首轮未采集建连次数。`api_cpu_seconds` 是 API 进程的用户态与内核态 CPU 时间之和。
- 启动的 `immediate` 和 `final` 依次表示启动计数增量、Outbox 启动事件增量、已应用事件增量。`drain` 是 HTTP 批次完成后等三项追平的观测秒数，约每 100 毫秒采样一次。混合场景最多等 45 秒。
- 使用结束后，仅在确认不再需要本次测试数据时运行 `docker compose -p pf-bench-18765 down --volumes`。此命令删除该独立项目的临时数据卷。

## MySQL 连接池 A/B/C 对照

[实验报告](../../docs/mysql-pool-comparison.md) · [逐档原始数据](results/mysql-pool.jsonl)

沿用本文开头的环境和 Python 依赖。请使用空的 `pf-bench-18765` 测试卷，除上述端口外保留本机端口 18766。实验会在临时目录构造 Go 构建覆盖，只在测试 API 中开启回环地址的 DB.Stats 采样服务。直接从仓库根目录运行以下命令即可，无需先跑上一轮基线。

```powershell
docker compose -p pf-bench-18765 up -d --wait --wait-timeout 120 minio game-assets mysql redis rabbitmq
New-Item -ItemType Directory -Force backend/.run | Out-Null
go -C backend build -o .run/worker.exe ./cmd/worker
python -B -u tests/load/pool_compare.py
```

默认执行 9 个独立窗口。也可以指定子集，例如 `python -B -u tests/load/pool_compare.py A-hot64 B-hot64 C-hot64`。A 使用标准库默认参数，B 仅设置最大空闲 32，C 同时设置最大打开和空闲各 32。每个场景重启 API。脚本在开始前用 Windows netstat 统计到本机 3307 的 TIME_WAIT，每 6 秒检查一次，低于 300 才继续，等待超过 5 分钟则中止。

结果逐行追加到 `backend/.run/pool.jsonl`，包含预热结果、测量指标及采样。每次对比前先检查该文件是否包含旧实验。每行中 `time_wait` 依次为预热前、正式测量前后读数，`samples` 每项依次为相对秒数、打开数、使用中、空闲数。连接池累计变化量见 `delta`，其中 `WaitDuration` 的单位为纳秒。MySQL 全局指标包含后台负载。保存结果后按上文清理本轮专用测试卷。
