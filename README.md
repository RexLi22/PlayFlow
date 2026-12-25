# PlayFlow 游戏 Feed 后端

Go API 接收已构建的 HTML5 游戏 ZIP，Worker 校验并保存资源。发布后，浏览器从独立的 Nginx 服务加载游戏。仓库不包含前端。

## 本地运行

从仓库根目录复制 `backend/.env.example` 到 `backend/.env`，已有配置请合并。将 `JWT_SECRET` 设为至少 32 字节的随机密钥，设置自己的 MinIO 用户和密码。开发环境默认端口只绑定回环地址。

```sh
docker compose --env-file backend/.env up -d --build
```

主 API 位于 `http://localhost:8080`，资源入口位于 `http://127.0.0.1:8081`。访问 `GET /readyz` 检查 API 与 MySQL。启动时 API 自动建表并初始化两个私有桶。上传和计数还需要 RabbitMQ 和 Worker。

使用本机 Go 调试时，在 PowerShell 中启动依赖，然后在两个终端分别从仓库根目录运行 API 和 Worker。

```powershell
$env:ASSET_API = 'host.docker.internal:8080'
docker compose --env-file backend/.env up -d mysql redis rabbitmq minio game-assets
go -C backend run ./cmd
# 第二个终端
go -C backend run ./cmd/worker
```

`ASSET_API` 是 Nginx 容器访问 API 的地址。切回全容器运行时清除这个环境变量，让其使用 `backend:8080`。本机 MinIO 内网端口为 19000。示例凭证和端口仅适用于本地开发。

## 上传、发布和启动

注册和登录使用 `POST /account/register`、`POST /account/login`，JSON 字段为 `username`、`password`。上传、查询包状态和发布需携带 `Authorization: Bearer <token>`。

| 步骤 | POST 路径 | 请求与预期结果 |
| --- | --- | --- |
| 1 | `/game/uploadGame` | multipart 字段 `file` 上传 ZIP。202 返回 `package_id` 和 `UPLOADED` |
| 2 | `/game/packageStatus` | JSON 传 `package_id`。仅作者可查，等待 `READY`，失败查看 `error_message` |
| 3 | `/game/uploadCover` | multipart 字段 `file` 上传封面，取得 `cover_url` |
| 4 | `/game/publish` | JSON 传 `package_id`、`title`、`cover_url` 和可选的 `description`。成功返回游戏 `id`，重复发布返回 409 |
| 5 | `/feed/listLatest` | JSON 传 `limit`。在 `game_list` 查看游戏卡片，列表不含资源 URL |
| 6 | `/game/play` | JSON 传 `game_id`，可匿名。返回 `entry_url`、`version`、`expires_in` 和 `game_id` |

也可以用分片上传替代第 1 步。向 `/game/chunk/init` 传 `filename`、`file_size`、`chunk_size`、`total_chunks`、`file_hash`。用 `/game/chunk/upload` 传 multipart 字段 `upload_id`、从 0 开始的 `chunk_index`、`chunk_hash` 和 `file`。两个哈希字段均为小写 MD5 十六进制字符串，用于检查传输完整性。向 `/game/chunk/status` 和 `/game/chunk/complete` 提交 `upload_id` 查询进度或完成上传。合并成功同样返回 202 和 `package_id`。

## 更新和回滚

下列接口均为 POST，使用作者的登录令牌。游戏 ID、原发布时间和互动记录保持不变。

| 接口 | JSON 参数 | 结果 |
| --- | --- | --- |
| `/game/listVersions` | `game_id` | 返回 `current_version_id` 和按版本号降序排列的 `versions`，`is_current` 标出当前版本 |
| `/game/updateVersion` | `game_id`、`package_id` | 绑定作者新上传且已就绪的游戏包，切换到新版本 |
| `/game/rollbackVersion` | `game_id`、`target_version_id` | 切换到本游戏的其他已发布版本，目标 ID 取自列表中的 `version_id` |

上传时尚未分配版本号，首次发布为 V1。更新使用历史最大版本号加一，V2 回滚到 V1 后再更新得到 V3。切换成功返回 `game_id`、`current_version_id` 和 `version`。重复使用已绑定的包或回滚到当前版本会返回 409。

更新或回滚后，`/game/play` 只为当前版本签发入口。已签发的旧入口在原有效期内仍可使用，未签名的入口始终禁止访问。只要游戏和对应版本都处于已发布状态，已打开的页面就能继续从原版本目录加载脚本、关卡和素材。

## 游戏包约定

- 根目录必须有非空 `index.html`。可只含一个入口文件，也可以带本地脚本、样式、图片、音频、字体、JSON 或 WASM 等资源。使用相对路径，不能依赖远程 CDN 或后台服务。
- 压缩包上限 200 MiB，解压后总计不超过 500 MiB，最多 2000 个条目和 10 层目录。禁止符号链接、加密条目、重复路径、嵌套压缩包和额外 HTML。完整类型表见 [archive.go](backend/internal/game/archive.go)。
- 原包保存在 `game-packages`，处理结果保存在 `games/releases/<随机版本标识>/`。Worker 不执行包内代码。通过校验表示资源结构合规，不能保证游戏逻辑正确。
- 入口签名有效期 300 秒。已发布版本的配套资源允许匿名读取和保存。Nginx 通过内部子请求检查发布状态，使用后端生成的内部读取路径从私有桶获取文件。入口使用 CSP 沙箱，限制外部网络和资源来源。依赖本地存储、动态代码执行或特殊浏览器权限的游戏需要另行评估。
- 升级前已有的旧 ZIP 地址保留在数据库，不再由主站静态路由提供。旧记录没有可运行版本，需要重新上传并发布。上架前备份已有数据库和资源。

## 热度与启动统计

`play_count` 统计入口签发次数，不表示玩家完成了加载。游客只计次数。登录账号对同一款游戏每滚动一小时最多贡献 1 点启动热度。点赞加 3、取消点赞减 3、评论加 5。热榜使用最近 60 个分钟桶，翻页沿用已有快照。

MySQL 在同一事务中保存冷却状态和 Outbox 事件。Worker 按事件 ID 更新启动次数及累计热度，Redis 使用 Lua 去重并更新事件所在分钟。统计写入失败会记录日志，仍返回已签发的入口。RabbitMQ 离线时已落库事件保持待投递，恢复后如连接已断开，重启 API 和 Worker 继续投递和消费。

测试和验收步骤见 [tests/README.md](tests/README.md)。
