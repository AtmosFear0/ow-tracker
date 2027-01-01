const I18N = {
  zh: {
    tab_browse: "发现服务器",
    tab_announce: "注册我的服",
    tab_master: "运行 Master 节点",
    h_browse: "社区服务器目录",
    sub_browse: "通过多备选 Master、PEX 互传与 BEP-5 DHT 兜底发现存活服务器，并支持一键导出至启动器。",
    btn_sync: "刷新列表",
    btn_dht: "DHT 救援",
    ph_search: "按名称、地址、地区或标签筛选...",
    opt_all_regions: "全部地区",
    chk_verified: "仅认证服",
    chk_probe: "本机测速",
    ph_export: "servers.json 导出路径",
    btn_export: "导出 servers.json",
    col_name: "服务器名称",
    col_addr: "连接地址",
    col_region: "地区",
    col_players: "在线人数",
    col_rtt: "本机延迟",
    col_version: "版本",
    col_source: "源码公示",
    empty_servers: "暂无服务器，请添加 Master 节点并点击「刷新列表」或「DHT 救援」。",
    h_masters: "Master 备选节点池（masters.json）",
    ph_add_master: "https://master.example.org",
    chk_private: "允许内网",
    btn_add_master: "添加节点",
    h_announce: "注册我的 OpenWatch 服务端",
    sub_announce: "零侵入外置伴生注册：定期向多个 Master 发送 Ed25519 签名心跳，停止时自动发送下线通知。",
    lbl_server_id: "服务器身份 ID",
    lbl_server_pub: "Ed25519 公钥（提交给社区 Master 获取认证徽章）",
    btn_copy: "复制",
    f_masters: "Master Server 地址列表（逗号分隔多个备选地址）",
    f_name: "服务器展示名称",
    f_region: "地区代码",
    f_source: "对应源码公示地址（--source-url，必填）",
    f_address: "公网地址（留空则自动通过 /v1/myip 获取）",
    f_tags: "标签（逗号分隔，小写英文/数字）",
    f_desc: "服务器简介（可选，最多 160 字）",
    f_signon: "登录端口（TCP）",
    f_lobby: "大厅端口（TCP）",
    f_maxp: "最大人数提示（0=不限）",
    f_integrity: "完整性策略提示",
    f_local_chk: "注册前先探测本机 OpenWatch 存活",
    btn_ann_start: "开始注册并保持心跳",
    btn_ann_stop: "停止并下线（Withdraw）",
    h_ann_log: "注册心跳日志",
    h_master: "内置 Master Server 节点",
    sub_master: "一键启动对等 Master 节点，支持主动回拨验活、Gossip 邻居同步与 BEP-5 DHT 兜底宣告。",
    lbl_master_id: "Master ID",
    lbl_master_stats: "已验活服 / 健康邻居",
    lbl_master_pub: "Master Ed25519 公钥",
    m_listen: "本地监听地址",
    m_public: "对外公开地址（逗号分隔 HTTPS URL）",
    m_name: "节点名称",
    m_seeds: "种子邻居 Master（用于加入 Gossip 网格，逗号分隔）",
    m_dht_http: "DHT 只读发现端口（TCP）",
    m_dht_udp: "DHT 节点端口（UDP）",
    m_trusted: "社区认证公钥文件路径（trusted-keys.json，可选）",
    m_dht_en: "开启 BEP-5 Mainline DHT 宣告与只读发现端口",
    btn_mst_start: "启动 Master 节点",
    btn_mst_stop: "停止节点",
    h_mst_log: "Master 运行日志",
    running: "运行中",
    stopped: "未运行",
    empty_masters: "暂无 Master 节点。可在此手动添加，或点击上方「DHT 救援」从公网发现。",
    remove: "移除",
    source_link: "查看源码",
    copied: "已复制到剪贴板",
    toast_export_ok: "已导出 {count} 台服务器至 {path}，放到 OpenWatchLauncher.exe 同目录点 Refresh 即可。",
    toast_export_err: "导出失败",
    toast_master_added: "Master 节点已添加",
    toast_master_add_err: "添加失败",
    toast_ann_started: "已启动游戏服注册心跳",
    toast_ann_stopped: "已发送下线通知（Withdraw）并停止注册",
    toast_mst_started: "Master 节点已启动",
    toast_mst_stopped: "Master 节点已停止",
    toast_start_err: "启动失败",
  },
  en: {
    tab_browse: "Discover",
    tab_announce: "Announce Server",
    tab_master: "Run Master",
    h_browse: "Community Server Directory",
    sub_browse: "Discover live OpenWatch servers via Multi-Tracker, PEX peer sharing, and BEP-5 DHT fallback, and export directly to the launcher.",
    btn_sync: "Refresh List",
    btn_dht: "DHT Rescue",
    ph_search: "Filter by name, address, region, or tag...",
    opt_all_regions: "All regions",
    chk_verified: "Verified only",
    chk_probe: "Local RTT probe",
    ph_export: "Path to servers.json",
    btn_export: "Export servers.json",
    col_name: "Server Name",
    col_addr: "Address",
    col_region: "Region",
    col_players: "Players",
    col_rtt: "Local RTT",
    col_version: "Version",
    col_source: "Source",
    empty_servers: "No servers yet. Add a Master URL below and click Refresh List or DHT Rescue.",
    h_masters: "Master Node Pool (masters.json)",
    ph_add_master: "https://master.example.org",
    chk_private: "Allow private",
    btn_add_master: "Add Node",
    h_announce: "Announce My OpenWatch Server",
    sub_announce: "Zero-invasion companion announcer: sends signed Ed25519 heartbeats to multiple Masters and withdraws cleanly on stop.",
    lbl_server_id: "Server ID",
    lbl_server_pub: "Ed25519 Public Key (share with community Masters for a Verified badge)",
    btn_copy: "Copy",
    f_masters: "Master Server URLs (comma-separated)",
    f_name: "Server Display Name",
    f_region: "Region",
    f_source: "Corresponding Source URL (--source-url, required)",
    f_address: "Public Address (leave blank to auto-detect via /v1/myip)",
    f_tags: "Tags (comma-separated lowercase)",
    f_desc: "Short Description (optional, max 160 chars)",
    f_signon: "Sign-on Port (TCP)",
    f_lobby: "Lobby Port (TCP)",
    f_maxp: "Max Players Hint (0 = unspecified)",
    f_integrity: "Integrity Mode Hint",
    f_local_chk: "Verify local OpenWatch server before announcing",
    btn_ann_start: "Start Announcing",
    btn_ann_stop: "Stop & Withdraw",
    h_ann_log: "Announcer Log",
    h_master: "Embedded Master Server Node",
    sub_master: "Run a peer Master node with active OpenWatch verification, Gossip sync, and optional BEP-5 DHT fallback.",
    lbl_master_id: "Master ID",
    lbl_master_stats: "Verified Servers / Healthy Peers",
    lbl_master_pub: "Master Ed25519 Public Key",
    m_listen: "Local Listen Address",
    m_public: "Public URLs (comma-separated HTTPS)",
    m_name: "Node Name",
    m_seeds: "Seed Peer Masters (for Gossip mesh, comma-separated)",
    m_dht_http: "DHT Read-Only Port (TCP)",
    m_dht_udp: "DHT Node Port (UDP)",
    m_trusted: "Community Trusted Keys JSON (optional)",
    m_dht_en: "Enable BEP-5 Mainline DHT announce & read-only port",
    btn_mst_start: "Start Master Node",
    btn_mst_stop: "Stop Node",
    h_mst_log: "Master Node Log",
    running: "Running",
    stopped: "Stopped",
    empty_masters: "No Master nodes saved yet. Add one here or run DHT Rescue above.",
    remove: "Remove",
    source_link: "Source",
    copied: "Copied to clipboard",
    toast_export_ok: "Exported {count} server(s) to {path}. Place next to OpenWatchLauncher.exe and click Refresh.",
    toast_export_err: "Export failed",
    toast_master_added: "Master node added",
    toast_master_add_err: "Failed to add node",
    toast_ann_started: "Server announcer started",
    toast_ann_stopped: "Signed withdraw sent and announcer stopped",
    toast_mst_started: "Master node started",
    toast_mst_stopped: "Master node stopped",
    toast_start_err: "Failed to start",
  },
};

