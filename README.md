# OW-Tracker

> **Non-Affiliation & Trademark Notice / 非官方与商标免责声明**
>
> **OW-Tracker** is an **independent, non-commercial community tool** for OpenWatch servers and players. It is **NOT** affiliated with, endorsed by, sponsored by, or connected to **Blizzard Entertainment, Inc.** or the **OpenWatch Team**. This repository ships **zero** game client files, game assets, or OpenWatch binaries.
>
> 本项目为**独立第三方非商业社区工具**，与 **Blizzard Entertainment, Inc.** 及 **OpenWatch Team** 无任何关联或背书关系。本仓库不包含任何游戏客户端文件、游戏资源或 OpenWatch 服务端二进制程序。

**OW-Tracker** is a **decentralized, BitTorrent-tracker-inspired game server index and discovery suite** for **OpenWatch v1.0.8+**, written in **100% pure Go standard library** (zero external Go module dependencies, zero CGo, single static binaries for Windows and Linux).

**OW-Tracker** 是面向 **OpenWatch v1.0.8+** 打造的**纯外置、零侵入、类 BitTorrent Tracker 去中心化游戏服务器索引工具集**。它无需修改原版 OpenWatch 服务端或 `OpenWatchLauncher.exe` 的任何代码，即可让服主公开注册服务器、让多个社区 Master 节点互相同步，并让玩家一键发现存活服并导出至启动器。

---

## 为什么做 OW-Tracker？（核心机制）

传统社区私服列表往往依赖单一中心网站或人工维护的静态清单，一旦维护者停服或域名失效，玩家就会立刻失联。**OW-Tracker** 借鉴 BitTorrent 的四层抗失联架构（完整协议见 [docs/RFC-0001.md](docs/RFC-0001.md)）：

1. **Multi-Tracker（多备选 Master 容灾）**：
   - 游戏服启动时可同时向多个 Master Server 注册心跳；
   - 玩家本地维护分层 `masters.json` 备选节点池，并发查询多个存活 Master 并合并去重。
2. **PEX & Gossip（节点互传与自动扩网）**：
   - Master 节点之间每 45 秒进行增量反熵同步（`POST /v1/gossip/diff`），自动交换彼此认识的**健康游戏服**与**其他 Master 节点**；
   - 例如 Master A 只添加了 Master B 为种子邻居，Master B 认识 C / D / E，则 Master A 同步后会自动学到 C / D / E 并持久化保存，之后即便 Master B 宕机，Master A 仍能与 C / D / E 保持全网同步；
   - 玩家查询 `/v1/servers?include_masters=1` 时也会顺带获得新的健康 Master 地址并合入本地 `masters.json`，实现“**只要列表里还有 1 个节点活着，全网就能自动长回来**”。
3. **BEP-5 BitTorrent Mainline DHT 兜底（全灭自救）**：
   - 零自建引导节点！直接复用公网 BitTorrent Mainline DHT，约定固定公开 Rendezvous 键：`SHA-1("ow-tracker:master:v1") = c668eafba6898d105a29557385554548a24532e9`；
   - 当玩家 `masters.json` 中所有 Master 全部不可达时，客户端自动通过公网 BT DHT 检索存活 Master 的只读发现端口（默认 TCP `13740`），校验 Ed25519 签名后立即升级回规范 `https://` Master 网络。
4. **主动回拨验活 + Ed25519 防篡改 + 社区认证徽章**：
   - 所有游戏服记录与 Master 描述符均采用原始字节级 Ed25519 签名信封，经过多跳 Gossip 转发也无法被中转节点篡改；
   - 每个 Master 收录新服前都会**独立主动回拨** OpenWatch 原生免登录端口（TCP `13726` `DiscoverServerInfo` + TCP `13724` `GetLobbyStatus`）确认协议真实、端口外网可达并拿到真实版本号与在线人数，并可选核验 `--source-url` 公网可达；
   - 支持热加载 `trusted-keys.json`，社区运营者可为审核过的服主 Ed25519 公钥打上 `[V]` 认证徽章，玩家可自由切换「仅认证服」或「全部公开服」。

