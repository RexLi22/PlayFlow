# PlayFlow 游戏 Feed

Vue 3 前端位于 `frontend/`。Go API 接收已构建的 HTML5 游戏 ZIP，Worker 校验并保存资源。发布后，浏览器从独立的 Nginx 服务加载游戏。

## Docker 部署

需要 Docker 和支持 `--wait` 的 Compose v2 或更高版本。首次构建需要联网，无需在宿主机安装 Go 或 Node.js。

首次启动前，将 `backend/.env.example` 复制为 `backend/.env`，已有配置请保留。将 `JWT_SECRET` 设为至少 32 字节的随机密钥，并配置 MinIO 用户名和密码。在仓库根目录运行以下命令。

```sh
docker compose --env-file backend/.env up -d --build --wait --wait-timeout 180
```

健康检查通过后打开 [PlayFlow](http://127.0.0.1:5173/)。[前端代理就绪检查](http://127.0.0.1:5173/api/readyz) 应返回 `ready`。新数据库初始为空，可注册账号并发布第一款游戏。

| 应用镜像 | 容器服务 | 用途 |
| --- | --- | --- |
| `playflow-frontend:local` | frontend | Nginx 托管 Vue 页面，代理 API、通知流和静态资源 |
| `playflow-backend:local` | backend、worker | 同一镜像分别运行 Go API 和异步任务进程 |

Compose 还会启动 MySQL、Redis、RabbitMQ、MinIO 和游戏资源 Nginx。API 就绪并完成建表后启动 Worker，最后启动前端。使用 `docker compose --env-file backend/.env ps` 查看 8 个服务，使用 `docker compose --env-file backend/.env logs --tail 100 backend worker frontend` 排查启动问题。

- 默认仅绑定本机回环地址。前端、API、游戏资源分别使用 5173、8080、8081 端口。MySQL、Redis、RabbitMQ、管理界面和 MinIO 分别使用 3307、6380、5673、15673、19000。请先停止占用相同端口的其他预览实例。
- 使用仓库根目录的 `.env` 时可省略 `--env-file backend/.env`。后续执行 `docker compose ps`、`logs`、`down` 等命令时也请使用同一份配置。请勿提交 `.env`。
- 升级已有部署时，请沿用原来的 JWT 密钥、MinIO 凭证和 Compose 项目名。更换 JWT 密钥会使原有登录令牌失效。数据库、缓存、消息、对象存储和上传文件使用命名卷，停止服务时保留数据请勿加 `-v`。
- 默认账号、密码和网络设置仅供本机使用。若修改游戏资源域名，设置浏览器可访问的 `GAME_ASSET_ORIGIN`，只含协议、主机和可选端口，不带末尾斜杠。容器启动时将它同时注入前端与后端。游戏资源必须使用独立来源。
- 已有本地镜像且代码未变时可运行 `docker compose --env-file backend/.env up -d --no-build --pull never --wait --wait-timeout 180`。

## 本机开发

本机直接启动 Go 时，先从 `backend/.env.example` 复制到 `backend/.env`，已有配置请合并。将 `JWT_SECRET` 设为至少 32 字节的随机密钥，设置自己的 MinIO 用户和密码。在仓库根目录启动依赖，然后分别在两个终端运行 API 和 Worker。

```powershell
docker compose --env-file backend/.env up -d mysql redis rabbitmq minio game-assets
go -C backend run ./cmd
# 第二个终端
go -C backend run ./cmd/worker
```

本机 MinIO 端口为 19000。示例凭证和端口仅适用于本地开发。升级时需要同时更新 API、Worker 和 Nginx。API 会在游戏桶策略为空时写入配套资源只读策略，发现其他策略则停止启动，避免覆盖自定义配置。

## 前端开发

启动 API、Worker 和依赖后，使用 Node.js 24 在根目录运行以下命令。

```sh
npm --prefix frontend ci
npm --prefix frontend run dev
```

浏览器访问 [http://127.0.0.1:5173/](http://127.0.0.1:5173/)。Vite 和容器内的 Nginx 都将 `/api/` 去掉前缀后转给 API，`/static/` 原样转发。游戏始终从单独的资源服务载入。本机使用 Vite 时，如调整后端 `GAME_ASSET_ORIGIN`，请同步设置前端的 `VITE_GAME_ORIGIN`。

运行 `npm --prefix frontend test` 检查分页、推荐合并、标签、计数和入口限制。运行 `npm --prefix frontend run build` 做类型检查并生成 `frontend/dist/`，用 `npm --prefix frontend run preview` 预览构建产物。

- 首次使用空数据库时，注册后点击“发布游戏”，上传 ZIP 并填写游戏名称。简介和封面选填，未上传封面时自动使用默认图片。超过 5 MiB 的 ZIP 按 5 MiB 串行分片，重新选择相同文件即可续传。更新与切换版本在“我的作品”中操作。
- 滚轮、上下键或触摸滑动切换游戏，空格启动。进入游戏后点击右上角退出。浏览阶段按 F 切换全屏。分享链接只含游戏 ID，每次启动重新请求签名地址。
- 推荐页交替合并小时热榜和最新页，按游戏 ID 去重。热门页左上角可切换小时榜与点赞榜。当前无搜索入口。
- 登录凭证保存在当前标签页的会话存储中。最近玩过和最近联系过的 ID 按账号保存在本机。私信页列出最近联系人和已关注用户，每个会话从服务器读取最近 50 条消息。后端没有会话列表接口，陌生人来信不能自动出现在列表里。

## 上传、发布和启动

注册和登录使用 `POST /account/register`、`POST /account/login`，JSON 字段为 `username`、`password`。上传、查询包状态和发布需携带 `Authorization: Bearer <token>`。

| 步骤 | POST 路径 | 请求与预期结果 |
| --- | --- | --- |
| 1 | `/game/uploadGame` | multipart 字段 `file` 上传 ZIP。202 返回 `package_id` 和 `UPLOADED` |
| 2 | `/game/packageStatus` | JSON 传 `package_id`。仅作者可查，等待 `READY`，失败查看 `error_message` |
| 3（可选） | `/game/uploadCover` | 使用自定义封面时，通过 multipart 字段 `file` 上传图片，取得 `cover_url` |
| 4 | `/game/publish` | JSON 传 `package_id` 和 `title`，可选 `description` 和 `cover_url`。省略或留空 `cover_url` 时使用 `/static/default-cover.jpg`。成功返回游戏 `id`，重复发布返回 409 |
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

每次更新后最多保留 5 个已发布版本，含当前版本。回滚只切换指针，不淘汰任何版本。例如 V8 回滚到 V5 后仍保留 V4～V8，再更新得到 V9，保留 V5～V9。已有超过 5 个版本的游戏在下次更新时执行此规则。

超限版本立即移出可回滚列表。更新事务同时写入 Outbox，Worker 异步删除该版本的解压目录、原始 ZIP 和数据库记录，失败后重试。淘汰后，仍在玩该版本的玩家可能无法加载后续资源。

更新或回滚后，`/game/play` 只为当前版本签发入口。保留版本的旧入口在原有效期内仍可使用，未签名的入口始终禁止访问。已打开的页面可继续加载保留版本的脚本、关卡和素材。

## 游戏包约定

- 根目录必须有非空 `index.html`。可只含一个入口文件，也可以带本地脚本、样式、图片、音频、字体、JSON 或 WASM 等资源。使用相对路径，不能依赖远程 CDN 或后台服务。
- 压缩包上限 200 MiB，解压后总计不超过 500 MiB，最多 2000 个条目和 10 层目录。禁止符号链接、加密条目、重复路径、嵌套压缩包和额外 HTML。完整类型表见 [assets.go](backend/internal/storage/assets.go)。
- 原包保存在 `game-packages`，处理结果保存在 `games/releases/<随机版本标识>/`。Worker 不执行包内代码。通过校验表示资源结构合规，不能保证游戏逻辑正确。
- 入口签名有效期 300 秒。入口使用 CSP 沙箱，限制外部网络和资源来源。依赖本地存储、动态代码执行或特殊浏览器权限的游戏需要另行评估。
- Nginx 直接从 MinIO 读取脚本、图片、音频等配套文件，无需调用 API 或查询数据库。知道完整路径的人可以读取尚未删除的配套文件，包括未发布或已下架版本的文件。不要在游戏包中放置密钥或私密数据。浏览器可缓存配套文件一小时。
- 升级前已有的旧 ZIP 地址保留在数据库，不再由主站静态路由提供。旧记录没有可运行版本，需要重新上传并发布。上架前备份已有数据库和资源。

## 热度与启动统计

`play_count` 统计入口签发次数，不表示玩家完成了加载。游客只计次数。登录账号对同一款游戏每滚动一小时最多贡献 1 点启动热度。点赞加 3、取消点赞减 3、评论加 5。热榜使用最近 60 个分钟桶，翻页沿用已有快照。

MySQL 在同一事务中保存冷却状态和 Outbox 事件。Worker 按事件 ID 更新启动次数及累计热度，Redis 使用 Lua 去重并更新事件所在分钟。统计写入失败会记录日志，仍返回已签发的入口。RabbitMQ 离线时已落库事件保持待投递，恢复后如连接已断开，重启 API 和 Worker 继续投递和消费。

测试和验收步骤见 [tests/README.md](tests/README.md)。另有[本地压测报告](docs/load-test.md)、[MySQL 连接池对照实验](docs/mysql-pool-comparison.md)和[压测复现说明](tests/load/README.md)。
