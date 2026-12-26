# PlayFlow

PlayFlow 是一个可以上下滑动、即点即玩的 HTML5 游戏平台。玩家可以像刷短视频一样切换游戏，在浏览器里直接游玩。创作者上传一个 ZIP 包就能发布作品，后续可以更新游戏或切回旧版本。

## 主要功能

| 功能 | 使用方式 |
| --- | --- |
| 发现游戏 | 在「推荐」「最新」「关注」中浏览作品，或在「热门」中切换小时热榜和点赞榜。 |
| 在线游玩 | 游客也能直接玩。浏览时滚动鼠标、按 ↑ ↓ 或上下滑动切换游戏，按空格开始，按 F 切换全屏。 |
| 互动与分享 | 登录后可以点赞、评论、关注创作者、收发私信和查看通知。通过分享链接可以直接打开指定游戏。 |
| 找回游戏 | 在「我的喜欢」查看点赞过的作品，在「最近玩过」回看本机的游玩记录。 |
| 发布作品 | 上传 HTML5 游戏包，填写名称，按需添加简介、标签和封面。未上传封面时自动使用默认图片，大文件支持断点续传。 |
| 版本管理 | 在「我的作品」上传新版本，或切回最近 5 个版本中的任意一个。游戏链接和互动记录保持不变。 |

## 快速启动

本机安装并启动 Docker，确保可以使用 Docker Compose v2。首次构建需要联网，无需单独安装 Go、Node.js 或数据库。以下命令均在项目根目录执行。

### 1. 配置环境变量

将 [`.env.example`](.env.example) 复制为 `.env`，放在 `docker-compose.yml` 旁边。已有 `.env` 时直接沿用。

| 配置项 | 本机运行时如何填写 |
| --- | --- |
| `JWT_SECRET` | **必填**，设置至少 32 字节的随机密钥，用于签发登录令牌。 |
| `MINIO_ROOT_USER`、`MINIO_ROOT_PASSWORD` | 对象存储的用户名和密码。本机试用可沿用示例值，已有部署请保留原凭证。 |
| `MINIO_INTERNAL_ORIGIN`、`GAME_ASSET_ORIGIN` | 本机使用默认地址即可。前者供本机 Go 进程访问 MinIO，后者供浏览器加载游戏。 |

请勿将 `.env` 提交到 Git。示例凭证仅供本机试用。

### 2. 启动服务

```sh
docker compose up -d
```

Compose 会自动读取根目录的 `.env`，启动前端、Go API、后台任务进程、游戏资源服务，以及 MySQL、Redis、RabbitMQ 和 MinIO。

### 3. 打开 PlayFlow

访问 **[http://127.0.0.1:5173](http://127.0.0.1:5173/)**。首次启动需要等待数据库初始化，可用 `docker compose ps` 查看 8 个服务的状态。[就绪检查](http://127.0.0.1:5173/api/readyz) 返回 `"status":"ready"` 表示前端代理已能访问 API 和数据库。

**首次打开时游戏列表为空是正常的。** 新数据库没有预置游戏，可以按下面的步骤发布第一款作品。

## 发布第一款游戏

1. 点击「登录」→「注册」，创建账号并登录。
2. 将构建好的游戏文件压缩成 ZIP。打开压缩包后应直接看到非空的 `index.html`，不要在外面再套一层文件夹。
3. 点击「发布游戏」，选择 ZIP，填写游戏名称。可以在名称或简介里加上 `#益智` 等标签。
4. 点击「发布游戏」提交，等待校验完成。在「我的作品」中点击「开始游戏」即可试玩。

游戏包最大 **200 MiB**。请把脚本、样式、图片等资源一起打包，使用相对路径。游戏在沙箱中运行，无法依赖外部 CDN。超过 5 MiB 的文件会自动分片，上传中断后重新选择同一文件即可续传。

<details>
<summary>还没有游戏包？用一个 HTML 文件试跑「十次点击」</summary>

将以下内容保存为 `index.html`，选中这个文件并压缩成 ZIP，按上面的步骤上传。第一次点击开始计时，第十次点击显示用时。

```html
<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<title>十次点击</title>
<style>
  body { margin: 0; height: 100vh; display: grid; place-items: center; background: #101114; }
  button { padding: 24px; font-size: 24px; border: 0; border-radius: 16px; background: #bdff45; cursor: pointer; }
</style>
<button id="play">点我 10 次</button>
<script>
  const button = document.getElementById('play')
  let count = 0, start
  button.onclick = () => {
    if (count === 0) start = performance.now()
    count++
    if (count < 10) {
      button.textContent = '还差 ' + (10 - count) + ' 次'
    } else {
      const seconds = ((performance.now() - start) / 1000).toFixed(2)
      button.textContent = '用时 ' + seconds + ' 秒，再来一局'
      count = 0
    }
  }
</script>
</html>
```

</details>

## 常用命令

| 操作 | 命令 |
| --- | --- |
| 查看服务状态 | `docker compose ps` |
| 排查启动或上传问题 | `docker compose logs --tail 100 backend worker frontend` |
| 更新代码后重新构建并启动 | `docker compose up -d --build` |
| 停止服务并保留数据卷 | `docker compose down` |

如果端口被占用，先检查前端 `5173`、API `8080` 和游戏资源服务 `8081`。其他端口映射见 [docker-compose.yml](docker-compose.yml)。需要保留账号和游戏数据时，执行 `down` 请勿添加 `-v`。

<details>
<summary>本机开发方式（Go 1.27.1、Node.js 24）</summary>

沿用根目录的 `.env`。如果已启动完整容器环境，先执行 `docker compose down` 释放端口，再启动依赖服务。

```sh
docker compose up -d --wait mysql redis rabbitmq minio game-assets
```

在三个终端中分别运行以下命令，先启动 API，等建表完成后再启动 Worker。

| 终端 | 命令 |
| --- | --- |
| Go API | `go -C backend run ./cmd` |
| Worker | `go -C backend run ./cmd/worker` |
| Vue 前端 | 首次运行 `npm --prefix frontend ci` 安装依赖，再执行 `npm --prefix frontend run dev` |

开发页面仍使用 [http://127.0.0.1:5173](http://127.0.0.1:5173/)。如需更改游戏资源地址，请保持它与主站不同源，并将 Vite 的 `VITE_GAME_ORIGIN` 设为与后端 `GAME_ASSET_ORIGIN` 相同的值。

</details>

## 测试

[后端测试与端到端验收](tests/README.md) · [压测复现](tests/load/README.md)