---

## 组件一览

| 二进制程序 | 角色 | 功能说明 |
| :--- | :--- | :--- |
| **`ow-master`** | Master Server 节点 | 提供 `/v1/*` 协议 API、浏览器状态页 `/`、Master 间 Gossip、主动回拨验活、社区认证白名单与可选 BEP-5 DHT 宣告 |
| **`ow-announcer`** | 游戏服外置注册器 | 零侵入伴生工具（支持独立运行、作为 OpenWatch Add-on 或由 `OpenWatch-Console` 托管），自动探测公网 IP、多主服心跳与退出优雅下线（`withdraw`） |
| **`ow-sync`** | 玩家端命令行同步器 | 维护 `masters.json`、并发 Multi-Tracker + PEX + BEP-5 DHT 救援、本机直连探测真实延迟与人数，直接导出 `OpenWatchLauncher.exe` 原生 `servers.json` |
| **`ow-gui`** | 简易桌面 Web GUI | 单文件内嵌可视化界面（默认 `127.0.0.1:13750`，中英双语 + 明暗主题），一站式完成**找服/导出 `servers.json`**、**注册我的游戏服**、**一键运行 Master 节点** |

---

## 所需外部资源（本仓库不包含）

- **OpenWatch 服务端与启动器**：本仓库不包含 OpenWatch 二进制或源码，请自行准备 OpenWatch `v1.0.8+`；
- **合法游戏客户端**：游玩或生成服务端数据包需使用你合法拥有的兼容版本本地游戏客户端；
- **Go `1.24+`**（从源码编译时需要，零外部 Go 依赖，离线也可直接 `go build`）；
- **可选：[OpenWatch-Console](https://github.com/AtmosFear0/openwatch-console)**：如果你希望在生产 Web 控制台里统一管理开服、账号、参数和 OW-Tracker 自动注册，可以配合使用。

---

## 从源码构建

### Windows（PowerShell）

```powershell
# 仅构建 Windows amd64（产出在 dist/）
.\build.ps1

# 同时交叉编译 Windows + Linux amd64（产出在 dist/ 与 dist/linux-amd64/）
.\build.ps1 -Linux
```

### Linux / macOS

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/ow-master ./cmd/ow-master
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/ow-announcer ./cmd/ow-announcer
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/ow-sync ./cmd/ow-sync
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/ow-gui ./cmd/ow-gui
```

---

## 不同场景使用方法

### 场景 1：与 `OpenWatch-Console` 组合使用（推荐服主生产运维）

如果你已经在使用 [OpenWatch-Console](https://github.com/AtmosFear0/openwatch-console) 管理服务端，这是最省心的方式：

1. 将编译好的 `ow-announcer.exe`（Windows）或 `ow-announcer`（Linux）保持在同级目录 `../OW-Tracker/dist/` 下，或放进系统 `PATH`（也可在面板中手动填写路径）；
2. 打开 `OpenWatch-Console` 的 **「服务端概览」**，下拉到 **「OW-Tracker 服务器索引注册」** 面板；
3. 填写：
   - **Master Server 备选地址列表**：如 `https://master1.example.org, https://master2.example.org`
   - **目录展示名称 / 地区 / 标签 / 简介**
   - **公网连接地址**：留空则自动通过 Master 的 `/v1/myip` 获取当前公网 IP（适合动态家宽）；有固定域名时填写如 `play.example.org:13726`
   - 确保上方「公网联机默认参数」已填写合规的 `--source-url`
4. 点击 **「保存 OW-Tracker 配置」** 与 **「检测 Master 连通性」** 验证 Master 在线与 PEX 邻居数；
5. 打开 **「公网开服（host）时自动向 OW-Tracker 注册」** 开关：
   - 以后每次在 Console 启动 `host`，服务端监听就绪后会自动开始签名心跳注册；
   - 服务端关闭或 Console 退出时会自动向所有 Master 发送签名 `withdraw` 立刻下线；
   - 面板中会显示本服的 **Ed25519 公钥**，可一键复制提交给社区 Master 管理员申请 `[V]` 认证徽章。

---

### 场景 2：服主独立使用（不安装 `OpenWatch-Console`）

#### 方式 2A：使用桌面 GUI 一键注册（最简单）
1. 双击 `Start-OW-Tracker-GUI.cmd`（或运行 `./dist/ow-gui`），浏览器自动打开 `http://127.0.0.1:13750/`；
2. 切换到 **「注册我的服」** 标签页，填入 Master 地址、服务器名称与 `--source-url`，点击 **「开始注册并保持心跳」**；
3. 关服前点击 **「停止并下线（Withdraw）」** 即可立即从全网列表摘除。

#### 方式 2B：作为 OpenWatch 官方 Add-on 随服务端自动启停
1. 将本仓库 `addon/master-announcer/` 复制到 OpenWatch 目录下的 `addons/master-announcer/`，并把 `ow-announcer.exe`（或 `ow-announcer`）放入该文件夹；
2. 编辑 `addon.json`，填好 `--masters` / `--name` / `--region` / `--source-url`；
3. 执行启用：
   ```powershell
   openwatch.exe addons on master-announcer
   ```
   此后每次启动 OpenWatch 服务端都会自动拉起注册器，停服自动退出。

#### 方式 2C：命令行独立伴生进程（适合 Linux systemd / Docker）
```bash
./ow-announcer \
  --masters "https://master1.example.org,https://master2.example.org" \
  --name "My Community 6v6 Server" \
  --region ap-east \
  --tags "6v6,casual" \
  --max-players 24 \
  --source-url "https://github.com/yourname/your-openwatch-source"
```
> 省略 `--address` 时会自动通过 `/v1/myip` 检测外网 IP；按 `Ctrl+C` 或收到 `SIGTERM` 时会自动发送 `withdraw` 下线。

---

### 场景 3：玩家找服与同步到 `OpenWatchLauncher.exe`

#### 方式 3A：桌面 GUI（推荐普通玩家）
1. 双击 `Start-OW-Tracker-GUI.cmd` 启动 `ow-gui`；
2. 在 **「发现服务器」** 页面下方添加至少 1 个社区 Master 地址（或直接点击右上角 **「DHT 救援」** 从公网 BT DHT 自动发现）；
3. 点击 **「刷新列表」**，可按名称/地区/仅认证服筛选，并看到本机直连探测出的真实延迟与在线人数；
4. 点击 **「导出 servers.json」** 直接写入 `OpenWatchLauncher.exe` 同级目录，启动器点击 Refresh 即可看到全部在线服务器。

#### 方式 3B：命令行 `ow-sync`
```powershell
# 单次同步并导出给 OpenWatchLauncher.exe
.\dist\ow-sync.exe `
  --seeds "https://master1.example.org,https://master2.example.org" `
  --out "C:\OpenWatch\build\servers.json"

# 后台每 60 秒自动刷新（同时持久化 PEX/DHT 学到的节点到 masters.json）
.\dist\ow-sync.exe --watch 60s --out "C:\OpenWatch\build\servers.json"

# 极端情况：所有已知 Master 全灭时，直接从公网 BEP-5 DHT 自救
.\dist\ow-sync.exe --force-dht --out "C:\OpenWatch\build\servers.json"
```

---

### 场景 4：社区志愿者部署公网 Master Server 节点

任何人都可以部署一个对等 Master 节点加入社区网络，增强全网抗失联能力。

#### 4.1 标准 VPS 部署（443 端口可用 + Caddy 自动 HTTPS）

```bash
./ow-master \
  --listen 127.0.0.1:13739 \
  --public-urls https://master.example.org \
  --name "AP East Community Master" \
  --region ap-east \
  --data-dir /var/lib/ow-master \
  --trusted-keys /etc/ow-master/trusted-keys.json \
  --seeds https://another-master.example.org \
  --dht-enable \
  --dht-http-listen :13740 \
  --dht-announce-port 13740 \
  --dht-udp-bind :13741
```
生产模板见 [deploy/ow-master.service](deploy/ow-master.service) / [deploy/Caddyfile.example](deploy/Caddyfile.example) / [deploy/Dockerfile](deploy/Dockerfile) / [deploy/trusted-keys.example.json](deploy/trusted-keys.example.json)。

#### 4.2 如果公网 443 端口不可用（国内家宽 / 无 80/443 VPS）

OW-Tracker 全系组件原生支持任意自定义端口的 `https://` 与 `http://`，可任选其一：
- **非标端口 HTTPS（推荐）**：通过 `acme.sh` / Caddy DNS-01 申请免费证书（不依赖 80/443），Caddy 监听如 `https://master.example.org:8443` 反代到 `127.0.0.1:13739`，`--public-urls` 填 `https://master.example.org:8443`。
- **Cloudflare Tunnel**：用 `cloudflared` 将本机 `127.0.0.1:13739` 映射到 `https://master.example.org`，对外直接走标准 443 且免开入站端口（与默认 `--trusted-proxies 127.0.0.1/32,::1/128` 天然兼容）。
- **自定义端口纯 HTTP**：因所有记录均带 Ed25519 端到端防篡改签名且不含玩家凭据，也可直接开放 TCP `13739` 运行 `--listen :13739 --public-urls http://你的公网IP或DDNS:13739`。

#### 4.3 Master Server 端口放行速查表

| 端口 | 协议 | 用途 | 公网入站放行 |
| :--- | :--- | :--- | :--- |
| **`443`**（或自定义 HTTPS/HTTP 端口） | TCP | Master 主 API（`/v1/*` 与状态页 `/`） | **必须开放** |
| **`13740`** | TCP | DHT 只读发现端口（仅暴露 `/v1/info` 与 `/v1/peers`） | **仅开启 `--dht-enable` 时开放** |
| **`13741`** | UDP | Master 向公网 BT DHT 主动宣告用的本地出站端口 | **无需入站开放**（仅需正常 UDP 出站） |

> 玩家端（`ow-sync` / `ow-gui`）与注册端（`ow-announcer`）均**无需开放任何额外入站端口**。

---

### 场景 5：本机局域网开发联调（`--allow-private`）

```powershell
# 终端 1：启动 Master A
.\dist\ow-master.exe --listen 127.0.0.1:13739 --allow-private --name "Local Master A" --data-dir ./tmp-a

# 终端 2：启动 Master B 并以 Master A 为种子邻居组成 Gossip 网格
.\dist\ow-master.exe --listen 127.0.0.1:13749 --allow-private --name "Local Master B" --seeds http://127.0.0.1:13739 --data-dir ./tmp-b

# 终端 3：注册本机运行中的 OpenWatch 服务端到 Master A
.\dist\ow-announcer.exe --masters http://127.0.0.1:13739 --address 127.0.0.1:13726 --name "Local Test Server" --source-url http://127.0.0.1:13739/v1/info --allow-private

# 终端 4：从 Master B 拉取（验证 Gossip 同步 + PEX + 本机探活 + 导出 servers.json）
.\dist\ow-sync.exe --seeds http://127.0.0.1:13749 --allow-private --dht=false --out ./tmp-servers.json
```

---

## 协议规范与许可证

- 协议规范全文：[docs/RFC-0001.md](docs/RFC-0001.md)
- 开源许可：[MIT License](LICENSE)
