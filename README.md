# OW-Tracker

[English](#english) · [简体中文](#简体中文)

> **Non-Affiliation & Trademark Notice / 非官方与商标免责声明**
>
> **OW-Tracker** is an **independent, non-commercial community tool** for OpenWatch servers and players. It is **NOT** affiliated with, endorsed by, sponsored by, or connected to **Blizzard Entertainment, Inc.** or the **OpenWatch Team**. This repository ships **zero** game client files, game assets, or OpenWatch binaries.
>
> 本项目为**独立第三方非商业社区工具**，与 **Blizzard Entertainment, Inc.** 及 **OpenWatch Team** 无任何关联或背书关系。本仓库不包含任何游戏客户端文件、游戏资源或 OpenWatch 服务端二进制程序。

---

<a id="english"></a>

## English

**OW-Tracker** is a **decentralized, BitTorrent-tracker-inspired game server index and discovery suite** for **OpenWatch v1.0.8+**, written in **100% pure Go standard library** (zero external Go module dependencies, zero CGo, single static binaries for Windows and Linux).

It works completely externally without modifying stock OpenWatch server or `OpenWatchLauncher.exe` binaries.

### How It Works (4-Layer Resilience)

Full protocol specification: [docs/RFC-0001.md](docs/RFC-0001.md)

1. **Multi-Tracker (Redundant Master List)**: Game servers announce signed heartbeats to multiple Master Servers simultaneously; players maintain a tiered `masters.json` pool and query multiple healthy Masters concurrently.
2. **PEX & Anti-Entropy Gossip (Peer Exchange)**:
   - Master nodes run periodic `POST /v1/gossip/diff` syncs (every 45s) to exchange verified game server records and healthy neighbor Master descriptors. If Master A seeds from Master B, and B knows C / D / E, Master A automatically learns and persists C / D / E — staying connected to the mesh even if Master B later goes offline.
   - Players calling `/v1/servers?include_masters=1` receive up to 8 healthy peer Masters (PEX) merged into `masters.json`, so **as long as one Master survives, the mesh recovers automatically**.
3. **BEP-5 BitTorrent Mainline DHT Fallback (Zero Hardcoded Bootstraps)**:
   - Uses public BitTorrent Mainline DHT with the deterministic rendezvous key `SHA-1("ow-tracker:master:v1") = c668eafba6898d105a29557385554548a24532e9`.
   - When every Master in a player's `masters.json` is unreachable, the client queries public BT DHT for candidate `IP:13740` read-only discovery endpoints, verifies their Ed25519 `MasterDescriptor` signature, and immediately upgrades back to canonical `https://` Masters.
4. **Active OpenWatch Verification, Ed25519 Envelopes & Verified Badges**:
   - Every game server record and Master descriptor is wrapped in a byte-exact Ed25519 signed envelope (`ow-tracker-v1:server:` / `ow-tracker-v1:master:`), preventing tampering across multi-hop Gossip.
   - Each Master independently dials the announced OpenWatch server's native unauthenticated ports (TCP `13726` `DiscoverServerInfo` + TCP `13724` `GetLobbyStatus`) to verify protocol liveness, build version, and live player count, plus optional `--source-url` public reachability checks.
   - Masters support hot-reloading `trusted-keys.json` so communities can award `[V]` verified badges to audited server public keys while keeping open registration available.

### Components

| Binary | Role | Description |
| :--- | :--- | :--- |
| **`ow-master`** | Master Server node | Serves `/v1/*` API, built-in status page `/`, Master-to-Master Gossip, active OpenWatch probing, `trusted-keys.json` badges, and optional BEP-5 DHT announce + read-only discovery port |
| **`ow-announcer`** | External server registrar | Companion/Add-on for unmodified OpenWatch servers; auto-detects public IP via `/v1/myip`, sends multi-tracker heartbeats, and sends signed `withdraw` tombstones on stop |
| **`ow-sync`** | Player CLI sync tool | Maintains `masters.json`, runs Multi-Tracker + PEX + BEP-5 DHT rescue, directly probes local RTT/players, and exports native `OpenWatchLauncher.exe` `servers.json` (v1) |
| **`ow-browser`** | **Player-only Server Browser GUI** | Lightweight, distraction-free bilingual (EN / ZH) GUI (`127.0.0.1:13752`) built specifically for players: fetch live servers from Tracker/PEX/DHT, check local ping, and save or directly download `servers.json` next to `OpenWatchLauncher.exe` |
| **`ow-gui`** | Full desktop Web GUI | All-in-one bilingual (EN / ZH) GUI (`127.0.0.1:13750`) for operators & power users: browse & export servers, announce your own game server, or run an embedded Master node |

### External Resources Required (Not Included)

- **OpenWatch v1.0.8+ server / launcher** (obtained separately by the user)
- **Lawful compatible local game client** (required to play or build server data packs)
- **Go 1.24+** (only needed if building from source; prebuilt Windows/Linux binaries are published in GitHub Releases)
- **Optional: [OpenWatch-Console](https://github.com/AtmosFear0/openwatch-console)** for integrated web server administration

### Build from Source

```powershell
# Windows PowerShell (Windows + Linux amd64 cross-build)
.\build.ps1 -Linux
```

```bash
# Linux / macOS
for b in ow-master ow-announcer ow-sync ow-gui ow-browser; do
  CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "dist/$b" "./cmd/$b"
done
```

### Usage Scenarios (English)

#### Scenario 1: Paired with `OpenWatch-Console` (Recommended for Server Operators)
1. Place `ow-announcer.exe` (Windows) or `ow-announcer` (Linux) in `../OW-Tracker/dist/` or on `PATH` (or set its path in Console).
2. In `OpenWatch-Console` → **Overview** → **OW-Tracker Server Index Registration**, enter your Master URLs, display name, region, tags, and ensure `--source-url` is filled above.
3. Click **Save OW-Tracker Config** and **Test Master Connectivity** to confirm reachable Masters and PEX peers.
4. Enable **Auto-register with OW-Tracker when hosting publicly**: starting `host` automatically begins signed heartbeats once ready, and stopping the server sends a signed `withdraw`. Copy your server's Ed25519 public key from the panel to request a community Verified badge.

#### Scenario 2: Standalone Server Registration (Without Console)
- **Desktop GUI**: Run `Start-OW-Tracker-GUI.cmd` (or `./ow-gui`) → open **Announce Server** → fill fields and click **Start Announcing** (click **Stop & Withdraw** before shutting down).
- **OpenWatch Add-on**: Copy `addon/master-announcer/` + `ow-announcer.exe` into `<OpenWatch>/addons/master-announcer/`, edit `addon.json`, then run `openwatch.exe addons on master-announcer`.
- **Standalone CLI**:
  ```bash
  ./ow-announcer \
    --masters "https://master1.example.org,https://master2.example.org" \
    --name "My Community 6v6 Server" \
    --region ap-east \
    --tags "6v6,casual" \
    --max-players 24 \
    --source-url "https://github.com/yourname/your-openwatch-source"
  ```

#### Scenario 3: Player Discovery & Exporting to `OpenWatchLauncher.exe`
- **Player-Only Server Browser (`ow-browser`, Recommended for Players)**:
  1. Double-click `Start-Server-Browser.cmd` (or run `ow-browser.exe` / `./ow-browser`) — opens a clean bilingual player UI with zero server-hosting clutter.
  2. Add at least 1 community Tracker URL at the bottom (or click **DHT Rescue** to find live nodes via BitTorrent Mainline DHT automatically).
  3. Click **Refresh Server List** to view live servers, players, and real local ping.
  4. Click **Save servers.json** (or **Download**) and place `servers.json` in the **same folder as `OpenWatchLauncher.exe`**, then click **Refresh** inside `OpenWatchLauncher.exe` to join any server.
- **CLI (`ow-sync`)**:
  ```powershell
  .\ow-sync.exe --seeds "https://master1.example.org,https://master2.example.org" --out "C:\OpenWatch\build\servers.json"
  # Continuous 60s background sync
  .\ow-sync.exe --watch 60s --out "C:\OpenWatch\build\servers.json"
  # Emergency BEP-5 DHT rescue when all saved Masters are dead
  .\ow-sync.exe --force-dht --out "C:\OpenWatch\build\servers.json"
  ```

#### Scenario 4: Hosting a Community Master Server Node
- **Standard VPS with HTTPS (port 443 via Caddy)**:
  ```bash
  ./ow-master \
    --listen 127.0.0.1:13739 \
    --public-urls https://master.example.org \
    --name "Community Master" \
    --region ap-east \
    --data-dir /var/lib/ow-master \
    --trusted-keys /etc/ow-master/trusted-keys.json \
    --seeds https://another-master.example.org \
    --dht-enable --dht-http-listen :13740 --dht-announce-port 13740 --dht-udp-bind :13741
  ```
- **When public port 443 is blocked**:
  - **Custom-port HTTPS** (recommended): issue a cert via DNS-01 (`acme.sh` / Caddy DNS plugin), serve HTTPS on e.g. `:8443`, and set `--public-urls https://master.example.org:8443`.
  - **Cloudflare Tunnel**: tunnel `127.0.0.1:13739` to `https://master.example.org` (no inbound port needed; works out of the box with default `--trusted-proxies 127.0.0.1/32,::1/128`).
  - **Custom-port HTTP**: because all records are Ed25519-signed and contain zero player credentials, you can also run `--listen :13739 --public-urls http://<public-ip-or-ddns>:13739`.
- **Master Server Port Reference**:

| Port | Proto | Purpose | Inbound Public Firewall |
| :--- | :--- | :--- | :--- |
| **`443`** (or custom HTTPS/HTTP port) | TCP | Primary Master API (`/v1/*` & status page `/`) | **Required** |
| **`13740`** | TCP | Read-only DHT discovery (`/v1/info` & `/v1/peers` only) | **Only when `--dht-enable` is on** |
| **`13741`** | UDP | Outbound BEP-5 DHT announce socket | **Not required** (normal UDP egress only) |

#### Scenario 5: Local LAN Testing (`--allow-private`)
```powershell
.\ow-master.exe --listen 127.0.0.1:13739 --allow-private --name "Local Master A" --data-dir ./tmp-a
.\ow-master.exe --listen 127.0.0.1:13749 --allow-private --name "Local Master B" --seeds http://127.0.0.1:13739 --data-dir ./tmp-b
.\ow-announcer.exe --masters http://127.0.0.1:13739 --address 127.0.0.1:13726 --name "Local Test Server" --source-url http://127.0.0.1:13739/v1/info --allow-private
.\ow-sync.exe --seeds http://127.0.0.1:13749 --allow-private --dht=false --out ./tmp-servers.json
```

---

<a id="简体中文"></a>

## 简体中文

**OW-Tracker** 是面向 **OpenWatch v1.0.8+** 打造的**纯外置、零侵入、类 BitTorrent Tracker 去中心化游戏服务器索引工具集**，采用 **100% 纯 Go 标准库**编写（零外部依赖、零 CGo、Windows / Linux 单文件静态运行）。

无需修改原版 OpenWatch 服务端或 `OpenWatchLauncher.exe` 任何代码即可部署使用。

### 核心原理（四层抗失联架构）

完整协议规范见 [docs/RFC-0001.md](docs/RFC-0001.md)：

1. **Multi-Tracker（多备选 Master 容灾）**：游戏服启动时可并发向多个 Master 注册心跳；玩家维护分层 `masters.json` 节点池并发查询多个存活节点。
2. **PEX & 反熵 Gossip（节点互传与自动扩网）**：
   - Master 节点之间每 45 秒执行 `POST /v1/gossip/diff` 同步健康游戏服与邻居节点表。例如 Master A 只添加了 Master B 为种子邻居，而 B 认识 C / D / E，则 A 会自动学到 C / D / E 并持久化保存，哪怕之后 B 宕机，A 仍能通过 C / D / E 保持全网同步。
   - 玩家查询 `/v1/servers?include_masters=1` 时自动吸收最多 8 个健康 Master（PEX）写入本地 `masters.json`，实现“**只要列表里还有 1 个节点活着，全网就能自动长回来**”。
3. **BEP-5 BitTorrent Mainline DHT 兜底（零自建引导节点）**：
   - 复用公网 BitTorrent Mainline DHT，约定固定公开 Rendezvous 键：`SHA-1("ow-tracker:master:v1") = c668eafba6898d105a29557385554548a24532e9`。
   - 当玩家 `masters.json` 中所有 Master 全部不可达时，自动通过公网 BT DHT 查找存活 Master 的只读发现端口（默认 TCP `13740`），校验 Ed25519 签名后立即升级回规范 `https://` Master 网络。
4. **主动回拨验活 + Ed25519 防篡改 + 社区认证徽章**：
   - 所有游戏服记录与 Master 描述符均采用原始字节级 Ed25519 签名信封，多跳 Gossip 转发无法被篡改。
   - 每个 Master 收录新服前都会**独立主动回拨** OpenWatch 原生端口（TCP `13726` `DiscoverServerInfo` + TCP `13724` `GetLobbyStatus`）确认真实存活、版本号与在线人数，并可选核验 `--source-url` 公网可达。
   - 支持热加载 `trusted-keys.json`，社区运营者可为审核过的服主公钥签发 `[V]` 认证徽章，玩家可自由过滤「仅认证服」或查看全部公开服。

### 组件一览

| 程序 | 角色 | 说明 |
| :--- | :--- | :--- |
| **`ow-master`** | Master Server 节点 | 提供 `/v1/*` 协议 API、状态页 `/`、Master 间 Gossip、主动回拨验活、社区认证白名单与可选 BEP-5 DHT 宣告 |
| **`ow-announcer`** | 游戏服外置注册器 | 零侵入伴生工具（支持独立运行、OpenWatch Add-on 或 `OpenWatch-Console` 托管），自动探测公网 IP、多主服心跳与退出自动下线（`withdraw`） |
| **`ow-sync`** | 玩家端命令行同步器 | 维护 `masters.json`、Multi-Tracker + PEX + BEP-5 DHT 救援、本机直连测速，导出 `OpenWatchLauncher.exe` 原生 `servers.json` |
| **`ow-browser`** | **玩家专用服务器浏览器 GUI** | 专为普通玩家打造的极简中英双语图形工具（`127.0.0.1:13752`），无任何开服运维干扰：拉取 Tracker / PEX / DHT 服务器列表、测本机延迟、一键保存或直接下载 `servers.json` 放到 `OpenWatchLauncher.exe` 同目录即可游玩 |
| **`ow-gui`** | 全功能桌面 Web GUI | 面向服主与进阶用户的三合一双语界面（`127.0.0.1:13750`）：找服导出 + 注册我的游戏服 + 运行内置 Master 节点 |

### 所需外部资源（本仓库不包含）

- **OpenWatch `v1.0.8+` 服务端与启动器**（需自行获取）
- **合法游戏客户端**（游玩或制作服务端离线数据包所需）
- **Go `1.24+`**（仅从源码编译时需要；也可直接在 GitHub Releases 下载预编译压缩包）
- **可选：[OpenWatch-Console](https://github.com/AtmosFear0/openwatch-console)**（推荐与纯服务端控制台搭配使用）

### 不同场景使用方法（中文）

#### 场景 1：与 `OpenWatch-Console` 组合使用（推荐服主生产运维）
1. 将 `ow-announcer.exe`（Windows）或 `ow-announcer`（Linux）放在同级 `../OW-Tracker/dist/` 目录或加入 `PATH`（也可在面板中手动填写路径）。
2. 打开 `OpenWatch-Console` → **「服务端概览」** → **「OW-Tracker 服务器索引注册」** 面板，填写 Master 地址列表、展示名称、地区、标签，并确保上方已填写合规 `--source-url`。
3. 点击 **「保存 OW-Tracker 配置」** 与 **「检测 Master 连通性」** 验证 Master 在线与 PEX 备选数。
4. 开启 **「公网开服（host）时自动向 OW-Tracker 注册」**：开服就绪后自动开始心跳，关服或退出控制台时自动发送签名 `withdraw` 立刻下线；可一键复制面板中的 Ed25519 公钥向社区 Master 申请认证徽章。

#### 场景 2：服主独立使用（不装 Console）
- **桌面 GUI**：双击 `Start-OW-Tracker-GUI.cmd`（或运行 `./ow-gui`）→ 进入 **「注册我的服」** → 填表点击 **「开始注册并保持心跳」**。
- **OpenWatch Add-on**：将 `addon/master-announcer/` 与 `ow-announcer.exe` 复制到 `<OpenWatch>/addons/master-announcer/`，编辑 `addon.json` 后执行 `openwatch.exe addons on master-announcer`。
- **命令行伴生进程**：
  ```bash
  ./ow-announcer \
    --masters "https://master1.example.org,https://master2.example.org" \
    --name "My Community 6v6 Server" \
    --region ap-east \
    --tags "6v6,casual" \
    --max-players 24 \
    --source-url "https://github.com/yourname/your-openwatch-source"
  ```

#### 场景 3：玩家找服并导出给 `OpenWatchLauncher.exe`
- **玩家专用极简图形工具（`ow-browser`，最推荐普通玩家）**：
  1. 双击 `Start-Server-Browser.cmd`（或直接运行 `ow-browser.exe` / `./ow-browser`），界面清爽无开服配置干扰，内置中英双语三步指引；
  2. 在页面下方添加至少 1 个社区 Tracker 节点地址（若没有地址，直接点右上角 **「DHT 救援」** 自动从公网搜索）；
  3. 点击 **「刷新服务器列表」** 查看在线人数与本机真实延迟（点击任意地址可直接复制）；
  4. 点击 **「保存 servers.json」** 或 **「直接下载」**，**把 `servers.json` 放到 `OpenWatchLauncher.exe` 同级目录下**，打开启动器点 **Refresh** 即可直接看到并加入全部在线服务器。
- **命令行 `ow-sync`**：
  ```powershell
  .\ow-sync.exe --seeds "https://master1.example.org,https://master2.example.org" --out "C:\OpenWatch\build\servers.json"
  # 后台每 60 秒自动刷新
  .\ow-sync.exe --watch 60s --out "C:\OpenWatch\build\servers.json"
  # 所有已知 Master 全部失联时强制从 BEP-5 DHT 自救
  .\ow-sync.exe --force-dht --out "C:\OpenWatch\build\servers.json"
  ```

#### 场景 4：社区志愿者部署公网 Master Server 节点
- **标准 VPS 部署（443 + Caddy HTTPS）**：参考 [deploy/ow-master.service](deploy/ow-master.service) / [deploy/Caddyfile.example](deploy/Caddyfile.example) / [deploy/Dockerfile](deploy/Dockerfile) / [deploy/trusted-keys.example.json](deploy/trusted-keys.example.json)。
- **公网 443 不可用时的三种方案**：
  1. **非标端口 HTTPS（推荐）**：用 `acme.sh` / Caddy DNS-01 申请证书，监听如 `:8443` 反代到 `127.0.0.1:13739`，`--public-urls` 填 `https://master.example.org:8443`；
  2. **Cloudflare Tunnel**：用 `cloudflared` 映射本机 `127.0.0.1:13739` 到 `https://master.example.org`，免开入站端口且天然兼容默认 `--trusted-proxies`；
  3. **自定义端口纯 HTTP**：因全链路带 Ed25519 防篡改签名且无玩家私密凭据，也可直接开放 TCP `13739` 运行 `--listen :13739 --public-urls http://公网IP或DDNS:13739`。
- **端口放行说明**：主端口（`443` 或自定义 TCP）需放行；开启 `--dht-enable` 时需放行 **TCP `13740`**（只读发现端口）；**UDP `13741`** 仅用于主动出站宣告，**无需公网入站放行**。

#### 场景 5：本机局域网开发联调（`--allow-private`）
```powershell
.\ow-master.exe --listen 127.0.0.1:13739 --allow-private --name "Local Master A" --data-dir ./tmp-a
.\ow-master.exe --listen 127.0.0.1:13749 --allow-private --name "Local Master B" --seeds http://127.0.0.1:13739 --data-dir ./tmp-b
.\ow-announcer.exe --masters http://127.0.0.1:13739 --address 127.0.0.1:13726 --name "Local Test Server" --source-url http://127.0.0.1:13739/v1/info --allow-private
.\ow-sync.exe --seeds http://127.0.0.1:13749 --allow-private --dht=false --out ./tmp-servers.json
```

---

## License / 许可证

- Protocol Specification: [docs/RFC-0001.md](docs/RFC-0001.md)
- License: [MIT License](LICENSE)