let lang = localStorage.getItem("ow-tracker-lang") || ((navigator.language || "").toLowerCase().startsWith("zh") ? "zh" : "en");
let state = { masters: [], servers: [], announcer: {}, master: {} };
let formHydrated = false;

const $ = (id) => document.getElementById(id);
const t = (k) => (I18N[lang] && I18N[lang][k]) || I18N.zh[k] || k;

function applyLang() {
  document.documentElement.lang = lang === "en" ? "en" : "zh-CN";
  $("langBtn").textContent = lang === "en" ? "中文" : "EN";
  document.querySelectorAll("[data-i18n]").forEach((el) => {
    const k = el.getAttribute("data-i18n");
    if (k && t(k)) el.textContent = t(k);
  });
  document.querySelectorAll("[data-i18n-ph]").forEach((el) => {
    const k = el.getAttribute("data-i18n-ph");
    if (k && t(k)) el.setAttribute("placeholder", t(k));
  });
  renderServers();
  renderMasters();
  renderRuntimeStatus();
}

function applySavedTheme() {
  const saved = localStorage.getItem("ow-tracker-theme");
  if (saved === "dark" || saved === "light") {
    document.documentElement.setAttribute("data-theme", saved);
  }
}

function toast(msg, kind = "info") {
  const region = $("toastRegion");
  const el = document.createElement("div");
  el.className = "toast " + kind;
  el.textContent = msg;
  region.appendChild(el);
  setTimeout(() => el.remove(), 3400);
}

