const I18N = {
  zh: {
    brand: "OW-Tracker 服务器浏览器",
    h_title: "在线社区服务器列表",
    sub_default: "获取 Tracker 列表中的存活服务器，一键导出 servers.json 放入 OpenWatchLauncher.exe 同目录即可游玩。",
    btn_sync: "刷新服务器列表",
    btn_dht: "DHT 救援",
    guide_title: "快速使用说明",
    guide_step1: "在下方添加至少 1 个社区 Tracker 节点地址（若没有地址，可直接点击右上角「DHT 救援」从公网发现）。",
    guide_step2: "点击「刷新服务器列表」自动拉取最新服务器并测试本机真实延迟（点击任意地址可直接复制）。",
    guide_step3: "点击「保存 servers.json」或「直接下载」，将生成的 servers.json 放到 OpenWatchLauncher.exe 同级目录下，打开启动器点 Refresh 即可显示全部服务器。",
    lbl_toolbar: "筛选与导出",
    lbl_search: "搜索服务器",
    ph_search: "按名称、地址、地区或标签筛选...",
    lbl_region: "按地区筛选",
    opt_all_regions: "全部地区",
    chk_verified: "仅认证服",
    chk_probe: "本机测速",
    lbl_export: "导出路径",
    ph_export: "OpenWatchLauncher.exe 同目录下的 servers.json 路径",
    btn_export: "保存 servers.json",
    btn_download: "直接下载",
    caption_servers: "已发现的 OpenWatch 服务器列表",
    col_name: "服务器名称",
    col_addr: "连接地址",
    col_region: "地区",
    col_players: "在线人数",
    col_rtt: "本机延迟",
    col_version: "版本",
    col_source: "源码公示",
    empty_servers: "暂无服务器，请先在下方添加 Tracker 节点并点击「刷新服务器列表」或「DHT 救援」。",
    h_masters: "我的 Tracker 备选节点（masters.json）",
    dht_prefix: "只要列表中有 1 个节点存活即可自动发现更多节点 · BEP-5 DHT:",
    lbl_add_master: "添加 Tracker 地址",
    ph_add_master: "https://tracker.example.org",
    chk_private: "允许局域网",
    btn_add_master: "添加节点",
    empty_masters: "暂无 Tracker 节点。可在此添加社区节点地址，或点击上方「DHT 救援」自动搜索。",
    remove: "移除",
    source_link: "查看源码",
    copied: "已复制连接地址",
    added_master: "Tracker 节点已添加",
    removed_master: "Tracker 节点已移除",
    add_failed: "添加失败",
    sync_failed: "同步失败",
    export_ok: "已导出 {count} 台服务器至 {path}，请放到 OpenWatchLauncher.exe 同目录并在启动器中点击 Refresh。",
    export_failed: "导出失败",
    sync_summary: "已从 {ok}/{total} 个 Tracker 节点发现 {count} 台在线服务器。",
    sync_summary_dht: "已从 {ok}/{total} 个 Tracker 节点发现 {count} 台在线服务器（BEP-5 DHT 发现 {dht} 个节点）。",
    pending: "待检测",
    fail_prefix: "失败 ×",
  },
  en: {
    brand: "OW-Tracker Server Browser",
    h_title: "Live Community Server List",
    sub_default: "Fetch live OpenWatch servers from Tracker nodes and export servers.json next to OpenWatchLauncher.exe to play.",
    btn_sync: "Refresh Server List",
    btn_dht: "DHT Rescue",
    guide_title: "Quick Start Guide",
    guide_step1: "Add at least 1 community Tracker URL below (or click DHT Rescue at top-right to discover live nodes via BitTorrent Mainline DHT).",
    guide_step2: "Click Refresh Server List to fetch online servers and measure your real local ping (click any address to copy it).",
    guide_step3: "Click Save servers.json or Download, place the exported servers.json in the same folder as OpenWatchLauncher.exe, and click Refresh in the launcher.",
    lbl_toolbar: "Filter and export",
    lbl_search: "Search servers",
    ph_search: "Filter by name, address, region, or tag...",
    lbl_region: "Filter by region",
    opt_all_regions: "All regions",
    chk_verified: "Verified only",
    chk_probe: "Local ping",
    lbl_export: "Export path",
    ph_export: "Path to servers.json next to OpenWatchLauncher.exe",
    btn_export: "Save servers.json",
    btn_download: "Download",
    caption_servers: "Discovered OpenWatch servers",
    col_name: "Server Name",
    col_addr: "Address",
    col_region: "Region",
    col_players: "Players",
    col_rtt: "Local Ping",
    col_version: "Version",
    col_source: "Source",
    empty_servers: "No servers yet. Add a Tracker URL below and click Refresh Server List or DHT Rescue.",
    h_masters: "My Tracker Node Pool (masters.json)",
    dht_prefix: "As long as 1 node stays alive, more nodes are discovered automatically · BEP-5 DHT:",
    lbl_add_master: "Add Tracker URL",
    ph_add_master: "https://tracker.example.org",
    chk_private: "Allow LAN",
    btn_add_master: "Add Node",
    empty_masters: "No Tracker nodes saved yet. Add a community URL here or click DHT Rescue above.",
    remove: "Remove",
    source_link: "Source",
    copied: "Address copied to clipboard",
    added_master: "Tracker node added",
    removed_master: "Tracker node removed",
    add_failed: "Failed to add node",
    sync_failed: "Sync failed",
    export_ok: "Exported {count} server(s) to {path}. Place it next to OpenWatchLauncher.exe and click Refresh.",
    export_failed: "Export failed",
    sync_summary: "Discovered {count} live server(s) from {ok}/{total} Tracker node(s).",
    sync_summary_dht: "Discovered {count} live server(s) from {ok}/{total} Tracker node(s) (BEP-5 DHT found {dht}).",
    pending: "pending",
    fail_prefix: "fail ×",
  },
};

