# PlayFlow 后端测试

系统性压测见[首轮实测报告](../docs/load-test.md)、[MySQL 连接池对照实验](../docs/mysql-pool-comparison.md)和[复现说明](load/README.md)。

在仓库根目录执行

```sh
go -C backend test "-overlay=../tests/overlay.json" -count=1 ./...
```

测试保存在此目录。Go 在编译测试时按 `overlay.json` 将文件映射到对应的包，保留对包内函数的测试。直接在 `backend` 下执行 `go test ./...` 不会加载这些外置测试。

新增测试文件时，在 `Replace` 中添加一项。两侧路径均相对于 `backend/`，左侧填写包内的虚拟文件路径，右侧填写测试文件的实际路径。

## 真实服务回归

使用独立的测试库、对象桶和 Redis。按[根目录说明](../README.md)启动依赖、API 和 Worker 后运行。脚本会写入两个测试账号、游戏包、游戏和互动记录，重复运行会创建新游戏。需要 Python 3 与 `requests`。

```powershell
$env:PLAYFLOW_TEST_URL = "http://127.0.0.1:8080"
$env:PLAYFLOW_TEST_PASSWORD = "替换为测试账号密码"
python tests/integration/game_flow.py
```

在当前终端按 `backend/.env` 设置 `MINIO_ROOT_USER`、`MINIO_ROOT_PASSWORD`、`MINIO_INTERNAL_ORIGIN`、`GAME_ASSET_ORIGIN` 后，可启用真实存储与事件重放测试。数据库和 Redis 测试使用 `backend/configs/config.yaml`，先确认它们指向测试环境。

```powershell
$env:PLAYFLOW_STORAGE_TEST = "1"
$env:PLAYFLOW_DB_TEST = "1"
go -C backend test "-overlay=../tests/overlay.json" -count=1 -v ./...
go -C backend vet "-overlay=../tests/overlay.json" ./...
```

端到端测试覆盖上传、异常 ZIP、跨账号访问、并发发布、入口签名、配套资源、重复启动、热度、五种 Feed、互动与通知，并验证 V8 回滚到 V5 再更新到 V9、保留五个版本和异步清理。测试不会验证特定游戏引擎的画面与操作。

单独验证资源直连时，只启动 MinIO 和 Nginx，按上文设置存储环境变量并启用 `PLAYFLOW_STORAGE_TEST`，执行 `go -C backend test "-overlay=../tests/overlay.json" -count=1 -v ./internal/storage`。测试使用独立对象，无需启动 Go API、MySQL 或 Redis。