async function apiGet(path) {
  const res = await fetch(path, { cache: "no-store" });
  return res.json();
}

async function apiPost(path, body) {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  });
  return res.json();
}

// Accessible tabs with keyboard navigation and until-found support
const tabs = Array.from(document.querySelectorAll('.tablist [role="tab"]'));
const panels = Array.from(document.querySelectorAll('[role="tabpanel"]'));

function selectTab(tab) {
  const targetId = tab.getAttribute("data-panel");
  tabs.forEach((btn) => {
    btn.setAttribute("aria-selected", btn === tab ? "true" : "false");
  });
  panels.forEach((p) => {
    if (p.id === targetId) {
      p.hidden = false;
    } else {
      p.hidden = "until-found";
    }
  });
}

tabs.forEach((tab, idx) => {
  tab.addEventListener("click", () => selectTab(tab));
  tab.addEventListener("keydown", (e) => {
    if (e.key === "ArrowRight") {
      const next = tabs[(idx + 1) % tabs.length];
      selectTab(next);
      next.focus();
    } else if (e.key === "ArrowLeft") {
      const prev = tabs[(idx - 1 + tabs.length) % tabs.length];
      selectTab(prev);
      prev.focus();
    }
  });
});

panels.forEach((p) => {
  p.addEventListener("beforematch", () => {
    const owner = tabs.find((btn) => btn.getAttribute("data-panel") === p.id);
    if (owner) selectTab(owner);
  });
});