let lang = localStorage.getItem("ow-browser-lang") || ((navigator.language || "").toLowerCase().startsWith("zh") ? "zh" : "en");
let state = { masters: [], servers: [], last_sync_at: 0, last_sync_masters: 0, last_dht_ran: false, last_dht_found: 0 };
let hydrated = false;

const $ = (id) => document.getElementById(id);
function t(key, vars = {}) {
  let str = (I18N[lang] && I18N[lang][key]) || I18N.en[key] || key;
  for (const [k, v] of Object.entries(vars)) {
    str = str.replaceAll(`{${k}}`, String(v));
  }
  return str;
}

function applyLang() {
  document.documentElement.lang = lang === "en" ? "en" : "zh-CN";
  document.title = t("brand");
  $("langBtn").textContent = lang === "en" ? "中文" : "EN";
  document.querySelectorAll("[data-i18n]").forEach((el) => {
    const k = el.getAttribute("data-i18n");
    if (k) el.textContent = t(k);
  });
  document.querySelectorAll("[data-i18n-ph]").forEach((el) => {
    const k = el.getAttribute("data-i18n-ph");
    if (k) el.setAttribute("placeholder", t(k));
  });
  document.querySelectorAll("[data-i18n-aria]").forEach((el) => {
    const k = el.getAttribute("data-i18n-aria");
    if (k) el.setAttribute("aria-label", t(k));
  });
  renderSummary();
  renderServers();
  renderMasters();
}

