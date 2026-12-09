# 一体化部署（Gemini-Web2API + 内置浏览器登录）

单容器同时提供：API/管理端、noVNC 浏览器画面、按需启动的 Camoufox。
登录 Google 账号不再需要本地 Chrome，也不需要宿主机装浏览器。

## 组成

| 组件 | 端口 | 常驻 | 说明 |
| --- | --- | --- | --- |
| Gemini-Web2API | 8007 | 是 | API `/v1/*`、管理端 `/api/*` |
| Xvfb | :99 | 是 | 虚拟显示，约 20 MB |
| x11vnc | 5900 | 是 | 抓屏，约 20 MB |
| noVNC | 6080 | 是 | 网页版 VNC 客户端，约 20 MB |
| Camoufox | — | **否** | 只在「浏览器登录」时启动，退出即释放 |

空闲内存约 160 MB；打开浏览器登录时峰值约 800 MB。

## 准备 Camoufox

镜像不内置 Camoufox（1.3 GB），通过 volume 挂载：

```bash
# 方式一：从已有 AIStudio2API 容器复制
docker cp aistudio2api:/data/runtime/camoufox ./camoufox

# 方式二：自行下载
# https://github.com/daijro/camoufox  →  解压到 ./camoufox
# 目录里应包含 camoufox 与 camoufox-bin 两个可执行文件
```

## 启动

```bash
cp .env.example .env
# 编辑 .env：填 PROXY_API_KEY、ADMIN_PASSWORD、PROXY

docker build -t gemini-web2api-all:latest .
docker compose up -d
```

## 登录账号

管理端使用官方 React 前端，浏览器登录作为「导入账号」页的第一个区块。

1. 浏览器打开 `http://<host>:8007`
2. 用 `ADMIN_USERNAME` / `ADMIN_PASSWORD` 登录
3. 进入「账号 → 导入账号」，最上方的「浏览器登录」区块
4. 填写账号邮箱 → 点「启动浏览器」
5. 下方 iframe 显示远程桌面，在里面登录 Google 并确认能打开 Gemini 页面
6. 回来点「导入 Cookie」（会先自动关闭浏览器确保 Cookie 落盘）
7. 账号立即生效，`/v1/models` 里的 `available_account_count` 会加一

也可以直接调 API：

```bash
# 登录管理端
curl -c cookie.txt -X POST http://<host>:8007/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"..."}'

# 启动浏览器
curl -b cookie.txt -X POST http://<host>:8007/api/browser/start \
  -H 'Content-Type: application/json' -d '{"account":"name@gmail.com"}'

# 导入 Cookie（会关闭浏览器）
curl -b cookie.txt -X POST http://<host>:8007/api/browser/import \
  -H 'Content-Type: application/json' -d '{"account":"name@gmail.com"}'
```

## 数据持久化

| 路径（宿主机） | 内容 | 丢失影响 |
| --- | --- | --- |
| `./data/auth/` | 已登录账号的 storage-state | 需要重新登录 |
| `./data/browser/` | Camoufox profile（含 cookies.sqlite） | 重新登录时需重走一次 |
| `./data/requests.db` | 请求记录 | 只影响历史统计 |

**必须设置 `GEMINI_AUTH_STATES=/data/auth`**（模板已包含）。
不设置时服务使用相对路径 `auth`，由于容器工作目录是 `/`，认证文件会写到容器内的 `/auth`，
**不在挂载卷里**，`docker compose down` 或重建容器就会丢失全部已登录账号。

同样的坑也适用于数据目录：如果发现账号在 `docker compose restart` 后还在、
但 `--force-recreate` 后消失，先检查 `/auth` 与 `/data/auth` 哪个在增长。

备份只需打包挂载目录：

```bash
tar czf gemini-backup-$(date +%F).tar.gz -C ~/gemini-web2api data
```

## 为什么模型页的开关点不动

Gemini-Web2API 的规则：**凡是在环境变量里显式出现过的配置项，都会被标记为 `locked`，设置页与模型页不能修改**。

典型报错：

```
HIDDEN_MODELS 由环境变量决定，设置页不能修改
```

所以模板里**故意不设置 `HIDDEN_MODELS`**。它的默认值就是
`gemini-canvas,gemini-guided-learning,predefined-gems`，与常见需求一致，
但不设置就不会锁定，模型页的开关才能正常使用。

需要排查哪些项被锁定时：

```bash
curl -s -b cookie.txt http://<host>:8007/api/config | jq .locked
```

`locked` 里每出现一项，就说明该配置项在 compose 的 `environment` 里被写死了。
想让某项可在界面修改，把它从 `environment` 里删掉（前提是默认值符合预期）。

## 两个开关的区别

| COOKIE_ROTATION_DISABLED | 适用场景 |
| --- | --- |
| `false`（默认） | 账号只给本服务用 → 自己每 10 分钟轮换，长期保活 |
| `true` | 同一账号还要给别的服务用 → 只读，避免双方互顶会话 |

## 与上游的差异

本 fork 在官方镜像基础上增加了：

1. `internal/admin/browser.go`：浏览器登录的启停、Cookie 导出与导入
2. `internal/config/config.go`：新增 `COOKIE_ROTATION_DISABLED` 开关
3. `internal/accounts/manager.go`：该开关为真时跳过后台轮换循环
4. `web/src/features/accounts/ImportPage.tsx`：在官方前端的「导入账号」页新增「浏览器登录」区块
5. `internal/webui/dist/`：官方前端构建产物（随仓库提交，部署方无需安装 Node）

重新构建前端（需要 Node 22+，服务器上可用 `~/node22` 或 Docker `node:22-trixie-slim`）：

```bash
cd web
corepack prepare pnpm@11.10.0 --activate
pnpm install --registry=https://registry.npmmirror.com
pnpm build     # 产物直接写入 ../internal/webui/dist/
```
