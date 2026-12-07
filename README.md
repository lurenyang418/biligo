# biligo

biligo 是一个使用 Go 与 Svelte 5 构建的单体 B 站视频同步、下载与管理服务，内置 Web 管理界面，支持多架构 Docker / NAS 部署。

## 主要功能

- **多类型视频源订阅**：支持收藏夹、合集与系列、UP 主投稿、稍后再看、番剧和课程，支持定时扫描、分批轮转与关键词过滤。
- **自动下载与媒体处理**：支持多 P 视频下载、音视频合并（FFmpeg）、仅保留音频（M4A 内嵌封面）、按章节切分、本地封面、NFO 元数据、SRT 字幕与 ASS 弹幕生成及增量刷新。
- **在线管理与播放**：支持扫码登录 / Cookie 凭据管理、自动刷新凭据、内置网页播放器与字幕切换、实时任务队列与运行日志查看。
- **单二进制与持久化**：前端静态资源直接嵌入 Go 二进制，基于 SQLite 持久化任务队列与元数据，支持在线备份、校验与恢复。

## Docker 与 NAS 部署

直接拉取 GHCR 多架构镜像（`linux/amd64` / `linux/arm64`）运行，数据与媒体使用独立持久卷：

```sh
docker run -d --name biligo -p 2233:2233 \
  -e TZ=Asia/Shanghai \
  -v biligo-data:/data \
  -v biligo-media:/media \
  ghcr.io/lurenyang418/biligo:latest
```

也可以在本地构建镜像并运行：

```sh
docker build -t biligo:local .
docker run -d --name biligo -p 2233:2233 \
  -e TZ=Asia/Shanghai \
  -v biligo-data:/data \
  -v biligo-media:/media \
  biligo:local
```

镜像默认使用针对 `biligo` 媒体能力裁剪编译的精简静态 FFmpeg 基础层（构建定义见 [docker/ffmpeg/Dockerfile](docker/ffmpeg/Dockerfile)，由 `.github/workflows/ffmpeg.yml` 独立构建发布至 `ghcr.io/lurenyang418/biligo/ffmpeg`）。如需本地自建 FFmpeg 层再构建主镜像，可先构建并传入 `FFMPEG_IMAGE`：

```sh
docker build -f docker/ffmpeg/Dockerfile -t biligo-ffmpeg:local docker/ffmpeg
docker build --build-arg FFMPEG_IMAGE=biligo-ffmpeg:local -t biligo:local .
```

NAS 上可将 `/data` 和 `/media` 替换为宿主机目录。容器默认以 `root` 运行以兼容各类宿主机挂载目录，如需非 root 运行可通过 `--user UID:GID` 指定。运行日志可通过 `docker logs biligo` 查看。

> **安全提示**：为兼容浏览器 `<video>` 与 `<img>` 直接加载本地媒体和封面，媒体流与图片代理接口不校验管理 Token。建议在局域网/NAS 中使用；若需暴露至公网，请在反向代理层增加访问控制。

发布镜像由 GitHub Actions 在推送 `v*` 标签时自动构建并推送至 GHCR（`stable` → `latest`、`beta` → `beta`、`dev` → `dev`），默认注入版本与构建时间以支持首页更新检查。

## 配置与数据目录

默认监听 `0.0.0.0:2233`，数据目录默认 `./data`，数据库默认 `./data/data.sqlite`，媒体目录默认 `./media`。可通过环境变量覆盖（完整示例见 [.env.example](.env.example)）：

- `BILIGO_ADDR` / `BILIGO_DATA_DIR` / `BILIGO_DB_PATH` / `BILIGO_MEDIA_DIR`
- `BILIGO_FAVORITE_SCAN_INTERVAL`：定时扫描周期（默认 `20m`，设为 `0` 关闭定时扫描；也可在设置中通过 `interval` 调整）
- `BILIGO_FAVORITE_AUTO_DOWNLOAD` / `BILIGO_COLLECTION_AUTO_DOWNLOAD` / `BILIGO_SUBMISSION_AUTO_DOWNLOAD` / `BILIGO_WATCH_LATER_AUTO_DOWNLOAD` / `BILIGO_BANGUMI_AUTO_DOWNLOAD` / `BILIGO_PUGV_AUTO_DOWNLOAD`：各类型来源是否默认自动入队下载（默认均为 `true`）
- `BILIGO_FFMPEG_PATH` / `BILIGO_FFPROBE_PATH`：自定义 FFmpeg / FFprobe 可执行文件路径

本地运行依赖 FFmpeg / FFprobe，并内置数据库工具子命令：

```sh
biligo db inspect --source ./data/data.sqlite
biligo db snapshot --source ./data/data.sqlite --output ./backup/data.sqlite
```

## 本地构建与开发

环境要求：Go 1.27+、Node.js 22+、FFmpeg。

```sh
make build   # 构建前端并编译单二进制 ./bin/biligo
make test    # 运行 Go 测试
make check   # 执行前端类型检查、构建与 Go 校验
```

也可以分开执行：

```sh
cd web
npm ci
npm run check
npm run build
cd ..
go build -o bin/biligo ./cmd/biligo
```

`make run` 可在未重新构建前端时单独启动后端服务。服务启动后可访问 `/api-docs/`，输入管理 Token 查看当前接口目录。

## 许可证

本项目采用 MIT 许可证，详见 [LICENSE](LICENSE)。