function applySavedTheme() {
  const saved = localStorage.getItem("ow-browser-theme");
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
  setTimeout(() => el.remove(), 3800);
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

function renderSummary() {
  if (state.dht_info_hash) $("dhtHashCode").textContent = state.dht_info_hash;
  if (state.last_sync_at > 0) {
    const vars = {
      count: (state.servers || []).length,
      ok: state.last_sync_masters || 0,
      total: (state.masters || []).length,
      dht: state.last_dht_found || 0,
    };
    $("syncSummary").textContent = state.last_dht_ran ? t("sync_summary_dht", vars) : t("sync_summary", vars);
  } else {
    $("syncSummary").textContent = t("sub_default");
  }
}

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
    copyBtn.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(s.address);
        toast(`${t("copied")}: ${s.address}`, "ok");
      } catch {
        toast(s.address, "info");
      }
    });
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
      health.textContent = `${t("fail_prefix")}${m.fail_count}`;
    } else if (m.last_ok > 0) {
      health.className = "status-ok";
      health.textContent = m.ewma_rtt_ms > 0 ? `${m.ewma_rtt_ms} ms` : "OK";
    } else {
      health.textContent = t("pending");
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
        toast(t("removed_master"), "ok");
      }
    });
    right.appendChild(rm);

    row.appendChild(left);
    row.appendChild(right);
    wrap.appendChild(row);
  }
}

async function loadState() {
  try {
    const r = await apiGet("/api/state");
    if (r.ok) {
      state = r;
      if (!hydrated) {
        hydrated = true;
        if (r.default_export_out) $("exportPath").value = r.default_export_out;
        $("allowPrivateChk").checked = !!r.allow_private;
      }
      renderSummary();
      renderServers();
      renderMasters();
    }
  } catch {}
}

async function runSync(forceDHT) {
  const btn = forceDHT ? $("dhtBtn") : $("syncBtn");
  btn.disabled = true;
  try {
    const r = await apiPost("/api/sync", {
      force_dht: forceDHT,
      use_dht: true,
      direct_probe: $("directProbeChk").checked,
      verified_only: $("verifiedOnlyChk").checked,
      region: $("regionFilter").value,
      allow_private: $("allowPrivateChk").checked,
    });
    if (r.ok) {
      state.masters = r.masters || [];
      state.servers = r.servers || [];
      state.last_sync_at = r.last_sync_at || Math.floor(Date.now() / 1000);
      state.last_sync_masters = r.ok_masters || 0;
      state.last_dht_ran = !!r.dht_ran;
      state.last_dht_found = r.dht_found || 0;
      renderSummary();
      renderServers();
      renderMasters();
      toast($("syncSummary").textContent, "ok");
    } else {
      toast(`${t("sync_failed")}: ${r.error || ""}`, "err");
    }
  } finally {
    btn.disabled = false;
  }
}

$("syncBtn").addEventListener("click", () => runSync(false));
$("dhtBtn").addEventListener("click", () => runSync(true));
$("serverSearch").addEventListener("input", renderServers);
$("regionFilter").addEventListener("change", renderServers);
$("verifiedOnlyChk").addEventListener("change", renderServers);

$("exportBtn").addEventListener("click", async () => {
  const r = await apiPost("/api/export", { path: $("exportPath").value });
  if (r.ok) toast(t("export_ok", { count: r.count, path: r.path }), "ok");
  else toast(`${t("export_failed")}: ${r.error || ""}`, "err");
});

$("addMasterForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const r = await apiPost("/api/masters/add", {
    url: $("newMasterUrl").value,
    allow_private: $("allowPrivateChk").checked,
  });
  if (r.ok) {
    $("newMasterUrl").value = "";
    state.masters = r.masters || [];
    renderMasters();
    toast(t("added_master"), "ok");
  } else {
    toast(`${t("add_failed")}: ${r.error || ""}`, "err");
  }
});

$("langBtn").addEventListener("click", () => {
  lang = lang === "en" ? "zh" : "en";
  localStorage.setItem("ow-browser-lang", lang);
  applyLang();
});

$("themeBtn").addEventListener("click", () => {
  const cur = document.documentElement.getAttribute("data-theme");
  const isDarkNow = cur === "dark" || (!cur && matchMedia("(prefers-color-scheme: dark)").matches);
  const next = isDarkNow ? "light" : "dark";
  document.documentElement.setAttribute("data-theme", next);
  localStorage.setItem("ow-browser-theme", next);
});

applySavedTheme();
applyLang();
loadState();
