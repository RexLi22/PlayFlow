# PlayFlow 压测复现

[实测报告](../../docs/load-test.md) · [单接口采样](results/requests.jsonl) · [混合场景采样](results/mixed.json)

## 环境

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

- `success` 仅包含状态码 200 且内容通过校验的请求。`errors` 区分 HTTP 状态码、网络异常、读失败和响应内容不符。对热榜，走 MySQL 回退且 `as_of=0` 也算内容不符。
- `elapsed` 单位为秒，`rps` 是成功数除以实测时间。延迟单位为毫秒，分位数取成功样本排序后第 ⌈n×p⌉ 个。客户端在下一次请求前校验响应，校验耗时计入吞吐量分母。
- `selects`、`redis_ops` 和 `mysql_connections` 分别来自 MySQL 的 Com_select、Redis 的 total_commands_processed 和 MySQL 的 Connections 计数差。包含轮询、采集等背景流量。首轮未采集建连次数。`api_cpu_seconds` 是 API 进程的用户态与内核态 CPU 时间之和。
- 启动的 `immediate` 和 `final` 依次表示启动计数增量、Outbox 启动事件增量、已应用事件增量。`drain` 是 HTTP 批次完成后等三项追平的观测秒数，约每 100 毫秒采样一次。混合场景最多等 45 秒。
- 使用结束后，仅在确认不再需要本次测试数据时运行 `docker compose -p pf-bench-18765 down --volumes`。此命令删除该独立项目的临时数据卷。