function renderServers() {
  const tbody = $("serversBody");
  const q = ($("serverSearch").value || "").trim().toLowerCase();
  const region = ($("regionFilter").value || "").trim().toLowerCase();
  const verifiedOnly = $("verifiedOnlyChk").checked;

  const list = (state.servers || []).filter((s) => {
    if (verifiedOnly && !s.community_verified) return false;
    if (region && (s.region || "").toLowerCase() !== region) return false;
    if (q) {
      const hay = `${s.name} ${s.address} ${s.region} ${(s.tags || []).join(" ")} ${s.description || ""}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  tbody.replaceChildren();
  if (!list.length) {
    const tr = document.createElement("tr");
    const td = document.createElement("td");
    td.colSpan = 7;
    td.className = "empty-cell";
    td.textContent = t("empty_servers");
    tr.appendChild(td);
    tbody.appendChild(tr);
    return;
  }

  for (const s of list) {
    const tr = document.createElement("tr");

    const th = document.createElement("th");
    th.scope = "row";
    th.textContent = s.name;
    if (s.community_verified) {
      const v = document.createElement("span");
      v.className = "verified-mark";
      v.textContent = "✓ " + (s.community_label || "Verified");
      th.appendChild(v);
    }
    tr.appendChild(th);

    const tdAddr = document.createElement("td");
    tdAddr.setAttribute("data-label", t("col_addr"));
    const copyBtn = document.createElement("button");
    copyBtn.type = "button";
    copyBtn.className = "addr-btn";
    const code = document.createElement("code");
    code.textContent = s.address;
    copyBtn.appendChild(code);
    copyBtn.addEventListener("click", () => copyText(s.address));
    tdAddr.appendChild(copyBtn);
    tr.appendChild(tdAddr);

    const tdReg = document.createElement("td");
    tdReg.setAttribute("data-label", t("col_region"));
    tdReg.textContent = s.region || "global";
    tr.appendChild(tdReg);

    const tdPl = document.createElement("td");
    tdPl.setAttribute("data-label", t("col_players"));
    if (s.has_players) {
      tdPl.textContent = s.max_players > 0 ? `${s.players} / ${s.max_players}` : String(s.players);
    } else {
      tdPl.textContent = "-";
    }
    tr.appendChild(tdPl);

    const tdRtt = document.createElement("td");
    tdRtt.setAttribute("data-label", t("col_rtt"));
    tdRtt.textContent = s.local_probe_ok ? `${s.rtt_ms} ms` : (s.rtt_ms > 0 ? `~${s.rtt_ms} ms` : "-");
    tr.appendChild(tdRtt);

    const tdVer = document.createElement("td");
    tdVer.setAttribute("data-label", t("col_version"));
    tdVer.textContent = s.version || "-";
    tr.appendChild(tdVer);

    const tdSrc = document.createElement("td");
    tdSrc.setAttribute("data-label", t("col_source"));
    if (s.source_url) {
      const a = document.createElement("a");
      a.className = "src-link";
      a.href = s.source_url;
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      a.textContent = t("source_link");
      tdSrc.appendChild(a);
    } else {
      tdSrc.textContent = "-";
    }
    tr.appendChild(tdSrc);

    tbody.appendChild(tr);
  }
}

function renderMasters() {
  const wrap = $("mastersList");
  const list = state.masters || [];
  wrap.replaceChildren();
  if (!list.length) {
    const empty = document.createElement("div");
    empty.className = "master-row";
    empty.style.color = "var(--muted)";
    empty.textContent = t("empty_masters");
    wrap.appendChild(empty);
    return;
  }

  for (const m of list) {
    const row = document.createElement("div");
    row.className = "master-row";

    const left = document.createElement("div");
    const code = document.createElement("code");
    code.textContent = m.url;
    left.appendChild(code);

    const right = document.createElement("div");
    right.className = "master-meta";

    const src = document.createElement("span");
    src.textContent = m.source || "user";
    right.appendChild(src);

    const health = document.createElement("span");
    if (m.fail_count > 0) {
      health.className = "status-err";
      health.textContent = `fail ×${m.fail_count}`;
    } else if (m.last_ok > 0) {
      health.className = "status-ok";
      health.textContent = m.ewma_rtt_ms > 0 ? `${m.ewma_rtt_ms} ms` : "OK";
    } else {
      health.textContent = "pending";
    }
    right.appendChild(health);

    const rm = document.createElement("button");
    rm.type = "button";
    rm.className = "btn btn-sm";
    rm.textContent = t("remove");
    rm.addEventListener("click", async () => {
      const r = await apiPost("/api/masters/remove", { url: m.url });
      if (r.ok) {
        state.masters = r.masters || [];
        renderMasters();
      }
    });
    right.appendChild(rm);

    row.appendChild(left);
    row.appendChild(right);
    wrap.appendChild(row);
  }
}

function renderRuntimeStatus() {
  if (state.dht_info_hash) $("dhtHashCode").textContent = state.dht_info_hash;
  if (state.last_sync_at > 0) {
    const srvCnt = (state.servers || []).length;
    const mstTotal = (state.masters || []).length;
    const mstOk = state.last_sync_masters || 0;
    $("syncSummary").textContent = lang === "en"
      ? `Discovered ${srvCnt} server(s) from ${mstOk}/${mstTotal} Master(s).`
      : `已从 ${mstOk}/${mstTotal} 个 Master 发现 ${srvCnt} 台服务器。`;
  } else {
    $("syncSummary").textContent = t("sub_browse");
  }

  const ann = state.announcer || {};
  $("annServerId").textContent = ann.server_id || "-";
  $("annPubKey").textContent = ann.pub_key || "-";
  $("annStatusText").textContent = ann.running ? t("running") : t("stopped");
  $("annStatusText").className = "status-text" + (ann.running ? " running" : "");
  $("annStopBtn").disabled = !ann.running;
  $("annLogBox").textContent = (ann.logs && ann.logs.length) ? ann.logs.join("\n") : "...";

  const mst = state.master || {};
  $("mstId").textContent = mst.master_id || "-";
  $("mstPubKey").textContent = mst.pub_key || "-";
  $("mstStats").textContent = `${mst.verified_servers || 0} / ${mst.healthy_peers || 0}`;
  $("mstStatusText").textContent = mst.running ? t("running") : t("stopped");
  $("mstStatusText").className = "status-text" + (mst.running ? " running" : "");
  $("mstStopBtn").disabled = !mst.running;
  $("mstLogBox").textContent = (mst.logs && mst.logs.length) ? mst.logs.join("\n") : "...";

  if (!formHydrated) {
    formHydrated = true;
    if (state.default_export_out) $("exportPath").value = state.default_export_out;
    $("syncAllowPrivateChk").checked = !!state.allow_private;
    $("annAllowPrivate").checked = !!state.allow_private;
    $("mstAllowPrivate").checked = !!state.allow_private;
    if (ann.config) {
      if (ann.config.masters) $("annMasters").value = ann.config.masters;
      if (ann.config.name) $("annName").value = ann.config.name;
      if (ann.config.region) $("annRegion").value = ann.config.region;
      if (ann.config.source_url) $("annSourceUrl").value = ann.config.source_url;
    }
    if (mst.config) {
      if (mst.config.listen) $("mstListen").value = mst.config.listen;
      if (mst.config.name) $("mstName").value = mst.config.name;
      if (mst.config.region) $("mstRegion").value = mst.config.region;
    }
  }
}

async function copyText(str) {
  if (!str || str === "-") return;
  try {
    await navigator.clipboard.writeText(str);
    toast(t("copied"), "ok");
  } catch {
    toast(str, "info");
  }
}

async function refreshState() {
  try {
    const r = await apiGet("/api/state");
    if (r.ok) {
      state = r;
      renderServers();
      renderMasters();
      renderRuntimeStatus();
    }
  } catch {}
}

async function runSync(forceDHT) {
  const btn = forceDHT ? $("dhtRescueBtn") : $("syncBtn");
  btn.disabled = true;
  try {
    const r = await apiPost("/api/sync", {
      force_dht: forceDHT,
      use_dht: true,
      direct_probe: $("directProbeChk").checked,
      verified_only: $("verifiedOnlyChk").checked,
      region: $("regionFilter").value,
      allow_private: $("syncAllowPrivateChk").checked,
    });
    if (r.ok) {
      state.masters = r.masters || [];
      state.servers = r.servers || [];
      state.last_sync_at = r.last_sync_at || Math.floor(Date.now() / 1000);
      state.last_sync_masters = r.ok_masters || 0;
      state.last_sync_summary = r.summary || "";
      renderServers();
      renderMasters();
      renderRuntimeStatus();
      toast($("syncSummary").textContent, "ok");
    } else {
      toast(r.error || "Sync failed", "err");
    }
  } finally {
    btn.disabled = false;
  }
}

$("syncBtn").addEventListener("click", () => runSync(false));
$("dhtRescueBtn").addEventListener("click", () => runSync(true));
$("serverSearch").addEventListener("input", renderServers);
$("regionFilter").addEventListener("change", renderServers);
$("verifiedOnlyChk").addEventListener("change", renderServers);

$("exportBtn").addEventListener("click", async () => {
  const r = await apiPost("/api/export", { path: $("exportPath").value });
  if (r.ok) toast(t("toast_export_ok").replace("{count}", r.count).replace("{path}", r.path), "ok");
  else toast(r.error || t("toast_export_err"), "err");
});

$("addMasterForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const r = await apiPost("/api/masters/add", {
    url: $("newMasterUrl").value,
    source: "user",
    allow_private: $("syncAllowPrivateChk").checked,
  });
  if (r.ok) {
    $("newMasterUrl").value = "";
    state.masters = r.masters || [];
    renderMasters();
    toast(t("toast_master_added"), "ok");
  } else {
    toast(r.error || t("toast_master_add_err"), "err");
  }
});

$("copyAnnKeyBtn").addEventListener("click", () => copyText($("annPubKey").textContent));
$("copyMstKeyBtn").addEventListener("click", () => copyText($("mstPubKey").textContent));

$("announceForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const r = await apiPost("/api/announcer/start", {
    masters: $("annMasters").value,
    address: $("annAddress").value,
    signon_port: Number($("annSignOnPort").value) || 13726,
    lobby_port: Number($("annLobbyPort").value) || 13724,
    game_port: 13730,
    name: $("annName").value,
    region: $("annRegion").value,
    description: $("annDesc").value,
    tags: $("annTags").value,
    max_players: Number($("annMaxPlayers").value) || 0,
    source_url: $("annSourceUrl").value,
    integrity_mode: $("annIntegrity").value,
    local_check: $("annLocalCheck").checked,
    allow_private: $("annAllowPrivate").checked,
  });
  if (r.ok) {
    toast(t("toast_ann_started"), "ok");
    await refreshState();
  } else {
    toast(r.error || t("toast_start_err"), "err");
  }
});

$("annStopBtn").addEventListener("click", async () => {
  const r = await apiPost("/api/announcer/stop", {});
  if (r.ok) {
    toast(t("toast_ann_stopped"), "ok");
    await refreshState();
  }
});

$("masterForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const r = await apiPost("/api/master/start", {
    listen: $("mstListen").value,
    public_urls: $("mstPublicUrls").value,
    name: $("mstName").value,
    region: $("mstRegion").value,
    seeds: $("mstSeeds").value,
    trusted_keys: $("mstTrustedKeys").value,
    dht_enable: $("mstDhtEnable").checked,
    dht_http_port: Number($("mstDhtHttp").value) || 13740,
    dht_udp_port: Number($("mstDhtUdp").value) || 13741,
    allow_private: $("mstAllowPrivate").checked,
  });
  if (r.ok) {
    toast(t("toast_mst_started"), "ok");
    await refreshState();
  } else {
    toast(r.error || t("toast_start_err"), "err");
  }
});

$("mstStopBtn").addEventListener("click", async () => {
  const r = await apiPost("/api/master/stop", {});
  if (r.ok) {
    toast(t("toast_mst_stopped"), "ok");
    await refreshState();
  }
});

$("langBtn").addEventListener("click", () => {
  lang = lang === "en" ? "zh" : "en";
  localStorage.setItem("ow-tracker-lang", lang);
  applyLang();
});

$("themeBtn").addEventListener("click", () => {
  const cur = document.documentElement.getAttribute("data-theme");
  const isDarkNow = cur === "dark" || (!cur && matchMedia("(prefers-color-scheme: dark)").matches);
  const next = isDarkNow ? "light" : "dark";
  document.documentElement.setAttribute("data-theme", next);
  localStorage.setItem("ow-tracker-theme", next);
});

applySavedTheme();
applyLang();
refreshState();
setInterval(() => {
  if (state.announcer?.running || state.master?.running) refreshState();
}, 3000);
