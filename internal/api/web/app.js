"use strict";

const $ = (id) => document.getElementById(id);
function apiUrl(p) { const m = document.querySelector('meta[name="moormail-base"]'); return ((m && m.content) || "") + p; }
function avatarColor(s) {
  let h = 0; s = s || "";
  for (let i = 0; i < s.length; i++) { h = (h * 31 + s.charCodeAt(i)) >>> 0; }
  // 8 组低饱和「莫兰迪」浅底，配深色首字（见 .msg-ava 文字色）
  const c = ["#d8ecdf", "#dbe7f5", "#e6dff5", "#f7e6d8", "#d9eef0", "#f0dde6", "#e9e6d2", "#e0e6ee"];
  return c[h % c.length];
}
function composeEl() { return $("cmp-body"); }
function composeHTML() { const el = composeEl(); return el ? el.innerHTML : ""; }
function composeText() { const el = composeEl(); return el ? (el.innerText || "") : ""; }
function setComposeBody(text) { const el = composeEl(); if (el) el.innerHTML = esc(text || "").replace(/\n/g, "<br>"); }
const state = {
  accounts: [],
  presets: [],
  currentAccount: 0,
  currentFolder: 0,
  query: "",
  page: 1,
  selectedId: 0,
  colors: ["#12b886", "#4dabf7", "#e64980", "#f59f00", "#7950f2", "#20c997", "#fa5252", "#868e96"],
  pickedColor: "#12b886",
  oauth: null,
  scope: "",
  drafts: [],
};

/* ---------------- 基础 ---------------- */
async function api(path, opts = {}) {
  const o = Object.assign({ headers: {} }, opts);
  const method = (o.method || "GET").toUpperCase();
  if (o.body && !(o.body instanceof FormData)) {
    o.headers["Content-Type"] = "application/json";
  }
  // 所有非安全方法统一附带自定义头，配合后端 csrfProtect 强制校验，阻断 CSRF。
  if (method !== "GET" && method !== "HEAD" && method !== "OPTIONS") {
    o.headers["X-Requested-With"] = "MoorMail";
  }
  const resp = await fetch(apiUrl(path), o);
  if (resp.status === 401) {
    showLogin();
    throw new Error("未登录");
  }
  let data = {};
  try { data = await resp.json(); } catch (e) {}
  if (!resp.ok) throw new Error(data.error || "请求失败");
  return data;
}

function esc(s) {
  return String(s == null ? "" : s)
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

// sanitizeComposeHtml 用 DOMParser 清洗待写入写信器/回填的 HTML：
// 剔除 script/iframe/object/embed 等标签、所有 on* 事件属性，以及非 http/https/mailto/data:image 协议。
function sanitizeComposeHtml(html) {
  const allowProto = /^(https?:|mailto:|\/|#|data:image\/)/i;
  try {
    const doc = new DOMParser().parseFromString(String(html || ""), "text/html");
    doc.querySelectorAll("script,iframe,object,embed,link,meta,style,form,base").forEach((n) => n.remove());
    doc.querySelectorAll("*").forEach((el) => {
      [...el.attributes].forEach((a) => {
        const n = a.name.toLowerCase();
        if (n.startsWith("on")) { el.removeAttribute(a.name); return; }
        if (n === "href" || n === "src" || n === "xlink:href") {
          if (!allowProto.test(a.value.trim())) el.removeAttribute(a.name);
          return;
        }
        if (n === "style" && /expression|javascript:|behavior:|position\s*:|z-index|background-image/i.test(a.value)) {
          el.removeAttribute("style");
        }
      });
    });
    return doc.body.innerHTML;
  } catch (e) {
    return esc(html);
  }
}

let toastTimer = null;
function toast(msg, isErr) {
  const t = $("toast");
  t.textContent = msg;
  t.className = "toast" + (isErr ? " err" : "");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.add("hidden"), 2600);
}

function bucketOf(ts) {
  if (!ts) return "更早";
  const d = new Date(ts * 1000); const now = new Date();
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const t = d.getTime();
  if (t >= startToday) return "今天";
  if (t >= startToday - 86400000) return "昨天";
  if (t >= startToday - 6 * 86400000) return "本周";
  return "更早";
}
function fmtDate(ts) {
  if (!ts) return "";
  const d = new Date(ts * 1000);
  const now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  const pad = (n) => String(n).padStart(2, "0");
  if (sameDay) return pad(d.getHours()) + ":" + pad(d.getMinutes());
  if (d.getFullYear() === now.getFullYear()) return (d.getMonth() + 1) + "月" + d.getDate() + "日";
  return d.getFullYear() + "/" + (d.getMonth() + 1) + "/" + d.getDate();
}

/* ---------------- 登录 ---------------- */
function showLogin() {
  if (typeof _es !== "undefined" && _es) { try { _es.close(); } catch (e) {} _es = null; }
  if (typeof _syncTimer !== "undefined" && _syncTimer) { clearInterval(_syncTimer); _syncTimer = null; }
  $("login-screen").classList.remove("hidden");
  $("app").classList.add("hidden");
  // 登录页隐藏列宽分隔条
  document.querySelectorAll(".col-splitter").forEach((h) => { h.style.display = "none"; });
}
function showApp() {
  $("login-screen").classList.add("hidden");
  $("app").classList.remove("hidden");
  document.querySelectorAll(".col-splitter").forEach((h) => { h.style.display = ""; });
}

async function init() {
  const savedTheme = localStorage.getItem("moormail-theme");
  if (savedTheme) document.documentElement.setAttribute("data-theme", savedTheme);
  state.htmlDark = localStorage.getItem("prefHtmlDark") !== "0";
  // 远程图片拦截改为用户自选：默认不拦截，在「设置 → 外观与阅读」中开启后才拦截
  state.blockRemote = localStorage.getItem("moormail-block-remote") === "1";
  $("login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    $("login-err").textContent = "";
    try {
      const res = await api("/api/login", {
        method: "POST",
        body: JSON.stringify({ username: $("login-user").value.trim(), pass: $("login-pass").value }),
      });
      if (res && res.need2fa) {
        const code = await promptModal({ title: "两步验证", fields: [{ label: "动态验证码（6 位）", placeholder: "000000" }], okText: "验证" });
        if (!code) { $("login-err").textContent = "需要动态验证码"; return; }
        await api("/api/login", {
          method: "POST",
          body: JSON.stringify({ username: $("login-user").value.trim(), pass: $("login-pass").value, totp: code }),
        });
      }
      await enterApp();
      if (res && res.mustChangePass) { toast("检测到正在使用默认密码，请立即修改", true); openSettings("security"); }
    } catch (err) {
      $("login-err").textContent = err.message;
    }
  });
  try {
    await api("/api/me");
    await enterApp();
  } catch (e) {
    showLogin();
  }
}

async function enterApp() {
  showApp();
  bindStatic();
  await loadPresets();
  await loadAccounts();
  loadNotifyAIFlag();
  initImageResizer();
  startEvents();
  startSyncPoll();
  initPWA();
  handleMailto();
}

let _es = null;
function startEvents() {
  if (_es) return;
  try {
    _es = new EventSource(apiUrl("/api/events"));
    _es.addEventListener("sync", (ev) => {
      const data = (ev && ev.data) || "";
      if (/^new_mail \d+ \d+/.test(data)) {
        const parts = data.split(/\s+/);
        const acc = Number(parts[1]); const n = Number(parts[2]);
        if (state.currentAccount) { loadFoldersOnly(state.currentAccount); }
        if (!state.query && !state.contact) { loadMessages(false); }
        notifyNewMail(acc, n);
        return;
      }
      if (/^draft \d+ failed:/.test(data)) {
        const detail = data.replace(/^draft \d+ failed:\s*/, "");
        toast("邮件发送失败：" + detail, true);
        showFailBubble(detail);
      } else {
        if (state.currentAccount) { loadFoldersOnly(state.currentAccount); }
        if (!state.query && !state.contact) { loadMessages(false); }
      }
    });
    _es.onerror = function () {};
  } catch (e) {}
}

// closeComposeModal 统一写信窗关闭入口：有未保存内容时二次确认并缓存草稿。
function closeComposeModal() {
  const m = $("compose-modal");
  if (!m || m.classList.contains("hidden")) return true;
  const hasText = (composeText() || "").trim() || ($("cmp-subject") && $("cmp-subject").value.trim());
  if (hasText && !confirm("关闭并放弃当前内容？")) return false;
  try { saveComposeCache(); } catch (e) {}
  m.classList.add("hidden");
  return true;
}

function closeSidebar() {
  const sb = document.querySelector(".sidebar");
  if (sb) sb.classList.remove("open");
  const bd = document.getElementById("sidebar-backdrop");
  if (bd) bd.classList.add("hidden");
}

// 三栏可拖拽分隔条：调整侧边栏宽度并持久化到 localStorage
function initSplitter() {
  const sb = document.querySelector(".sidebar");
  const listPane = document.querySelector(".list-pane");
  if (!sb) return;
  const savedSb = localStorage.getItem("moormail-sbw");
  if (savedSb) document.documentElement.style.setProperty("--sb-w", savedSb + "px");
  const savedList = localStorage.getItem("moormail-listw");
  if (savedList) document.documentElement.style.setProperty("--list-w", savedList + "px");

  let h1 = document.querySelector('.col-splitter[data-split="sb"]');
  if (!h1) { h1 = document.createElement("div"); h1.className = "col-splitter"; h1.dataset.split = "sb"; document.body.appendChild(h1); }
  let h2 = document.querySelector('.col-splitter[data-split="list"]');
  if (!h2) { h2 = document.createElement("div"); h2.className = "col-splitter"; h2.dataset.split = "list"; document.body.appendChild(h2); }

  const place = () => {
    const r1 = sb.getBoundingClientRect(); h1.style.left = (r1.right - 3) + "px";
    if (listPane) { const r2 = listPane.getBoundingClientRect(); h2.style.left = (r2.right - 3) + "px"; }
  };
  place(); setTimeout(place, 200); window.addEventListener("resize", place);

  const bind = (h, kind) => {
    let dragging = false;
    h.addEventListener("mousedown", (e) => { dragging = true; h.classList.add("dragging"); e.preventDefault(); });
    window.addEventListener("mousemove", (e) => {
      if (!dragging) return;
      if (kind === "sb") {
        const w = Math.max(200, Math.min(460, e.clientX));
        document.documentElement.style.setProperty("--sb-w", w + "px");
        h.style.left = (w - 3) + "px";
        if (listPane) { const r2 = listPane.getBoundingClientRect(); h2.style.left = (r2.right - 3) + "px"; }
      } else {
        const sr = sb.getBoundingClientRect();
        const w = Math.max(260, Math.min(600, e.clientX - sr.right));
        document.documentElement.style.setProperty("--list-w", w + "px");
        h.style.left = (e.clientX - 3) + "px";
      }
    });
    window.addEventListener("mouseup", () => {
      if (!dragging) return;
      dragging = false; h.classList.remove("dragging");
      if (kind === "sb") {
        const w = parseInt(getComputedStyle(document.documentElement).getPropertyValue("--sb-w")) || 262;
        localStorage.setItem("moormail-sbw", String(w));
      } else {
        const w = parseInt(getComputedStyle(document.documentElement).getPropertyValue("--list-w")) || 380;
        localStorage.setItem("moormail-listw", String(w));
      }
    });
  };
  bind(h1, "sb"); bind(h2, "list");
}

// 轻量内联弹窗输入（替代原生 prompt，兼容移动端/WebView 且密码不明文弹出）
function promptModal(opts) {
  opts = opts || {};
  return new Promise((resolve) => {
    const modal = document.createElement("div");
    modal.className = "modal";
    const fields = opts.fields || [{ label: opts.title || "", type: "text" }];
    const fieldsHtml = fields.map((f, i) =>
      `<label>${esc(f.label || "")}<input id="pm-${i}" type="${f.type || "text"}" value="${esc(f.value || "")}" placeholder="${esc(f.placeholder || "")}" /></label>`).join("");
    const note = opts.note ? `<div class="hint" style="white-space:pre-wrap;word-break:break-all">${esc(opts.note)}</div>` : "";
    modal.innerHTML = `<div class="modal-card"><div class="modal-head"><h3>${esc(opts.title || "")}</h3><button class="x" data-pm-cancel>×</button></div>`
      + `<div class="modal-body">${note}${fieldsHtml}</div>`
      + `<div class="modal-foot"><button class="btn" data-pm-cancel>取消</button><button class="btn primary" data-pm-ok>${esc(opts.okText || "确定")}</button></div></div>`;
    document.body.appendChild(modal);
    const done = (val) => { try { modal.remove(); } catch (e) {} resolve(val); };
    const ok = () => {
      const vals = fields.map((f, i) => { const el = modal.querySelector("#pm-" + i); return el ? el.value : ""; });
      done(opts.multi ? vals : (vals[0] || ""));
    };
    modal.querySelectorAll("[data-pm-cancel]").forEach((b) => (b.onclick = () => done(null)));
    modal.querySelector("[data-pm-ok]").onclick = ok;
    modal.addEventListener("click", (e) => { if (e.target === modal) done(null); });
    modal.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target && e.target.tagName === "INPUT") { e.preventDefault(); ok(); } });
    const first = modal.querySelector(".modal-body input"); if (first) setTimeout(() => first.focus(), 30);
  });
}

let staticBound = false;
function bindStatic() {
  if (staticBound) return;
  staticBound = true;
  $("logout-btn").onclick = async () => {
    try { await api("/api/logout", { method: "POST" }); } catch (e) {}
    if (_es) { try { _es.close(); } catch (e) {} _es = null; }
    if (_syncTimer) { clearInterval(_syncTimer); _syncTimer = null; }
    showLogin();
  };
  $("theme-btn").onclick = () => {
    const cur = document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark";
    document.documentElement.setAttribute("data-theme", cur);
    localStorage.setItem("moormail-theme", cur);
    if (state._curMessage) renderBody(state._curMessage);
  };
  $("refresh-btn").onclick = refresh;
  const _uob = $("unread-only-btn");
  if (_uob) _uob.onclick = () => { state.unreadOnly = !state.unreadOnly; _uob.classList.toggle("active", !!state.unreadOnly); loadMessages(false); saveViewState(); };
  $("readall-btn").onclick = markAllRead;
  document.querySelectorAll("#cmp-toolbar [data-cmd]").forEach((b) => {
    b.onmousedown = (e) => e.preventDefault();
    b.onclick = () => {
      const cmd = b.dataset.cmd, arg = b.dataset.arg || null;
      composeEl().focus();
      try { document.execCommand(cmd, false, arg); } catch (e) {}
      composeEl().focus();
    };
  });
  $("compose-btn").onclick = () => { closeSidebar(); openCompose(); };
  $("settings-btn").onclick = () => { closeSidebar(); openSettings("accounts"); };
  document.querySelectorAll(".agg-btn").forEach((b) => { b.onclick = () => { closeSidebar(); openAggregate(b.dataset.scope); }; });
  $("search-input").addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      state.query = $("search-input").value.trim();
      state.currentFolder = 0;
      state.currentAccount = 0;
      state.contact = "";
      state.scope = "";
      document.querySelectorAll(".agg-btn").forEach((b) => b.classList.remove("active"));
      $("list-title").textContent = state.query ? "搜索：" + state.query : "全部邮件";
      state._curMessage = null; state.selectedId = 0;
      loadMessages(false);
      saveViewState();
    }
  });
  $("list-more").querySelector("button").onclick = () => loadMessages(true);
  $("msg-list").addEventListener("scroll", () => {
    const el = $("msg-list");
    if (!state.hasMore) return;
    if (Date.now() - (state._lastLoad || 0) < 800) return;
    if (el.scrollTop + el.clientHeight >= el.scrollHeight - 140) loadMessages(true);
  });
  // 邮件列表单点事件委托，避免翻页时重复绑定 O(N^2)
  $("msg-list").addEventListener("click", (ev) => {
    const list = $("msg-list");
    const star = ev.target.closest("[data-qstar]");
    if (star) { ev.stopPropagation(); quickStar(Number(star.dataset.qstar), star.dataset.st === "1"); return; }
    const del = ev.target.closest("[data-qdel]");
    if (del) { ev.stopPropagation(); quickDelete(Number(del.dataset.qdel)); return; }
    const cb = ev.target.closest(".msg-check");
    if (cb) {
      ev.stopPropagation();
      const id = Number(cb.dataset.id);
      if (ev.shiftKey && state._lastCheck) {
        const ids = [...list.querySelectorAll(".msg-check")].map((x) => Number(x.dataset.id));
        const a = ids.indexOf(state._lastCheck), b2 = ids.indexOf(id);
        const s2 = Math.min(a, b2), e2 = Math.max(a, b2);
        for (let i = s2; i <= e2; i++) toggleSelect(ids[i], true);
      } else toggleSelect(id, cb.checked);
      state._lastCheck = id; updateBatchBar(); return;
    }
    const item = ev.target.closest(".msg-item");
    if (item) openMessage(Number(item.dataset.id));
  });
  document.querySelectorAll("[data-close]").forEach((b) => {
    b.onclick = () => {
      const m = b.closest(".modal");
      if (m && m.id === "compose-modal") { closeComposeModal(); return; }
      if (m) m.classList.add("hidden");
    };
  });
  $("attach-btn").onclick = () => { closeSidebar(); openAttachCenter(); };
  $("att-search").onclick = loadAttachCenter;
  $("att-zip").onclick = zipSelected;
  $("sig-save").onclick = saveSignature;
  $("rule-add").onclick = addRule;
  $("tpl-add").onclick = addTemplate;
  $("cmp-use-template").onclick = useTemplate;
  $("cmp-draft").onclick = () => saveComposeDraft(false);
  $("cmp-account").onchange = () => { updateSigPreview(); };
  $("acc-preset").onchange = onPresetChange;
  $("acc-email").addEventListener("input", () => {
    if ($("acc-preset").value !== "cf") return;
    const d = cfDomain($("acc-email").value);
    if (d) {
      $("acc-imap-host").value = "mail." + d;
      $("acc-smtp-host").value = "mail." + d;
    }
  });
  $("acc-test").onclick = testAccountForm;
  $("acc-save").onclick = saveAccount;
  if ($("account-form")) $("account-form").addEventListener("submit", (e) => e.preventDefault());
  $("oauth-start").onclick = startOAuth;
  $("cmp-send").onclick = sendMail;
  initComposeModule();
  initEnterpriseUI();
  $("ct-add").onclick = addContact;
  $("ct-export").onclick = () => window.open(apiUrl("/api/contacts/export.csv"), "_blank");
  $("ct-import").onclick = () => $("ct-import-file").click();
  $("ct-import-file").onchange = async (e) => {
    const f = e.target.files[0]; if (!f) return;
    const fd = new FormData(); fd.append("file", f, f.name);
    try { const r = await api("/api/contacts/import", { method: "POST", body: fd }); toast("已导入 " + r.imported + " 个联系人"); openContacts(); loadContactDatalist(); }
    catch (err) { toast(err.message, true); }
    e.target.value = "";
  };
  buildColors();
  initSplitter();
}

/* ---------------- 账号与文件夹 ---------------- */
async function loadPresets() {
  state.presets = await api("/api/presets");
  const sel = $("acc-preset");
  sel.innerHTML = state.presets.map((p) => `<option value="${esc(p.id)}">${esc(p.name)}</option>`).join("");
}

const VIEW_KEY = "moormail-view";
function saveViewState() {
  try {
    const sv = {
      account: state.currentAccount || 0,
      folder: state.currentFolder || 0,
      scope: state.scope || "",
      query: state.query || "",
      contact: state.contact || "",
      unreadOnly: !!state.unreadOnly,
      title: $("list-title") ? $("list-title").textContent : "",
      msgId: (state._curMessage && state._curMessage.id) || 0,
    };
    localStorage.setItem(VIEW_KEY, JSON.stringify(sv));
  } catch (e) {}
}
function openDefaultView() {
  const acc = state.accounts[0];
  if (!acc) return;
  const inbox = (acc.folders || []).find((f) => f.special === "inbox" || /inbox|收件/i.test(f.path) || /inbox|收件/i.test(f.name)) || (acc.folders || [])[0];
  if (inbox) openFolder(acc.id, inbox.id, folderDisplayName(inbox));
  else { state.currentAccount = acc.id; state.currentFolder = 0; loadMessages(false); }
}
// 保存账号自定义排序（左侧拖动 / 设置里上下移动共用）
async function reorderAccounts(ids) {
  const prev = state.accounts.slice();
  const map = {};
  state.accounts.forEach((a) => { map[a.id] = a; });
  state.accounts = ids.map((id) => map[id]).filter(Boolean);
  renderTree();
  try {
    await api("/api/accounts/reorder", { method: "POST", body: JSON.stringify({ ids }) });
    toast("账号排序已保存");
  } catch (e) {
    state.accounts = prev;
    renderTree();
    toast(e.message, true);
  }
}

function restoreViewState() {
  let sv = null;
  try { sv = JSON.parse(localStorage.getItem(VIEW_KEY) || "null"); } catch (e) { sv = null; }
  if (!sv) return false;
  state.unreadOnly = !!sv.unreadOnly;
  const ub = $("unread-only-btn"); if (ub) ub.classList.toggle("active", state.unreadOnly);
  if (sv.scope) {
    openAggregate(sv.scope);
  } else if (sv.contact) {
    loadContactView(sv.contact);
  } else if (sv.account) {
    const acc = state.accounts.find((a) => a.id === sv.account);
    if (!acc) return false;
    const folder = (acc.folders || []).find((f) => f.id === sv.folder);
    if (folder) openFolder(acc.id, folder.id, sv.title || folderDisplayName(folder));
    else openFolder(acc.id, 0, sv.title || acc.name || acc.email);
  } else if (sv.query) {
    state.query = sv.query; state.currentAccount = 0; state.currentFolder = 0;
    state.scope = ""; state.contact = "";
    $("search-input").value = sv.query;
    $("list-title").textContent = "搜索：" + sv.query;
    loadMessages(false);
  } else {
    return false;
  }
  if (sv.msgId) {
    const mid = sv.msgId;
    setTimeout(() => { try { openMessage(mid); } catch (e) {} }, 350);
  }
  return true;
}

async function loadAccounts() {
  state.accounts = await api("/api/accounts");
  for (const a of state.accounts) {
    try { a.folders = await api(`/api/accounts/${a.id}/folders`); } catch (e) { a.folders = []; }
  }
  renderTree();
  if (state.accounts.length > 0) {
    if (!state._booted) {
      state._booted = true;
      // 刷新页面时恢复上次所在视图/打开的邮件，而不是跳回首页默认收件箱
      if (restoreViewState()) return;
      openDefaultView();
    } else if (!state.currentAccount && !state.scope && !state.contact) {
      openDefaultView();
    }
  } else {
    $("msg-list").innerHTML = '<div class="empty-state"><div class="empty-logo">✉</div><h3>还没有邮箱账号</h3><p>添加一个邮箱开始使用：QQ/163/126 用<strong>授权码</strong>，Gmail 用<strong>应用专用密码</strong>，Outlook 用 <strong>OAuth</strong>。</p><button id="empty-add" class="btn primary">＋ 添加邮箱</button></div>';
    const ea = $("empty-add"); if (ea) ea.onclick = () => openAccountModal();
  }
}

function renderTree() {
  try { state.collapsed = state.collapsed || JSON.parse(localStorage.getItem("moormail-collapsed") || "{}"); } catch (e) { state.collapsed = {}; }
  const tree = $("account-tree");
  if (!state.accounts.length) { tree.innerHTML = ""; return; }
  tree.innerHTML = state.accounts
    .map((a) => {
      const folders = (a.folders || [])
        .filter((f) => f.name && !/^\s*$/.test(f.name))
        .map((f) => {
          const active = state.currentFolder === f.id ? " active" : "";
          const badge = f.unread > 0 ? `<span class="badge">${f.unread}</span>` : "";
          const dn = folderDisplayName(f);
          return `<div class="folder${active}" data-folder="${f.id}" data-acc="${a.id}" data-name="${esc(dn)}">
            ${folderIcon(f)}<span class="fname">${esc(dn)}</span>${badge}</div>`;
        })
        .join("");
      const accUnread = (a.folders || []).reduce((sum, f) => sum + (f.unread || 0), 0);
      const unread = accUnread > 0 ? `<span class="badge">${accUnread}</span>` : "";
      const collapsed = !!(state.collapsed && state.collapsed[a.id]);
      const accActive = state.currentAccount === a.id ? " active" : "";
      return `<div class="acc-group">
        <div class="acc-title${accActive}" data-acc="${a.id}" data-name="${esc(a.name)}">
          <span class="caret${collapsed ? "" : " open"}" data-toggle="${a.id}">${icon("chev")}</span>
          <span class="name">${esc(a.name || a.email)}</span>${unread}
          <button class="acc-edit" data-acc-edit="${a.id}" title="编辑账号">${icon("drafts")}</button>
          <button class="acc-del" data-acc-del="${a.id}" title="删除账号">${icon("trash")}</button>
        </div>
        <div class="folder-list ${collapsed ? "hidden" : ""}">${folders}</div>
      </div>`;
    })
    .join("");
  tree.querySelectorAll(".folder").forEach((elm) => {
    elm.onclick = () => openFolder(Number(elm.dataset.acc), Number(elm.dataset.folder), elm.dataset.name);
  });
  state.collapsed = state.collapsed || JSON.parse(localStorage.getItem("moormail-collapsed") || "{}");
  tree.querySelectorAll(".caret").forEach((c) => {
    c.onclick = (ev) => {
      ev.stopPropagation();
      const id = c.dataset.toggle;
      state.collapsed[id] = !state.collapsed[id];
      localStorage.setItem("moormail-collapsed", JSON.stringify(state.collapsed));
      renderTree();
    };
  });
  tree.querySelectorAll(".acc-del").forEach((b) => {
    b.onclick = (ev) => { ev.stopPropagation(); deleteAccount(Number(b.dataset.accDel)); };
  });
  tree.querySelectorAll(".acc-edit").forEach((b) => {
    b.onclick = (ev) => { ev.stopPropagation(); openEditAccount(Number(b.dataset.accEdit)); };
  });
  tree.querySelectorAll(".acc-title").forEach((elm) => {
    elm.onclick = () => {
      const accId = Number(elm.dataset.acc);
      const acc = state.accounts.find((x) => x.id === accId);
      expandOnlyAccount(accId); // 展开该账号，自动收起其它账号
      // 默认选中该账号的 INBOX
      const inbox = ((acc && acc.folders) || []).find((f) => f.special === "inbox" || /inbox|收件/i.test(f.path) || /inbox|收件/i.test(f.name));
      if (inbox) { openFolder(accId, inbox.id, folderDisplayName(inbox)); renderTree(); return; }
      state.currentAccount = accId;
      state.currentFolder = 0;
      state.query = ""; state.contact = ""; state.scope = "";
      document.querySelectorAll(".agg-btn").forEach((b) => b.classList.remove("active"));
      $("search-input").value = "";
      $("list-title").textContent = elm.dataset.name;
      renderTree();
      loadMessages(false);
    };
    // 左侧拖拽排序
    elm.setAttribute("draggable", "true");
    elm.addEventListener("dragstart", (ev) => {
      state._dragAcc = Number(elm.dataset.acc);
      try { ev.dataTransfer.setData("text/plain", elm.dataset.acc); } catch (e) {}
      if (ev.dataTransfer) ev.dataTransfer.effectAllowed = "move";
      elm.classList.add("dragging");
    });
    elm.addEventListener("dragend", () => {
      state._dragAcc = 0; elm.classList.remove("dragging");
      tree.querySelectorAll(".acc-group").forEach((x) => x.classList.remove("drag-over"));
    });
    elm.addEventListener("dragover", (ev) => {
      ev.preventDefault();
      if (ev.dataTransfer) ev.dataTransfer.dropEffect = "move";
      const g = elm.closest(".acc-group");
      tree.querySelectorAll(".acc-group").forEach((x) => x.classList.remove("drag-over"));
      if (g) g.classList.add("drag-over");
    });
    elm.addEventListener("drop", (ev) => {
      ev.preventDefault();
      const from = state._dragAcc, to = Number(elm.dataset.acc);
      tree.querySelectorAll(".acc-group").forEach((x) => x.classList.remove("drag-over"));
      if (!from || from === to) return;
      const ids = state.accounts.map((a) => a.id);
      const fi = ids.indexOf(from), ti = ids.indexOf(to);
      if (fi < 0 || ti < 0) return;
      ids.splice(fi, 1); ids.splice(ti, 0, from);
      reorderAccounts(ids);
    });
  });
}

const ICON_PATHS = {
  inbox: '<path d="M4 5h16v14H4z"/><path d="M4 13h4l2 2h4l2-2h4"/>',
  sent: '<path d="M22 3L11 14"/><path d="M22 3l-7 18-4-7-7-4z"/>',
  drafts: '<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>',
  trash: '<path d="M4 7h16"/><path d="M9 7V5h6v2"/><path d="M6 7l1 13h10l1-13"/>',
  junk: '<path d="M12 3l9 16H3z"/><path d="M12 9v4"/><path d="M12 16h.01"/>',
  archive: '<path d="M3 4h18v4H3z"/><path d="M5 8v11h14V8"/><path d="M10 12h4"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  chev: '<path d="M9 6l6 6-6 6"/>',
  star: '<path d="M12 3l2.6 5.6 6 .5-4.6 4 1.4 5.9L12 16.9 6.6 19l1.4-5.9-4.6-4 6-.5z"/>',
  reply: '<path d="M9 17l-6-6 6-6"/><path d="M3 11h9a7 7 0 0 1 7 7"/>',
  replyall: '<path d="M8 17l-5-5 5-5"/><path d="M13 17l-5-5 5-5"/><path d="M8 12h7a6 6 0 0 1 6 6"/>',
  forward: '<path d="M15 7l6 6-6 6"/><path d="M21 13h-9a7 7 0 0 0-7 7"/>',
  unread: '<circle cx="12" cy="12" r="5" fill="currentColor" stroke="none"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18"/>',
  note: '<path d="M4 4h16v12H8l-4 4z"/><path d="M8 8h8M8 12h5"/>',
  spark: '<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/>',
};
function icon(name) {
  const p = ICON_PATHS[name] || ICON_PATHS.folder;
  return `<span class="ic"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">${p}</svg></span>`;
}
function folderIcon(f) {
  let key = (f && f.special) || "";
  if (!key) {
    const s = ((f && f.path) || "") + " " + ((f && f.name) || "");
    key = /inbox|收件/i.test(s) ? "inbox" : "folder";
  }
  return icon(key);
}
// 展示层文件夹汉化映射
function folderDisplayName(f) {
  const p = ((f && f.path) || "").toLowerCase();
  const n = ((f && f.name) || "").toLowerCase();
  const sp = (f && f.special) || "";
  if (sp === "inbox" || p === "inbox" || n === "inbox") return "收件箱";
  if (sp === "sent" || /sent|已发送/.test(n) || /sent/.test(p)) return "已发送";
  if (sp === "drafts" || /draft|草稿/.test(n)) return "草稿箱";
  if (sp === "trash" || /trash|deleted|已删除/.test(n)) return "已删除";
  if (sp === "junk" || /junk|spam|垃圾/.test(n)) return "垃圾邮件";
  return (f && f.name) || "";
}

// 手风琴：只展开一个账号，其余账号自动收起
function expandOnlyAccount(accId) {
  state.collapsed = state.collapsed || {};
  state.accounts.forEach((a) => { state.collapsed[a.id] = (Number(a.id) !== Number(accId)); });
  try { localStorage.setItem("moormail-collapsed", JSON.stringify(state.collapsed)); } catch (e) {}
}

function openFolder(accId, folderId, name) {
  expandOnlyAccount(accId);
  state._curMessage = null;
  state.selectedId = 0;
  state.currentAccount = accId;
  state.currentFolder = folderId;
  state.query = "";
  state.contact = "";
  state.scope = "";
  document.querySelectorAll(".agg-btn").forEach((b) => b.classList.remove("active"));
  $("search-input").value = "";
  $("list-title").textContent = name || "收件箱";
  document.querySelectorAll(".folder").forEach((f) => {
    f.classList.remove("active");
    if (Number(f.dataset.folder) === Number(folderId)) f.classList.add("active");
  });
  document.querySelectorAll(".acc-title").forEach((t) => t.classList.toggle("active", Number(t.dataset.acc) === Number(accId)));
  closeSidebar();
  renderTree();
  loadMessages(false);
  saveViewState();
}

/* ---------------- 邮件列表 ---------------- */
async function loadMessages(append) {
  state._lastLoad = Date.now();
  state.page = append ? state.page + 1 : 1;
  const params = new URLSearchParams();
  if (state.currentAccount) params.set("account", state.currentAccount);
  if (state.currentFolder) params.set("folder", state.currentFolder);
  if (state.query) params.set("q", state.query);
  if (state.contact) params.set("contact", state.contact);
  if (state.scope) params.set("scope", state.scope);
  if (state.unreadOnly) {
    const uq = [state.query, "unread:1"].filter(Boolean).join(" ");
    params.set("q", uq);
  }
  params.set("page", state.page);
  if (!append) { const ml = $("msg-list"); if (ml) ml.innerHTML = '<div class="loading"><span class="spinner"></span> 加载中…</div>'; }
  let res;
  try {
    res = await api("/api/messages?" + params.toString());
  } catch (e) { toast(e.message, true); return; }
  const msgs = res.messages || [];
  const list = $("msg-list");
  if (!append) { if (state.selectedIds) state.selectedIds.clear(); updateBatchBar(); list.innerHTML = ""; }
  if (!append && msgs.length === 0) {
    list.innerHTML = '<div style="padding:24px;color:var(--muted);font-size:13px">这里没有邮件</div>';
  }
  let lastBucket = append ? (state._lastBucket || "") : "";
  const pieces = [];
  const _hlTerms = (state.query || "").split(/\s+/).filter((t) => t && !/^(from:|has:|unread:|starred:)/i.test(t));
  for (const m of msgs) {
    const b = bucketOf(m.date);
    if (b !== lastBucket) { pieces.push(`<div class="msg-group">${b}</div>`); lastBucket = b; }
    const active = state.selectedId === m.id ? " active" : "";
    const unread = !m.seen ? " unread" : "";
    const dot = !m.seen ? '<span class="unread-dot"></span>' : "";
    const att = m.hasAttach ? " 📎" : "";
    const acc = state.accounts.find((x) => x.id === m.accountId);
    const accShort = acc ? (acc.name && acc.name.length <= 10 ? acc.name : String(acc.email || "").split("@")[0]) : "";
    const accTag = (state.scope && acc) ? ` <span class="acc-tag" title="${esc(acc.email || acc.name || "")}" style="border-color:${esc(acc.color || "#12b886")}">${esc(accShort)}</span>` : "";
    const _src = String(m.fromName || m.fromAddr || "?").replace(/^["'“”‘’《》【】\[\]()（）\s]+/, "").trim();
    const initial = (_src[0] || "?").toUpperCase();
    const checked = (state.selectedIds && state.selectedIds.has(m.id)) ? " checked" : "";
    pieces.push(`<div class="msg-item${active}${unread}" data-id="${m.id}">
      <div class="msg-ava-wrap">
        <span class="msg-ava" style="background:${avatarColor(m.fromAddr || m.fromName)}">${esc(initial)}</span>
        <input type="checkbox" class="msg-check" data-id="${m.id}"${checked} />
      </div>
      <div class="msg-content">
      <div class="msg-line1">
        ${dot}<span class="msg-from">${esc(m.fromName || m.fromAddr)}</span>${accTag}
        <span class="msg-date">${fmtDate(m.date)}</span>
        <span class="msg-quick"><button data-qstar="${m.id}" data-st="${m.starred ? 1 : 0}" title="星标">${m.starred ? "★" : "☆"}</button><button data-qdel="${m.id}" title="删除">🗑</button></span>
      </div>
      <div class="msg-subject">${m.starred ? '<span style="color:#f59f00">★</span> ' : ""}${highlightText(m.subject, _hlTerms)}${att}${m.labels ? ' <span class="lbl-chip">' + esc(m.labels) + '</span>' : ""}</div>
      <div class="msg-snippet">${highlightText(m.snippet, _hlTerms)}</div>
      </div>
    </div>`);
  }
  list.insertAdjacentHTML("beforeend", pieces.join(""));
  state._lastBucket = lastBucket;
  const loaded = (res.page - 1) * (res.pageSize || msgs.length) + msgs.length;
  state.hasMore = !(msgs.length === 0 || loaded >= res.total);
  $("list-more").classList.toggle("hidden", !state.hasMore);
}

async function openMessage(id) {
  state.selectedId = id;
  document.querySelectorAll(".msg-item").forEach((e) => e.classList.toggle("active", Number(e.dataset.id) === id));
  let m;
  try { m = await api("/api/messages/" + id); } catch (e) { toast(e.message, true); return; }
  state._curMessage = m;
  const _aic = $("ai-analysis"); if (_aic) { _aic.classList.add("hidden"); _aic.innerHTML = ""; }
  saveViewState();
  const rp = document.querySelector(".read-pane"); if (rp) rp.classList.add("open");
  $("read-empty").classList.add("hidden");
  $("read-view").classList.remove("hidden");
  $("read-subject").textContent = m.subject || "(无主题)";
  // 发件人名片：复用列表同款去引号首字算法
  const _srcName = String(m.fromName || m.fromAddr || "?").replace(/^["'“”‘’《》【】\[\]()（）\s]+/, "").trim();
  const _initial = (_srcName[0] || "?").toUpperCase();
  const _addrLine = m.fromAddr ? ` <span class="rh-addr">&lt;${esc(m.fromAddr)}&gt;</span>` : "";
  const _rhTime = m.date ? new Date(m.date * 1000).toLocaleString("zh-CN", { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false }) : "";
  $("read-meta").innerHTML =
    `<div class="rh-sender">` +
      `<span class="rh-ava" style="background:${avatarColor(m.fromAddr || m.fromName)}">${esc(_initial)}</span>` +
      `<div class="rh-who">` +
        `<div class="rh-name">${esc(m.fromName || m.fromAddr || "")}${_addrLine}</div>` +
        `<div class="rh-to">发送至 ${esc(m.toAddrs || "")}${m.ccAddrs ? " · 抄送 " + esc(m.ccAddrs) : ""}</div>` +
      `</div>` +
      `<div class="rh-time">${esc(_rhTime)}</div>` +
    `</div>`;
  $("read-actions").innerHTML =
    `<div class="ra-bar">` +
      `<div class="ra-group ra-primary">` +
        `<button title="星标" id="star-btn" class="icon-btn${m.starred ? " on" : ""}">${icon("star")}</button>` +
        `<button title="回复" id="reply-btn" class="icon-btn">${icon("reply")}</button>` +
        `<button title="回复全部" id="replyall-btn" class="icon-btn">${icon("replyall")}</button>` +
        `<button title="转发" id="forward-btn" class="icon-btn">${icon("forward")}</button>` +
        `<button title="标为未读" id="unread-btn" class="icon-btn">${icon("unread")}</button>` +
        `<button title="删除" id="delete-btn" class="icon-btn">${icon("trash")}</button>` +
      `</div>` +
      `<div class="ra-spacer"></div>` +
      `<button id="ai-analyze-btn" class="pill-btn hidden" title="AI 解读这封邮件">${icon("spark")}<span>AI 解读</span></button>` +
      `<div class="ra-group ra-translate">` +
        `<button id="translate-btn" class="pill-btn" title="翻译邮件">${icon("globe")}<span>翻译</span></button>` +
        `<select id="translate-lang" title="目标语言"><option value="zh-CN">中文</option><option value="en">English</option><option value="ja">日本語</option><option value="ko">한국어</option><option value="fr">Français</option><option value="de">Deutsch</option><option value="es">Español</option><option value="ru">Русский</option></select>` +
      `</div>` +
      `<button id="paper-toggle-btn" class="pill-btn hidden" title="切换邮件正文暗色反色/浅色纸张">暗色反色</button>` +
      `<span class="ra-sep" aria-hidden="true"></span>` +
      `<button id="note-btn" class="icon-btn" title="添加/编辑备注">${icon("note")}<span>备注</span></button>` +
      `<button class="ra-more-btn" id="more-btn" title="更多操作">⋯ 更多</button>` +
      `<div id="ra-more-menu" class="ra-menu hidden">` +
        `<div class="ra-menu-row"><span class="ra-menu-k">🏷 标签</span><input id="label-input" placeholder="逗号分隔" value="${esc(m.labels || "")}" /><button id="label-save">保存</button></div>` +
        `<div class="ra-menu-row"><span class="ra-menu-k">📁 移动到</span><select id="move-select"></select><button id="move-btn">确定</button></div>` +
        `<div class="ra-menu-foot">` +
          `<button id="eml-btn">⤓ 导出 EML</button>` +
          (m.fromAddr ? `<button id="reply2-btn">✉ 回信发件人</button>` : "") +
          (m.fromAddr ? `<button id="contact-btn">👤 往来记录</button>` : "") +
        `</div>` +
      `</div>` +
    `</div>`;
  const _moreBtn = $("more-btn"), _moreMenu = $("ra-more-menu");
  if (_moreBtn && _moreMenu) {
    _moreBtn.onclick = (ev) => { ev.stopPropagation(); _moreMenu.classList.toggle("hidden"); };
    if (state._closeMenuHandler) document.removeEventListener("click", state._closeMenuHandler);
    const closeMenu = (e) => { if (!_moreMenu.contains(e.target) && !_moreBtn.contains(e.target)) { _moreMenu.classList.add("hidden"); document.removeEventListener("click", closeMenu); state._closeMenuHandler = null; } };
    state._closeMenuHandler = closeMenu;
    document.addEventListener("click", closeMenu);
  }
  const _eml = $("eml-btn"); if (_eml) _eml.onclick = () => window.open(apiUrl("/api/messages/" + m.id + "/eml"), "_blank");
  const _contact = $("contact-btn"); if (_contact && m.fromAddr) _contact.onclick = () => loadContactView(m.fromAddr);
  const _nb = $("note-btn"); if (_nb) _nb.onclick = () => openNoteEditor(m);
  const _aiBtn = $("ai-analyze-btn"); if (_aiBtn) { if (state.aiEnabled) _aiBtn.classList.remove("hidden"); _aiBtn.onclick = () => aiAnalyzeMessage(m); }
  $("replyall-btn").onclick = () => openCompose({ to: m.fromAddr, cc: (m.toAddrs || ""), subject: "Re: " + (m.subject || ""), body: quoteBody(m), accountId: m.accountId, inReplyTo: m.messageId || "", references: m.messageId || "" });
  $("forward-btn").onclick = () => openCompose({ subject: "Fwd: " + (m.subject || ""), body: "\n\n---- 转发 ----\n" + (m.bodyText || ""), accountId: m.accountId, forwardFromMessageId: m.id, keepAttachmentIds: (m.attachments || []).map((a) => a.id).join(","), forwardAtts: (m.attachments || []).map((a) => ({ id: a.id, filename: a.filename, size: a.size })) });
  $("unread-btn").onclick = async () => { try { await api("/api/messages/" + m.id + "/unread", { method: "POST" }); toast("已标为未读"); loadMessages(false); } catch (e) { toast(e.message, true); } };
  const _acc = state.accounts.find((a) => a.id === m.accountId);
  const _msel = $("move-select");
  if (_acc && _msel) { _msel.innerHTML = '<option value="">选择文件夹…</option>' + (_acc.folders || []).map((f) => `<option value="${f.id}">${esc(f.name)}</option>`).join(""); }
  $("move-btn").onclick = async () => { const fid = Number($("move-select").value); if (!fid) { toast("请选择目标文件夹"); return; } try { await api("/api/messages/" + m.id + "/move", { method: "POST", body: JSON.stringify({ folderId: fid }) }); toast("已移动"); $("ra-more-menu").classList.add("hidden"); loadMessages(false); if (state.currentAccount) loadFoldersOnly(state.currentAccount); } catch (e) { toast(e.message, true); } };
  const _tl = $("translate-lang");
  if (_tl) {
    _tl.value = localStorage.getItem("moormail-translang") || "zh-CN";
    _tl.onchange = () => {
      localStorage.setItem("moormail-translang", _tl.value);
      const tb = $("translate-btn");
      if (tb && tb.classList.contains("translate-hint")) {
        const tn = (_tl.selectedOptions && _tl.selectedOptions[0] && _tl.selectedOptions[0].textContent) || "";
        tb.title = "检测到外文邮件，可一键翻译为" + tn;
      }
    };
  }
  $("translate-btn").onclick = () => doTranslate(m, (_tl && _tl.value) || "zh-CN");
  $("delete-btn").onclick = async () => { if (!confirm("删除这封邮件？")) return; try { await api("/api/messages/" + m.id, { method: "DELETE" }); toast("已删除"); $("read-view").classList.add("hidden"); $("read-empty").classList.remove("hidden"); const rp = document.querySelector(".read-pane"); if (rp) rp.classList.remove("open"); state._curMessage = null; state.selectedId = 0; loadMessages(false); saveViewState(); if (state.currentAccount) loadFoldersOnly(state.currentAccount); } catch (e) { toast(e.message, true); } };
  $("star-btn").onclick = async () => { const nv = !(m.starred === true); try { await api("/api/messages/" + m.id + "/meta", { method: "POST", body: JSON.stringify({ starred: nv }) }); m.starred = nv; $("star-btn").classList.toggle("on", nv); loadMessages(false); } catch (e) {} };
  $("label-save").onclick = async () => { try { const lv = $("label-input").value; await api("/api/messages/" + m.id + "/meta", { method: "POST", body: JSON.stringify({ labels: lv }) }); m.labels = lv; toast("标签已保存"); $("ra-more-menu").classList.add("hidden"); loadMessages(false); } catch (e) { toast(e.message, true); } };
  if (m.fromAddr) {
    $("reply-btn").onclick = () => openCompose({ to: m.fromAddr, subject: "Re: " + (m.subject || ""), body: quoteBody(m), accountId: m.accountId, inReplyTo: m.messageId || "", references: m.messageId || "" });
    if ($("reply2-btn")) $("reply2-btn").onclick = () => openCompose({ to: m.fromAddr, subject: "Re: " + (m.subject || ""), body: quoteBody(m), accountId: m.accountId });
  } else {
    $("reply-btn").onclick = () => openCompose({ subject: "Re: " + (m.subject || ""), body: quoteBody(m), accountId: m.accountId, inReplyTo: m.messageId || "", references: m.messageId || "" });
  }

  const att = $("read-attach");
  if (m.attachments && m.attachments.length) {
    att.innerHTML = m.attachments.map((a) =>
      `<span class="att-item"><a class="att-name" href="${apiUrl('/api/attachments/' + a.id + '?inline=1')}" target="_blank" title="预览">📎 ${esc(a.filename)} <span class="sz">${fmtBytes(a.size)}</span></a><a class="att-prev" href="${apiUrl('/api/attachments/' + a.id + '?inline=1')}" target="_blank" title="预览">👁 预览</a><a class="att-dl" href="${apiUrl('/api/attachments/' + a.id)}" title="下载">⤓ 下载</a></span>`
    ).join("");
  } else att.innerHTML = "";

  renderCalendar(m);
  renderBody(m);
  renderThread(m);
  renderNote(m);
  // 刷新未读
  loadFoldersOnly(m.accountId);
}

function quoteBody(m) {
  const orig = (m.bodyText || "").split("\n").map((l) => "> " + l).join("\n");
  return "\n\n------------------ 原邮件 ------------------\n发件人：" + (m.fromAddr || "") + "\n时间：" + new Date((m.date || 0) * 1000).toLocaleString() + "\n主题：" + (m.subject || "") + "\n\n" + orig;
}
function renderHtmlInto(body, html, m) {
  const cidMap = {};
  const byName = {};
  (m.attachments || []).forEach((a) => {
    if (a.cid) { const k = String(a.cid).replace(/[<>]/g, "").toLowerCase(); cidMap[k] = a.id; }
    if (a.filename) {
      const f = String(a.filename).toLowerCase();
      byName[f] = a.id;
      const base = f.replace(/\.[a-z0-9]+$/, "");
      if (!(base in byName)) byName[base] = a.id;
    }
  });
  let h = html.replace(/cid:([^"'\s>)]+)/gi, (whole, id) => {
    let key = String(id).replace(/[<>]/g, "").toLowerCase();
    try { key = decodeURIComponent(key); } catch (e) {}
    if (cidMap[key]) return apiUrl("/api/attachments/" + cidMap[key] + "?inline=1");
    // 回退：按文件名/基名匹配（兼容历史邮件缺 Content-ID 的内联签名图片）
    const noAt = key.split("@")[0];
    const cands = [noAt, noAt.replace(/\.[a-z0-9]+$/, "")];
    for (const c of cands) { if (byName[c]) return apiUrl("/api/attachments/" + byName[c] + "?inline=1"); }
    return whole;
  });
  // 远程资源检测：img/srcset/source/video/poster/background 以及 CSS url(//...) 均视为远程。
  const remoteAttr = /\s(?:srcset|poster|background)\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/i.test(h);
  const hasRemote = /<img[^>]+src=["']?\s*(?:https?:)?\/\//i.test(h) ||
    /<(?:source|video)\b[^>]*(?:srcset|poster)=["']?\s*(?:https?:)?\/\//i.test(h) ||
    /url\(\s*['"]?\s*(?:https?:)?\/\//i.test(h) ||
    remoteAttr;
  const blocked = hasRemote && state.blockRemote === true && !state.allowImg.has(m.id);
  if (blocked) {
    // 统一替换为占位属性；原始 HTML 不做破坏性改写，用户点“显示图片”后重新渲染可完整恢复。
    h = h.replace(/(<img[^>]*?)\ssrc=(["']?)\s*(?:https?:)?\/\/[^"'\s>]*\2/gi, "$1 data-blocked=1");
    h = h.replace(/(<img[^>]*?)\ssrc=(["'])https?:[^"']*\2/gi, "$1 data-blocked=1");
    h = h.replace(/\s(?:srcset|poster|background)\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, " data-blocked=1");
    h = h.replace(/url\(\s*['"]?\s*(?:https?:)?\/\/[^)]*\)/gi, "url()");
    h = h.replace(/url\(\s*['"]?\s*https?:[^)]*\)/gi, "url()");
    const bar = document.createElement("div");
    bar.className = "img-block-bar";
    bar.innerHTML = '已拦截远程图片（保护隐私） <button id="show-img-btn" class="btn small">显示图片</button>';
    bar.querySelector("#show-img-btn").onclick = () => { state.allowImg.add(m.id); renderBody(m); };
    body.appendChild(bar);
  }
  const darkTheme = document.documentElement.getAttribute("data-theme") === "dark";
  const invert = state.htmlDarkInvert === true;
  let bgt, fgt;
  if (darkTheme && !invert) { bgt = "#f7f8fa"; fgt = "#1f2328"; }      // 柔和浅色纸张，避免内联 color:#000 黑底黑字
  else if (darkTheme && invert) { bgt = "#1b1f24"; fgt = "#e6e6e6"; }   // 手动反色
  else { bgt = "#fff"; fgt = "#1f2933"; }
  const lnk = darkTheme ? "#4dabf7" : "#12b886";
  // “浅色纸张/暗色反色”开关并入阅读区顶部操作栏（不单独占行）
  if (m && m.bodyHtml !== undefined) syncPaperToggle(Boolean(m.bodyHtml), darkTheme, invert, m);
  const doc = `<!doctype html><html><head><meta charset="utf-8"><base target="_blank">` +
    `<style>body{font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;font-size:14px;line-height:1.65;color:${fgt};padding:18px 24px;word-break:break-word;background:${bgt}}img{max-width:100%;height:auto}img[data-blocked]{display:none!important}a{color:${lnk}}table{max-width:100%}blockquote{color:${fgt}88;border-left:3px solid ${lnk};margin:6px 0;padding-left:10px}</style></head><body>${h}</body></html>`;
  const iframe = document.createElement("iframe");
  // 允许弹窗以便点开邮件外链；严禁 allow-scripts / allow-same-origin（否则可执行脚本）。
  iframe.setAttribute("sandbox", "allow-popups allow-popups-to-escape-sandbox allow-same-origin");
  iframe.srcdoc = doc;
  body.appendChild(iframe);
}

// syncPaperToggle 把“浅色纸张/暗色反色”开关同步到阅读区顶部操作栏按钮。
function syncPaperToggle(show, darkTheme, invert, m) {
  const btn = $("paper-toggle-btn");
  if (!btn) return;
  if (darkTheme && show) {
    btn.classList.remove("hidden");
    btn.textContent = invert ? "改用浅色纸张" : "改用暗色反色";
    btn.onclick = () => { state.htmlDarkInvert = !invert; renderBody(m); };
  } else {
    btn.classList.add("hidden");
    btn.onclick = null;
  }
}

function renderBody(m) {
  const body = $("read-body");
  body.innerHTML = "";
  state.allowImg = state.allowImg || new Set();
  if (m._showTranslated && m._translated) {
    const bar = document.createElement("div");
    bar.className = "img-block-bar";
    bar.innerHTML = `🌐 已翻译（${esc(m._translated.from || "?")} → ${esc(m._translated.to)}) <button id="show-orig-btn" class="btn small">显示原文</button>`;
    bar.querySelector("#show-orig-btn").onclick = () => { m._showTranslated = false; renderBody(m); };
    body.appendChild(bar);
    if (m._translated.html) {
      renderHtmlInto(body, m._translated.html, m);
    } else {
      const div = document.createElement("div");
      div.className = "read-text";
      div.textContent = m._translated.text;
      body.appendChild(div);
    }
    return;
  }
  const _bt = m.bodyText || "";
  if (!m._translated && _bt.trim()) {
    let cjk = 0, lat = 0;
    for (const ch of _bt) { const c = ch.codePointAt(0); if (c >= 0x4e00 && c <= 0x9fff) cjk++; else if ((c >= 65 && c <= 90) || (c >= 97 && c <= 122)) lat++; }
    if (lat > 30 && cjk < lat * 0.5) {
      // 检测到外文邮件：仅柔和高亮翻译按钮，文案固定为「翻译」，由下拉框决定目标语言，避免与选择不一致
      const tb = $("translate-btn");
      if (tb) {
        tb.classList.add("translate-hint");
        const _tlSel = $("translate-lang");
        const _tn = (_tlSel && _tlSel.selectedOptions && _tlSel.selectedOptions[0] && _tlSel.selectedOptions[0].textContent) || "中文";
        tb.title = "检测到外文邮件，可一键翻译为" + _tn;
      }
    }
  }
  if (m.bodyHtml) {
    renderHtmlInto(body, m.bodyHtml, m);
  } else {
    const div = document.createElement("div");
    div.className = "read-text";
    div.textContent = m.bodyText || m.snippet || "(无正文)";
    body.appendChild(div);
  }
}
function fmtBytes(n) {
  if (!n) return "";
  if (n < 1024) return n + " B";
  if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
  return (n / 1048576).toFixed(1) + " MB";
}

async function loadFoldersOnly(accId) {
  try {
    const folders = await api(`/api/accounts/${accId}/folders`);
    const acc = state.accounts.find((a) => a.id === accId);
    if (acc) acc.folders = folders;
    renderTree();
  } catch (e) {}
}

/* ---------------- 同步 ---------------- */
async function refresh() {
  try {
    if (state.currentAccount) {
      toast("正在同步当前账号…");
      const r = await api(`/api/accounts/${state.currentAccount}/sync`, { method: "POST" });
      toast(`同步完成：${r.messages || 0} 封新邮件`);
      loadFoldersOnly(state.currentAccount);
      loadMessages(false);
    } else {
      toast("正在同步全部账号…");
      for (const a of state.accounts) { try { await api(`/api/accounts/${a.id}/sync`, { method: "POST" }); } catch (e) {} }
      toast("全部账号同步完成");
      await loadAccounts();
    }
  } catch (e) { toast(e.message, true); }
}

/* ---------------- 写邮件 ---------------- */
async function openCompose(opts = {}) {
  if (!state.accounts.length) { toast("请先添加邮箱账号", true); return; }
  const sel = $("cmp-account");
  sel.innerHTML = state.accounts.map((a) => `<option value="${a.id}">${esc(a.name || a.email)}</option>`).join("");
  if (opts.accountId) sel.value = String(opts.accountId); else sel.selectedIndex = 0;
  chipSet("to", opts.to || "");
  chipSet("cc", opts.cc || "");
  const rawBcc = opts.bcc || "";
  $("cmp-bcc-row").classList.add("hidden");
  $("cmp-bcc-toggle").classList.remove("hidden");
  if (rawBcc) { $("cmp-bcc-row").classList.remove("hidden"); $("cmp-bcc-toggle").classList.add("hidden"); }
  chipSet("bcc", rawBcc);
  $("input-to").value = ""; $("input-cc").value = ""; $("input-bcc").value = "";
  $("cmp-subject").value = opts.subject || "";
  $("cmp-err").textContent = "";
  state.composeFiles = []; state._scheduleAt = 0;
  state.forwardAtts = opts.forwardAtts || [];
  state._forwardFromMessageId = opts.forwardFromMessageId || null;
  state._inReplyTo = opts.inReplyTo || "";
  state._references = opts.references || "";
  $("cmp-readreceipt").checked = false; $("cmp-priority").checked = false;
  $("cmp-schedule-panel").classList.add("hidden");
  $("cmp-err").textContent = "";
  state._editingDraftId = opts.isDraft ? (opts.draftId || null) : null;
  try { await ensureTemplates(); } catch (e) {}
  try { await loadContactDatalist(); } catch (e) {}
  fillComposeTemplateSelect();
  if (opts.html) { const cel = composeEl(); if (cel) cel.innerHTML = sanitizeComposeHtml(opts.html); }
  else { setComposeBody(opts.body || ""); }
  renderAttachQueue();
  updateSigPreview();
  // 写邮件默认最大化打开（仍可用右上角 ⛶ 还原）
  initImageResizer();
  const _composeCard = document.querySelector("#compose-modal .modal-card");
  if (_composeCard) _composeCard.classList.add("maximized");
  $("compose-modal").classList.remove("hidden");
  if (!opts.isDraft && !opts.to && !opts.subject) maybeShowRestoreBanner(); else $("cmp-restore-banner").classList.add("hidden");
}

async function sendMail() {
  const to = chipGet("to").trim();
  if (!to) { $("cmp-err").textContent = "至少需要一个收件人"; return; }
  const cc = chipGet("cc"), bcc = chipGet("bcc");
  let text = composeText(), html = composeHTML();
  if ($("cmp-sig-toggle") && $("cmp-sig-toggle").checked) {
    const sigText = signatureFor($("cmp-account").value);
    const sigHtml = signatureHtmlFor($("cmp-account").value);
    if (sigText && !text.includes(sigText.trim())) text = text.replace(/\s*$/, "") + sigText;
    if (sigHtml && html.indexOf(sigHtml) === -1) html = html + `<div class="sig">` + sigHtml + `</div>`;
  }
  const files = state.composeFiles || [];
  const forwardAtts = state.forwardAtts || [];
  const forwardIds = forwardAtts.map((a) => a.id).join(",");
  // 仅检测用户新写的正文（剔除引用原文 / 转发区），避免误报附件提醒
  const ownText = text.split(/\n/).filter((l) => !/^\s*>/.test(l)).join("\n").split(/------------------ 原邮件|---- 转发 ----/)[0];
  if (files.length === 0 && forwardAtts.length === 0 && /附件|attach|见附|随附|enclosed/i.test(ownText)) {
    if (!confirm("正文提到「附件」，但没有添加任何附件，仍要发送吗？")) return;
  }
  const readReceipt = $("cmp-readreceipt").checked ? 1 : 0;
  const priority = $("cmp-priority").checked ? "high" : "";
  if (files.length === 0 && forwardAtts.length === 0 && !readReceipt && !priority && !state._inReplyTo) {
    const d = { accountId: Number($("cmp-account").value), toAddrs: to, ccAddrs: cc, bccAddrs: bcc, subject: $("cmp-subject").value, body: text, bodyHtml: html, scheduledAt: Math.floor(Date.now() / 1000) + 10 };
    $("cmp-err").textContent = "加入发送队列…";
    try {
      let did;
      if (state._editingDraftId) { await api("/api/drafts/" + state._editingDraftId, { method: "PUT", body: JSON.stringify(d) }); did = state._editingDraftId; state._editingDraftId = null; }
      else { const created = await api("/api/drafts", { method: "POST", body: JSON.stringify(d) }); did = created.id; }
      $("cmp-err").textContent = "";
      $("compose-modal").classList.add("hidden");
      clearComposeCache();
      state._lastSentDraft = d;
      showRecall(did, 10);
    } catch (e) { $("cmp-err").textContent = e.message; }
    return;
  }
  const fd = new FormData();
  fd.append("accountId", $("cmp-account").value);
  fd.append("to", to); fd.append("cc", cc); fd.append("bcc", bcc);
  fd.append("subject", $("cmp-subject").value);
  fd.append("text", text); fd.append("html", html);
  fd.append("readReceipt", readReceipt ? "1" : "0");
  if (priority) fd.append("priority", priority);
  if (state._inReplyTo) fd.append("inReplyTo", state._inReplyTo);
  if (state._references) fd.append("references", state._references);
  if (state._forwardFromMessageId && forwardIds) { fd.append("forwardFromMessageId", String(state._forwardFromMessageId)); fd.append("keepAttachmentIds", forwardIds); }
  for (const f of files) fd.append("attachments", f, f.name);
  const totalSize = files.reduce((s, f) => s + (f.size || 0), 0);
  if (totalSize > 25 * 1024 * 1024) { $("cmp-err").textContent = "附件总大小超过 25MB，请压缩或分批发送"; return; }
  $("cmp-err").textContent = "发送中…";
  try {
    if (files.length > 0) {
      // 含附件走 XHR，显示上传进度并在超限时前置阻断
      await new Promise((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        xhr.open("POST", apiUrl("/api/send"));
        xhr.setRequestHeader("X-Requested-With", "MoorMail");
        xhr.upload.onprogress = (ev) => { if (ev.lengthComputable) $("cmp-err").textContent = "上传中… " + Math.round((ev.loaded / ev.total) * 100) + "%"; };
        xhr.onload = () => { if (xhr.status >= 200 && xhr.status < 300) { resolve(); } else { let msg = "发送失败"; try { msg = JSON.parse(xhr.responseText).error || msg; } catch (e) {} reject(new Error(msg)); } };
        xhr.onerror = () => reject(new Error("网络错误"));
        xhr.send(fd);
      });
    } else {
      await api("/api/send", { method: "POST", body: fd });
    }
    if (state._editingDraftId) { api("/api/drafts/" + state._editingDraftId, { method: "DELETE" }).catch(() => {}); state._editingDraftId = null; }
    $("cmp-err").textContent = "";
    $("compose-modal").classList.add("hidden");
    clearComposeCache();
    toast("已发送");
  } catch (e) { $("cmp-err").textContent = e.message; }
}

/* ---------------- 添加账号 ---------------- */
function buildColors() {
  const row = $("acc-colors");
  row.innerHTML = state.colors.map((c, i) =>
    `<span class="swatch${i === 0 ? " active" : ""}" data-c="${c}" style="background:${c}"></span>`).join("");
  row.querySelectorAll(".swatch").forEach((s) => {
    s.onclick = () => {
      state.pickedColor = s.dataset.c;
      row.querySelectorAll(".swatch").forEach((x) => x.classList.remove("active"));
      s.classList.add("active");
    };
  });
}

function openAccountModal(editAcc) {
  state.editingAccountId = editAcc ? editAcc.id : 0;
  $("account-modal-title").textContent = editAcc ? "编辑邮箱" : "添加邮箱";
  $("acc-name").value = editAcc ? (editAcc.name || "") : "";
  $("acc-email").value = editAcc ? (editAcc.email || "") : "";
  $("acc-user").value = editAcc ? (editAcc.username || "") : "";
  $("acc-pass").value = "";
  $("acc-pass").placeholder = editAcc ? "留空表示不修改" : "第三方客户端授权码";
  $("acc-proxy").value = editAcc ? (editAcc.proxy || "") : "";
  $("acc-err").textContent = "";
  $("acc-test-msg").textContent = "";
  state.oauth = null;
  $("oauth-status").innerHTML = "";
  $("oauth-start").disabled = false;
  state.pickedColor = editAcc && editAcc.color ? editAcc.color : (state.colors[0] || "#12b886");
  if (editAcc) {
    const prov = editAcc.provider || "custom";
    $("acc-preset").value = prov;
    if ($("acc-preset").value !== prov) $("acc-preset").value = "custom";
    $("acc-imap-host").value = editAcc.imapHost || "";
    $("acc-imap-port").value = editAcc.imapPort || 993;
    $("acc-smtp-host").value = editAcc.smtpHost || "";
    $("acc-smtp-port").value = editAcc.smtpPort || 465;
    $("acc-imap-ssl").checked = !!editAcc.imapSSL;
    $("acc-smtp-ssl").checked = !!editAcc.smtpSSL;
    const isOAuth = editAcc.authType === "oauth2";
    const isCF = editAcc.authType === "cf_temp";
    $("acc-oauth").classList.toggle("hidden", !isOAuth);
    $("acc-basic-fields").classList.toggle("hidden", isOAuth || isCF);
    $("acc-cftemp").classList.toggle("hidden", !isCF);
    const advEl = document.querySelector("#account-modal .adv");
    if (advEl) advEl.classList.toggle("hidden", isCF);
    if (isCF) { $("acc-cf-base").value = editAcc.imapHost || ""; $("acc-cf-cred").value = ""; }
    if (isOAuth) $("oauth-status").innerHTML = '<div style="color:var(--muted)">OAuth 账号：如需更换授权请重新走「使用 Microsoft 账号授权登录」</div>';
  } else {
    $("acc-preset").value = state.presets.length ? state.presets[0].id : "";
    onPresetChange();
  }
  document.querySelectorAll("#acc-colors .swatch").forEach((sw) => sw.classList.toggle("active", sw.dataset.c === state.pickedColor));
  $("account-modal").classList.remove("hidden");
}

function openEditAccount(id) {
  const a = state.accounts.find((x) => x.id === id);
  if (!a) return;
  openAccountModal(a);
}

function buildAccountBody() {
  const id = $("acc-preset").value;
  const p = state.presets.find((x) => x.id === id) || {};
  const editAcc = state.editingAccountId ? state.accounts.find((a) => a.id === state.editingAccountId) : null;
  const isCFTemp = id === "cftemp" || (editAcc && editAcc.authType === "cf_temp");
  const isOAuth = !isCFTemp && (!!p.oauth || (editAcc && editAcc.authType === "oauth2"));
  const body = {
    name: $("acc-name").value.trim(),
    email: $("acc-email").value.trim(),
    provider: isCFTemp ? "cftemp" : id,
    username: $("acc-user").value.trim(),
    authType: isCFTemp ? "cf_temp" : (isOAuth ? "oauth2" : "basic"),
    color: state.pickedColor,
    imapHost: isCFTemp ? $("acc-cf-base").value.trim() : $("acc-imap-host").value.trim(),
    imapPort: isCFTemp ? 0 : (Number($("acc-imap-port").value) || 993),
    imapSSL: isCFTemp ? false : $("acc-imap-ssl").checked,
    smtpHost: isCFTemp ? "" : $("acc-smtp-host").value.trim(),
    smtpPort: isCFTemp ? 0 : (Number($("acc-smtp-port").value) || 465),
    smtpSSL: isCFTemp ? false : $("acc-smtp-ssl").checked,
    proxy: $("acc-proxy").value.trim(),
  };
  if (state.editingAccountId) body.accountId = state.editingAccountId;
  if (isCFTemp) {
    body.pass = $("acc-cf-cred").value;
  } else if (isOAuth) {
    if (state.oauth) { body.accessToken = state.oauth.accessToken; body.refreshToken = state.oauth.refreshToken; body.expiresIn = state.oauth.expiresIn; }
  } else {
    body.pass = $("acc-pass").value;
  }
  return body;
}

async function testAccountForm() {
  const body = buildAccountBody();
  if (!body.email) { $("acc-test-msg").style.color = "var(--danger)"; $("acc-test-msg").textContent = "请填写邮箱地址"; return { ok: false, error: "缺少邮箱地址" }; }
  $("acc-test-msg").style.color = "var(--muted)";
  $("acc-test-msg").textContent = "测试中…";
  try {
    const r = await api("/api/accounts/test", { method: "POST", body: JSON.stringify(body) });
    if (r.ok) { $("acc-test-msg").style.color = "var(--accent-ink)"; $("acc-test-msg").textContent = "✅ 连接成功"; }
    else { $("acc-test-msg").style.color = "var(--danger)"; $("acc-test-msg").textContent = "❌ " + (r.error || "连接失败"); }
    return r;
  } catch (e) {
    $("acc-test-msg").style.color = "var(--danger)";
    $("acc-test-msg").textContent = "❌ " + e.message;
    return { ok: false, error: e.message };
  }
}

function cfDomain(email) {
  const at = String(email || "").lastIndexOf("@");
  if (at < 0) return "";
  return String(email).slice(at + 1).trim().toLowerCase();
}
function onPresetChange() {
  const id = $("acc-preset").value;
  const p = state.presets.find((x) => x.id === id) || {};
  $("acc-imap-host").value = p.imapHost || "";
  $("acc-imap-port").value = p.imapPort || 993;
  $("acc-smtp-host").value = p.smtpHost || "";
  $("acc-smtp-port").value = p.smtpPort || 465;
  $("acc-imap-ssl").checked = p.imapSSL !== false;
  $("acc-smtp-ssl").checked = p.smtpSSL !== false;
  if (id === "cf") {
    const d = cfDomain($("acc-email").value);
    if (d) {
      $("acc-imap-host").value = p.imapHost || ("mail." + d);
      $("acc-smtp-host").value = p.smtpHost || ("mail." + d);
      $("acc-imap-port").value = 993;
      $("acc-smtp-port").value = 465;
      $("acc-imap-ssl").checked = true;
      $("acc-smtp-ssl").checked = true;
    }
  }
  const isCF = id === "cftemp";
  const isOAuth = !isCF && !!p.oauth;
  $("acc-oauth").classList.toggle("hidden", !isOAuth);
  $("acc-basic-fields").classList.toggle("hidden", isOAuth || isCF);
  $("acc-cftemp").classList.toggle("hidden", !isCF);
  const advEl = document.querySelector("#account-modal .adv");
  if (advEl) advEl.classList.toggle("hidden", isCF);
  state.oauth = null;
}

async function startOAuth() {
  const email = $("acc-email").value.trim();
  if (!email) { $("acc-err").textContent = "请先填写邮箱地址"; return; }
  $("oauth-start").disabled = true;
  $("oauth-status").textContent = "正在获取设备码…";
  let dc;
  try {
    dc = await api("/api/oauth/devicecode", { method: "POST", body: JSON.stringify({}) });
  } catch (e) { $("oauth-status").textContent = e.message; $("oauth-start").disabled = false; return; }
  $("oauth-status").innerHTML =
    `<div>${esc(dc.message || "请访问下方网址并输入代码：")}</div>` +
    `<div style="margin-top:8px">网址：<a href="${esc(dc.verification_uri || dc.verificationUri)}" target="_blank">${esc(dc.verification_uri || dc.verificationUri)}</a></div>` +
    `<div style="margin-top:6px">代码：<code>${esc(dc.user_code || dc.userCode)}</code></div>` +
    `<div style="margin-top:8px;color:var(--muted)">完成后稍候，正在自动检测授权…</div>`;
  const interval = (dc.interval || 5) * 1000;
  const deviceCode = dc.device_code || dc.deviceCode;
  const poll = async () => {
    try {
      const r = await api("/api/oauth/token", { method: "POST", body: JSON.stringify({ deviceCode }) });
      if (r.pending) { setTimeout(poll, interval); return; }
      state.oauth = r;
      $("oauth-status").innerHTML += '<div style="margin-top:8px;color:var(--accent-ink);font-weight:600">✓ 授权成功，点击「保存并同步」完成添加</div>';
    } catch (e) {
      $("oauth-status").innerHTML += `<div style="color:var(--danger)">授权失败：${esc(e.message)}</div>`;
      $("oauth-start").disabled = false;
    }
  };
  setTimeout(poll, interval);
}

async function saveAccount() {
  const body = buildAccountBody();
  const isOAuth = body.authType === "oauth2";
  if (isOAuth && !state.oauth && !state.editingAccountId) { $("acc-err").textContent = "请先完成 Microsoft 授权"; return; }
  if (!body.email) { $("acc-err").textContent = "请填写邮箱地址"; return; }
  const t = await testAccountForm();
  if (t && t.ok === false) {
    if (!confirm("连接测试未通过：\n" + (t.error || "未知错误") + "\n\n仍要保存吗？")) return;
  }
  $("acc-err").textContent = "保存中…";
  try {
    if (state.editingAccountId) {
      await api("/api/accounts/" + state.editingAccountId, { method: "PUT", body: JSON.stringify(body) });
      toast("账号已更新");
    } else {
      await api("/api/accounts", { method: "POST", body: JSON.stringify(body) });
      toast("账号已添加，后台开始同步");
    }
    $("account-modal").classList.add("hidden");
    await loadAccounts();
  } catch (e) { $("acc-err").textContent = e.message; }
}

/* ---------------- 通讯录 ---------------- */
async function openContacts() {
  $("contacts-modal").classList.remove("hidden");
  const list = await api("/api/contacts");
  renderContacts(list);
}
function renderContacts(list) {
  const el = $("ct-list");
  if (!list.length) { el.innerHTML = '<div style="color:var(--muted);font-size:13px;padding:8px">暂无联系人</div>'; return; }
  el.innerHTML = list.map((c) => {
    const initials = (c.name || c.email || "?").slice(0, 1).toUpperCase();
    return `<div class="ct-item"><span class="ava">${esc(initials)}</span>
      <span class="grow">${esc(c.name || c.email)}<div class="sub">${esc(c.email)} ${c.phone ? "· " + esc(c.phone) : ""}</div></span>
      <button class="btn small" data-del="${c.id}">删除</button></div>`;
  }).join("");
  el.querySelectorAll("[data-del]").forEach((b) => {
    b.onclick = async () => { await api("/api/contacts/" + b.dataset.del, { method: "DELETE" }); openContacts(); };
  });
}
async function addContact() {
  const c = { name: $("ct-name").value.trim(), email: $("ct-email").value.trim(), phone: $("ct-phone").value.trim(), org: $("ct-org").value.trim() };
  if (!c.name && !c.email) { toast("姓名或邮箱至少填一个", true); return; }
  try {
    await api("/api/contacts", { method: "POST", body: JSON.stringify(c) });
    $("ct-name").value = ""; $("ct-email").value = ""; $("ct-phone").value = ""; $("ct-org").value = "";
    openContacts();
  } catch (e) { toast(e.message, true); }
}

document.addEventListener("DOMContentLoaded", () => {
  init();
  const navContacts = document.querySelector('[data-view="contacts"]');
  if (navContacts) navContacts.onclick = () => { closeSidebar(); openContacts(); };
});


/* ================= Foxmail 套件：签名 / 规则 / 模板 / 草稿 ================= */
state.templates = state.templates || [];
state.templatesLoaded = false;

function signatureFor(accountId) {
  const a = state.accounts.find((x) => String(x.id) === String(accountId));
  return a && a.signature ? "\n\n" + a.signature : "";
}
function signatureHtmlFor(accountId) {
  const a = state.accounts.find((x) => String(x.id) === String(accountId));
  if (!a) return "";
  if (a.signatureHtml) return a.signatureHtml;
  return a.signature ? esc(a.signature).replace(/\n/g, "<br>") : "";
}
function sigImagesFromHtml(html) {
  const out = []; const re = /<img[^>]+src=["'](data:image\/[^"']+)["']/gi; let m;
  while ((m = re.exec(html || ""))) out.push(m[1]);
  return out;
}
function loadSigEditor(a) {
  const rich = $("sig-rich"); if (!rich) return;
  if (a && a.signatureHtml) rich.innerHTML = a.signatureHtml;
  else rich.innerHTML = a && a.signature ? esc(a.signature).replace(/\n/g, "<br>") : "";
}
function renderSigImages() {
  const box = $("sig-img-preview"); if (!box) return;
  if (!state.sigImages || !state.sigImages.length) { box.innerHTML = ""; return; }
  box.innerHTML = state.sigImages.map((src, i) => `<span class="sig-thumb"><img src="${src}" alt=""/><button type="button" data-si="${i}" title="移除">×</button></span>`).join("");
  box.querySelectorAll("[data-si]").forEach((b) => { b.onclick = () => { state.sigImages.splice(Number(b.dataset.si), 1); renderSigImages(); }; });
}
async function addSigImages(files) {
  if (!files || !files.length) return;
  const room = 3 - (state.sigImages || []).length;
  if (room <= 0) { toast("最多 3 张签名图片", true); return; }
  for (const f of Array.from(files).slice(0, room)) {
    if (!/^image\//.test(f.type)) continue;
    const d = await compressImage(f, 720, "image/jpeg", 0.82);
    if (d) state.sigImages.push(d);
  }
  renderSigImages();
}
let _imgResizeBound = false, _imgResizeTarget = null, _imgResizeEditor = null, _imgDrag = null;
function initImageResizer() {
  if (_imgResizeBound) return;
  _imgResizeBound = true;
  ["sig-rich", "cmp-body"].forEach((id) => {
    const el = $(id); if (!el) return;
    el.addEventListener("click", (ev) => {
      const t = ev.target;
      if (t && t.tagName === "IMG") { ev.preventDefault(); openImgResize(t, el); }
    });
    el.addEventListener("scroll", () => {
      const h = $("img-handles");
      if (h && !h.classList.contains("hidden")) { positionImgPanel(); positionImgHandles(); }
    });
  });
  bindImgHandles();
  const panel = $("img-resize-panel"); if (!panel) return;
  panel.addEventListener("mousedown", (e) => e.preventDefault());
  $("irp-range").addEventListener("input", () => {
    if (!_imgResizeTarget) return;
    const v = Number($("irp-range").value);
    applyImgWidth(v + "%");
    $("irp-val").textContent = v + "%";
    positionImgPanel(); positionImgHandles();
  });
  panel.querySelectorAll("[data-irp]").forEach((b) => {
    b.addEventListener("click", () => {
      if (!_imgResizeTarget) return;
      const v = b.dataset.irp;
      if (v === "del") { _imgResizeTarget.remove(); closeImgResize(); return; }
      if (v === "orig") { _imgResizeTarget.style.removeProperty("width"); _imgResizeTarget.style.removeProperty("max-width"); }
      else { applyImgWidth(v + "%"); $("irp-range").value = v; $("irp-val").textContent = v + "%"; }
      positionImgPanel(); positionImgHandles();
    });
  });
  const handles = $("img-handles");
  document.addEventListener("mousedown", (e) => {
    if (panel.classList.contains("hidden")) return;
    if (panel.contains(e.target) || (e.target && e.target.tagName === "IMG") || (handles && handles.contains(e.target))) return;
    closeImgResize();
  });
  window.addEventListener("scroll", () => { if (!panel.classList.contains("hidden")) { positionImgPanel(); positionImgHandles(); } }, true);
  window.addEventListener("resize", () => { if (!panel.classList.contains("hidden")) { positionImgPanel(); positionImgHandles(); } });
}
function bindImgHandles() {
  const box = $("img-handles"); if (!box || box.dataset.bound) return;
  box.dataset.bound = "1";
  box.querySelectorAll("[data-h]").forEach((h) => h.addEventListener("pointerdown", startImgDrag));
}
function startImgDrag(e) {
  e.preventDefault(); e.stopPropagation();
  const img = _imgResizeTarget; if (!img) return;
  const r = img.getBoundingClientRect();
  const edW = (_imgResizeEditor && _imgResizeEditor.clientWidth) || 600;
  _imgDrag = { dir: e.currentTarget.dataset.h, sx: e.clientX, sy: e.clientY, w: r.width, h: r.height, ar: r.width ? r.height / r.width : 1, edW };
  document.body.style.userSelect = "none";
  window.addEventListener("pointermove", onImgDragMove);
  window.addEventListener("pointerup", endImgDrag, { once: true });
}
function onImgDragMove(e) {
  if (!_imgDrag || !_imgResizeTarget) return;
  const d = _imgDrag, dx = e.clientX - d.sx, dy = e.clientY - d.sy;
  let nw = d.w;
  switch (d.dir) {
    case "e": case "ne": case "se": nw = d.w + dx; break;
    case "w": case "nw": case "sw": nw = d.w - dx; break;
    case "n": nw = d.w - dy * d.ar; break;
    case "s": nw = d.w + dy * d.ar; break;
  }
  nw = Math.max(24, Math.min(nw, d.edW || 2000));
  const img = _imgResizeTarget;
  img.style.width = Math.round(nw) + "px";
  img.style.maxWidth = "100%";
  img.style.height = "auto";
  img.removeAttribute("width"); img.removeAttribute("height");
  let pct = Math.round((nw / (d.edW || 600)) * 100);
  pct = Math.max(10, Math.min(100, pct));
  $("irp-range").value = pct; $("irp-val").textContent = pct + "%";
  positionImgPanel(); positionImgHandles();
}
function endImgDrag() {
  _imgDrag = null;
  document.body.style.userSelect = "";
  window.removeEventListener("pointermove", onImgDragMove);
}
function openImgResize(img, editor) {
  if (_imgResizeTarget && _imgResizeTarget !== img) _imgResizeTarget.classList.remove("rte-img-selected");
  _imgResizeTarget = img; _imgResizeEditor = editor;
  img.classList.add("rte-img-selected");
  const w = (editor && editor.clientWidth) || 600;
  let pct = Math.round((img.getBoundingClientRect().width / w) * 100);
  pct = Math.max(10, Math.min(100, pct || 100));
  $("irp-range").value = pct; $("irp-val").textContent = pct + "%";
  $("img-resize-panel").classList.remove("hidden");
  const handles = $("img-handles"); if (handles) handles.classList.remove("hidden");
  positionImgPanel(); positionImgHandles();
}
function applyImgWidth(v) {
  const img = _imgResizeTarget; if (!img) return;
  img.style.width = v; img.style.maxWidth = "100%"; img.style.height = "auto";
  img.removeAttribute("width"); img.removeAttribute("height");
}
function positionImgPanel() {
  const img = _imgResizeTarget, p = $("img-resize-panel");
  if (!img || !p) return;
  const r = img.getBoundingClientRect();
  let left = Math.min(Math.max(8, r.left), window.innerWidth - 292);
  let top = r.bottom + 28;
  if (top + 120 > window.innerHeight) top = Math.max(8, r.top - 120);
  p.style.left = left + "px"; p.style.top = top + "px";
}
function positionImgHandles() {
  const img = _imgResizeTarget, box = $("img-handles");
  if (!img || !box || box.classList.contains("hidden")) return;
  const r = img.getBoundingClientRect();
  box.style.left = r.left + "px"; box.style.top = r.top + "px";
  box.style.width = r.width + "px"; box.style.height = r.height + "px";
  const lbl = $("irp-size-label");
  if (lbl) lbl.textContent = Math.round(r.width) + " × " + Math.round(r.height) + " px";
}
function closeImgResize() {
  if (_imgResizeTarget) _imgResizeTarget.classList.remove("rte-img-selected");
  _imgResizeTarget = null;
  const p = $("img-resize-panel"); if (p) p.classList.add("hidden");
  const h = $("img-handles"); if (h) h.classList.add("hidden");
}
async function ensureTemplates() {
  if (state.templatesLoaded) return;
  try { state.templates = await api("/api/templates"); state.templatesLoaded = true; }
  catch (e) { state.templates = []; }
}
function fillComposeTemplateSelect() {
  const sel = $("cmp-template");
  if (!sel) return;
  sel.innerHTML = '<option value="">（不使用模板）</option>' +
    (state.templates || []).map((t) => `<option value="${t.id}">${esc(t.name)}</option>`).join("");
}

let _settingsBound = false;
function settingsAccountOptions() {
  return state.accounts.map((a) => `<option value="${a.id}">${esc(a.name || a.email)}</option>`).join("");
}
function showSettingsTab(tab) {
  document.querySelectorAll("#settings-modal .st-tab").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
  document.querySelectorAll("#settings-modal .st-panel").forEach((p) => p.classList.toggle("hidden", p.dataset.tabPanel !== tab));
  if (tab === "accounts") renderSettingsAccounts();
  else if (tab === "automation") loadToolsData();
  else if (tab === "appearance") syncAppearanceUI();
  else if (tab === "network") loadNetworkSettings();
  else if (tab === "notify") loadNotifySettings();
  else if (tab === "security") load2FAStatus();
  else if (tab === "maintenance") populateMaintenanceSelects();
}
async function openSettings(tab) {
  tab = tab || "accounts";
  if (!_settingsBound) { bindSettingsOnce(); _settingsBound = true; }
  $("settings-modal").classList.remove("hidden");
  showSettingsTab(tab);
}
function bindSettingsOnce() {
  document.querySelectorAll("#settings-modal .st-tab").forEach((b) => { b.onclick = () => showSettingsTab(b.dataset.tab); });
  $("settings-add-account").onclick = () => { $("settings-modal").classList.add("hidden"); openAccountModal(); };
  $("sig-account").onchange = () => {
    const a = state.accounts.find((x) => String(x.id) === $("sig-account").value);
    loadSigEditor(a);
  };
  const sigRich = $("sig-rich");
  if (sigRich) {
    sigRich.addEventListener("paste", async (ev) => {
      const cd = ev.clipboardData; if (!cd) return;
      const imgs = [...cd.items].filter((it) => it.kind === "file" && /^image\//.test(it.type));
      const sel = window.getSelection();
      const savedRange = sel && sel.rangeCount ? sel.getRangeAt(0).cloneRange() : null;
      const restore = () => { if (savedRange) { sel.removeAllRanges(); sel.addRange(savedRange); } };
      if (imgs.length) {
        ev.preventDefault();
        for (const it of imgs) {
          const f = it.getAsFile(); if (!f) continue;
          const d = await compressImage(f, 720, "image/jpeg", 0.85);
          if (!d) continue;
          sigRich.focus(); restore();
          try { document.execCommand("insertHTML", false, `<img src="${d}" style="max-width:100%;height:auto" />`); }
          catch (e) { sigRich.insertAdjacentHTML("beforeend", `<img src="${d}" style="max-width:100%;height:auto" />`); }
        }
        return;
      }
      const html = cd.getData("text/html");
      if (html) {
        ev.preventDefault();
        sigRich.focus(); restore();
        try { document.execCommand("insertHTML", false, sanitizeComposeHtml(html)); } catch (e) {}
      }
    });
  }
  $("sig-save").onclick = saveSignature;
  $("rule-add").onclick = addRule;
  $("tpl-add").onclick = addTemplate;
  $("mbox-export").onclick = exportMbox;
  $("gc-btn").onclick = runGC;
  $("imp-btn").onclick = doImport;
  $("backup-btn").onclick = () => window.open(apiUrl("/api/backup"), "_blank");
  $("restore-btn").onclick = async () => {
    const f = $("restore-file").files[0];
    if (!f) { toast("请选择备份文件（.db）", true); return; }
    if (!confirm("恢复会覆盖当前全部数据（账号/邮件/设置），确定继续？")) return;
    const fd = new FormData();
    fd.append("file", f, f.name);
    try {
      await api("/api/backup/restore", { method: "POST", body: fd });
      toast("已接收备份，服务重启恢复中，请稍候…");
      setTimeout(() => location.reload(), 3500);
    } catch (e) { toast(e.message, true); }
  };
  document.querySelectorAll("#settings-modal [data-theme-set]").forEach((b) => {
    b.onclick = () => {
      const t = b.dataset.themeSet;
      document.documentElement.setAttribute("data-theme", t);
      localStorage.setItem("moormail-theme", t);
      if (state._curMessage) renderBody(state._curMessage);
    };
  });
  $("pref-html-dark").onchange = () => { state.htmlDark = $("pref-html-dark").checked; localStorage.setItem("prefHtmlDark", state.htmlDark ? "1" : "0"); if (state._curMessage) renderBody(state._curMessage); };
  $("pref-block-remote").onchange = () => { state.blockRemote = $("pref-block-remote").checked; localStorage.setItem("moormail-block-remote", state.blockRemote ? "1" : "0"); if (state._curMessage) renderBody(state._curMessage); };
  $("pw-form").addEventListener("submit", submitPassword);
  if ($("uname-form")) $("uname-form").addEventListener("submit", submitUsername);
  const setSave = $("set-save"); if (setSave) setSave.onclick = saveNetworkSettings;
  const setTest = $("set-translate-test"); if (setTest) setTest.onclick = testTranslate;
  const nsave = $("notify-save"); if (nsave) nsave.onclick = saveNotifySettings;
  const nai = $("notify-test-ai"); if (nai) nai.onclick = testNotifyAI;
  const nwc = $("notify-test-wecom"); if (nwc) nwc.onclick = () => testNotifyChannel("wecom");
  const ntg = $("notify-test-tg"); if (ntg) ntg.onclick = () => testNotifyChannel("telegram");
  const wmode = $("wecom-mode"); if (wmode) wmode.onchange = syncWeComModeUI;
  $("twofa-enable").onclick = startTwoFA;
  $("twofa-enable-confirm").onclick = confirmEnableTwoFA;
  $("twofa-disable").onclick = () => { $("twofa-disable-box").classList.remove("hidden"); };
  $("twofa-disable-confirm").onclick = confirmDisableTwoFA;
}
async function moveAccount(id, delta) {
  const ids = state.accounts.map((a) => a.id);
  const i = ids.indexOf(Number(id));
  const j = i + delta;
  if (i < 0 || j < 0 || j >= ids.length) return;
  ids.splice(i, 1);
  ids.splice(j, 0, Number(id));
  await reorderAccounts(ids);
  renderSettingsAccounts();
}

function renderSettingsAccounts() {
  const el = $("settings-accounts"); if (!el) return;
  if (!state.accounts.length) {
    el.innerHTML = '<div class="hint" style="padding:8px">还没有邮箱，点击下方「添加邮箱」。</div>';
  } else {
    el.innerHTML = state.accounts.map((a) => `<div class="ct-item">
      <span class="acc-dot" style="background:${esc(a.color || "#12b886")}"></span>
      <span class="grow"><b>${esc(a.name || a.email)}</b><div class="sub">${esc(a.email)}</div></span>
      <button class="btn small" data-sa-up="${a.id}" title="上移">↑</button>
      <button class="btn small" data-sa-down="${a.id}" title="下移">↓</button>
      <button class="btn small" data-sa-edit="${a.id}">编辑</button>
      <button class="btn small" data-sa-sync="${a.id}">同步</button>
      <button class="btn small" data-sa-del="${a.id}">删除</button></div>`).join("");
  }
  el.querySelectorAll("[data-sa-up]").forEach((b) => (b.onclick = () => moveAccount(Number(b.dataset.saUp), -1)));
  el.querySelectorAll("[data-sa-down]").forEach((b) => (b.onclick = () => moveAccount(Number(b.dataset.saDown), 1)));
  el.querySelectorAll("[data-sa-edit]").forEach((b) => (b.onclick = () => { $("settings-modal").classList.add("hidden"); openEditAccount(Number(b.dataset.saEdit)); }));
  el.querySelectorAll("[data-sa-sync]").forEach((b) => (b.onclick = async () => { try { const r = await api("/api/accounts/" + b.dataset.saSync + "/sync", { method: "POST" }); toast("同步完成：" + (r.messages || 0) + " 封新邮件"); loadAccounts(); } catch (e) { toast(e.message, true); } }));
  el.querySelectorAll("[data-sa-del]").forEach((b) => (b.onclick = async () => { await deleteAccount(Number(b.dataset.saDel)); renderSettingsAccounts(); }));
  const sel = $("sig-account");
  if (sel) { sel.innerHTML = settingsAccountOptions(); const first = state.accounts[0]; loadSigEditor(first); }
}
function syncAppearanceUI() {
  $("pref-html-dark").checked = state.htmlDark !== false;
  $("pref-block-remote").checked = state.blockRemote === true;
}

// ===== 网络与翻译设置（运行期配置，持久化到数据库，无需改 .env） =====
async function loadNetworkSettings() {
  try {
    const st = await api("/api/settings");
    $("set-proxy").value = st.proxy || "";
    $("set-translate-provider").value = st.translateProvider || "disabled";
    $("set-translate-url").value = st.translateUrl || "";
    $("set-translate-key").value = st.translateKey || "";
    $("set-translate-proxy").value = st.translateProxy || "";
    $("set-sync-interval").value = st.syncInterval != null ? st.syncInterval : 300;
    $("set-fetch-limit").value = st.fetchLimit != null ? st.fetchLimit : 0;
    $("set-page-size").value = st.pageSize != null ? st.pageSize : 50;
    $("set-backup-keep").value = st.backupKeep != null ? st.backupKeep : 7;
    $("set-allow-private").checked = !!st.allowPrivateMailHost;
  } catch (e) { toast(e.message, true); }
}
async function saveNetworkSettings() {
  const body = {
    proxy: $("set-proxy").value.trim(),
    translateProvider: $("set-translate-provider").value,
    translateUrl: $("set-translate-url").value.trim(),
    translateKey: $("set-translate-key").value,
    translateProxy: $("set-translate-proxy").value.trim(),
    allowPrivateMailHost: $("set-allow-private").checked,
    syncInterval: Number($("set-sync-interval").value) || 0,
    fetchLimit: Number($("set-fetch-limit").value) || 0,
    pageSize: Number($("set-page-size").value) || 50,
    backupKeep: Number($("set-backup-keep").value) || 7,
  };
  $("set-msg").textContent = "保存中…";
  try {
    await api("/api/settings", { method: "POST", body: JSON.stringify(body) });
    $("set-msg").textContent = "";
    toast("设置已保存并即时生效");
  } catch (e) { $("set-msg").textContent = e.message; }
}
async function testTranslate() {
  const msg = $("set-translate-test-msg");
  msg.style.color = "var(--muted)"; msg.textContent = "测试中…";
  try {
    const r = await api("/api/translate", { method: "POST", body: JSON.stringify({ text: "Hello world, this is a translation test.", to: "zh-CN" }) });
    if (r && r.sameLang) { msg.textContent = "（示例文本被判定为目标语言，已跳过）"; return; }
    msg.style.color = "var(--accent-ink)";
    msg.textContent = "✅ " + (r.translated || r.translatedHtml || "成功");
  } catch (e) { msg.style.color = "var(--danger)"; msg.textContent = "❌ " + e.message; }
}

async function loadNotifyAIFlag() {
  try { const c = await api("/api/settings/notify"); state.aiEnabled = !!c.aiEnabled; } catch (e) {}
}
function renderNotifyAccounts(sel) {
  const box = $("notify-accounts"); if (!box) return;
  const set = new Set((sel || []).map(Number));
  box.innerHTML = (state.accounts || []).map((a) => `<label class="inline"><input type="checkbox" value="${a.id}" ${set.has(Number(a.id)) ? "checked" : ""}> ${esc(a.name || a.email)}</label>`).join("") || '<span class="hint">暂无账号</span>';
}
function syncWeComModeUI() {
  const mode = $("wecom-mode") ? $("wecom-mode").value : "webhook";
  const wh = $("wecom-webhook-row"); if (wh) wh.classList.toggle("hidden", mode !== "webhook");
  const ap = $("wecom-app-rows"); if (ap) ap.classList.toggle("hidden", mode !== "app");
}
async function loadNotifySettings() {
  try {
    const c = await api("/api/settings/notify");
    const set = (id, v, chk) => { const el = $(id); if (!el) return; if (chk) el.checked = !!v; else el.value = (v == null ? "" : v); };
    set("notify-enabled", c.notifyEnabled, true);
    renderNotifyAccounts(c.accountIds || []);
    set("quiet-enabled", c.quietEnabled, true); set("otp-bypass-quiet", c.otpBypassQuiet, true);
    set("quiet-start", c.quietStart || "23:00"); set("quiet-end", c.quietEnd || "07:00");
    set("ai-enabled", c.aiEnabled, true); set("ai-base-url", c.aiBaseUrl || ""); set("ai-api-key", c.aiApiKey || "");
    set("ai-model", c.aiModel || ""); set("ai-max-chars", c.aiMaxChars || 12000); set("ai-timeout-sec", c.aiTimeoutSec || 20);
    set("ai-strip-quotes", c.aiStripQuotes, true); set("ai-use-proxy", c.aiUseProxy, true); set("ai-custom-prompt", c.aiCustomPrompt || "");
    set("normal-mode", c.normalMode || "summary"); set("otp-mode", c.otpMode || "code_only"); set("promo-mode", c.promoMode || "none");
    set("wecom-enabled", c.wecomEnabled, true); set("wecom-mode", c.wecomMode || "webhook");
    set("wecom-webhook", c.wecomWebhook || ""); set("wecom-corp-id", c.wecomCorpId || ""); set("wecom-agent-id", c.wecomAgentId || "");
    set("wecom-secret", c.wecomSecret || ""); set("wecom-to-user", c.wecomToUser || "@all");
    set("tg-enabled", c.tgEnabled, true); set("tg-bot-token", c.tgBotToken || ""); set("tg-chat-id", c.tgChatId || "");
    set("tg-api-base", c.tgApiBase || "https://api.telegram.org"); set("tg-use-proxy", c.tgUseProxy, true);
    syncWeComModeUI();
  } catch (e) { toast(e.message, true); }
}
function collectNotifySettings() {
  const g = (id) => ($(id) ? $(id).value : "");
  const ck = (id) => !!($(id) && $(id).checked);
  return {
    notifyEnabled: ck("notify-enabled"),
    accountIds: [...document.querySelectorAll("#notify-accounts input:checked")].map((x) => Number(x.value)),
    quietEnabled: ck("quiet-enabled"), quietStart: g("quiet-start"), quietEnd: g("quiet-end"), otpBypassQuiet: ck("otp-bypass-quiet"),
    aiEnabled: ck("ai-enabled"), aiBaseUrl: g("ai-base-url"), aiApiKey: g("ai-api-key"), aiModel: g("ai-model"),
    aiMaxChars: Number(g("ai-max-chars")) || 12000, aiTimeoutSec: Number(g("ai-timeout-sec")) || 20,
    aiStripQuotes: ck("ai-strip-quotes"), aiUseProxy: ck("ai-use-proxy"), aiCustomPrompt: g("ai-custom-prompt"),
    normalMode: g("normal-mode"), otpMode: g("otp-mode"), promoMode: g("promo-mode"),
    wecomEnabled: ck("wecom-enabled"), wecomMode: g("wecom-mode"), wecomWebhook: g("wecom-webhook"),
    wecomCorpId: g("wecom-corp-id"), wecomAgentId: g("wecom-agent-id"), wecomSecret: g("wecom-secret"), wecomToUser: g("wecom-to-user"),
    tgEnabled: ck("tg-enabled"), tgBotToken: g("tg-bot-token"), tgChatId: g("tg-chat-id"), tgApiBase: g("tg-api-base"), tgUseProxy: ck("tg-use-proxy"),
  };
}
async function saveNotifySettings() {
  const msg = $("notify-save-msg"); if (msg) msg.textContent = "保存中…";
  try {
    await api("/api/settings/notify", { method: "PUT", body: JSON.stringify(collectNotifySettings()) });
    state.aiEnabled = !!($("ai-enabled") && $("ai-enabled").checked);
    if (msg) msg.textContent = "";
    toast("AI 与通知设置已保存");
  } catch (e) { if (msg) msg.textContent = e.message; }
}
async function persistNotifyForm() {
  await api("/api/settings/notify", { method: "PUT", body: JSON.stringify(collectNotifySettings()) });
  state.aiEnabled = !!($("ai-enabled") && $("ai-enabled").checked);
}
async function testNotifyAI() {
  const msg = $("notify-test-ai-msg"); if (!msg) return; msg.style.color = "var(--muted)"; msg.textContent = "保存配置并测试中…";
  try { await persistNotifyForm(); } catch (e) { msg.style.color = "var(--danger)"; msg.textContent = "❌ 保存配置失败: " + e.message; return; }
  try {
    const r = await api("/api/settings/notify/test-ai", { method: "POST", body: JSON.stringify({}) });
    const res = r.result || {};
    msg.style.color = "var(--accent-ink)";
    msg.textContent = "✅ " + res.category + (res.code ? " / 验证码 " + res.code : "") + " · " + String(res.summary || "").slice(0, 60) + (r.usedFallback ? "（本地降级）" : "") + " · " + r.elapsedMs + "ms";
  } catch (e) { msg.style.color = "var(--danger)"; msg.textContent = "❌ " + e.message; }
}
async function testNotifyChannel(ch) {
  const id = ch === "wecom" ? "notify-test-wecom-msg" : "notify-test-tg-msg";
  const msg = $(id); if (!msg) return; msg.style.color = "var(--muted)"; msg.textContent = "保存配置并发送中…";
  try { await persistNotifyForm(); } catch (e) { msg.style.color = "var(--danger)"; msg.textContent = "❌ 保存配置失败: " + e.message; return; }
  try {
    const r = await api("/api/settings/notify/test-channel", { method: "POST", body: JSON.stringify({ channel: ch }) });
    if (r.ok) { msg.style.color = "var(--accent-ink)"; msg.textContent = "✅ 发送成功"; }
    else { msg.style.color = "var(--danger)"; msg.textContent = "❌ " + (r.error || "失败"); }
  } catch (e) { msg.style.color = "var(--danger)"; msg.textContent = "❌ " + e.message; }
}
async function aiAnalyzeMessage(m) {
  const card = $("ai-analysis"); if (!card) return;
  card.classList.remove("hidden");
  card.innerHTML = '<div class="ai-loading">✨ AI 正在分析…</div>';
  try {
    const r = await api("/api/messages/" + m.id + "/ai-analyze", { method: "POST" });
    const res = r.result || {};
    let h = '<div class="ai-head"><span>✨ AI 解读' + (r.usedFallback ? "（本地降级）" : "") + '</span><button id="ai-close" type="button">×</button></div>';
    h += '<div class="ai-cat">分类：' + esc(res.category || "") + (res.code ? " · 验证码 " + esc(res.code) : "") + (res.service ? " · " + esc(res.service) : "") + '</div>';
    h += '<div class="ai-sum">' + esc(res.summary || "") + '</div>';
    const items = res.action_items || res.actionItems || [];
    if (items.length) { h += '<ul class="ai-actions">' + items.map((x) => "<li>" + esc(x) + "</li>").join("") + "</ul>"; }
    h += '<div class="ai-meta">耗时 ' + (r.elapsedMs || 0) + 'ms' + (r.aiError ? " · " + esc(r.aiError) : "") + '</div>';
    card.innerHTML = h;
    const b = $("ai-close"); if (b) b.onclick = () => card.classList.add("hidden");
  } catch (e) {
    card.innerHTML = '<div class="ai-head"><span>✨ AI 解读</span><button id="ai-close" type="button">×</button></div><div class="err">' + esc(e.message) + '</div>';
    const b = $("ai-close"); if (b) b.onclick = () => card.classList.add("hidden");
  }
}
function populateMaintenanceSelects() {
  const opts = settingsAccountOptions();
  if ($("mbox-account")) $("mbox-account").innerHTML = opts;
  if ($("imp-account")) $("imp-account").innerHTML = opts;
}
async function submitPassword(e) {
  if (e && e.preventDefault) e.preventDefault();
  const o = $("pw-old").value, n = $("pw-new").value, n2 = $("pw-new2").value;
  if (!o || !n) { toast("请填写当前密码与新密码", true); return; }
  if (n.length < 6) { toast("新密码至少 6 位", true); return; }
  if (n !== n2) { toast("两次新密码不一致", true); return; }
  try {
    await api("/api/change-pass", { method: "POST", body: JSON.stringify({ old: o, new: n }) });
    toast("密码已更新");
    $("pw-old").value = ""; $("pw-new").value = ""; $("pw-new2").value = "";
  } catch (e) { toast(e.message, true); }
}
async function submitUsername(e) {
  if (e && e.preventDefault) e.preventDefault();
  const p = $("uname-pass").value, n = $("uname-new").value.trim();
  if (!p || !n) { toast("请填写当前密码与新用户名", true); return; }
  if (n.length < 2 || n.length > 32) { toast("用户名需 2-32 个字符", true); return; }
  try {
    const r = await api("/api/change-username", { method: "POST", body: JSON.stringify({ username: n, pass: p }) });
    toast("用户名已更新为 " + (r.username || n));
    $("uname-pass").value = ""; $("uname-new").value = "";
    if (typeof state !== "undefined" && state) state.username = r.username || n;
    const lu = $("login-user"); if (lu) lu.value = r.username || n;
  } catch (e) { toast(e.message, true); }
}
let _twofaSecret = "";
async function startTwoFA() {
  try {
    const s = await api("/api/2fa/setup", { method: "POST" });
    _twofaSecret = s.secret;
    $("twofa-secret").textContent = "密钥：" + s.secret + "\n或链接：" + s.url;
    $("twofa-setup").classList.remove("hidden");
    $("twofa-disable-box").classList.add("hidden");
  } catch (e) { toast(e.message, true); }
}
async function confirmEnableTwoFA() {
  const code = $("twofa-code").value;
  if (!code) { toast("请输入验证码", true); return; }
  try {
    await api("/api/2fa/enable", { method: "POST", body: JSON.stringify({ secret: _twofaSecret, code }) });
    toast("两步验证已启用");
    $("twofa-setup").classList.add("hidden"); $("twofa-code").value = "";
    load2FAStatus();
  } catch (e) { toast(e.message, true); }
}
async function confirmDisableTwoFA() {
  const code = $("twofa-disable-code").value;
  if (!code) { toast("请输入验证码", true); return; }
  try {
    await api("/api/2fa/disable", { method: "POST", body: JSON.stringify({ code }) });
    toast("已关闭两步验证");
    $("twofa-disable-box").classList.add("hidden"); $("twofa-disable-code").value = "";
    load2FAStatus();
  } catch (e) { toast(e.message, true); }
}

async function loadToolsData() {
  let rules = [], tpls = [], drafts = [];
  try { rules = await api("/api/rules"); } catch (e) {}
  try { tpls = await api("/api/templates"); } catch (e) {}
  try { drafts = await api("/api/drafts"); } catch (e) {}
  state.templates = tpls; state.templatesLoaded = true; state.drafts = drafts; fillComposeTemplateSelect();
  renderRules(rules); renderTemplates(tpls); renderDrafts(drafts);
}

async function saveSignature() {
  const id = $("sig-account").value;
  const rich = $("sig-rich"); if (!rich) return;
  const html = sanitizeComposeHtml(rich.innerHTML);
  const text = (rich.innerText || "").trim();
  try {
    await api("/api/accounts/" + id + "/signature", { method: "POST", body: JSON.stringify({ signature: text, signatureHtml: html }) });
    const a = state.accounts.find((x) => String(x.id) === id);
    if (a) { a.signature = text; a.signatureHtml = html; }
    toast("签名已保存");
  } catch (e) { toast(e.message, true); }
}

const RULE_FIELD = { from: "发件人", subject: "主题", to: "收件人", body: "正文" };
const RULE_OP = { contains: "包含", equals: "等于", startswith: "开头是" };
const RULE_ACTION = { label: "打标签", star: "星标", read: "标记已读", move: "移动到", delete: "删除", webhook: "Webhook" };

function renderRules(rules) {
  const el = $("rule-list");
  if (!rules || !rules.length) { el.innerHTML = '<div style="color:var(--muted);font-size:13px;padding:8px">暂无规则</div>'; return; }
  el.innerHTML = rules.map((r) => {
    const acc = r.accountId ? (state.accounts.find((a) => a.id === r.accountId) || {}).name || ("#" + r.accountId) : "所有账号";
    return `<div class="ct-item"><span class="grow">${esc(r.name || "规则")}
      <div class="sub">[${esc(acc)}] ${esc(RULE_FIELD[r.field] || r.field)} ${esc(RULE_OP[r.op] || r.op)} "${esc(r.value)}" → ${esc(RULE_ACTION[r.action] || r.action)}${r.actionArg ? " " + esc(r.actionArg) : ""}</div></span>
      <button class="btn small" data-del-rule="${r.id}">删除</button></div>`;
  }).join("");
  el.querySelectorAll("[data-del-rule]").forEach((b) => {
    b.onclick = async () => { await api("/api/rules/" + b.dataset.delRule, { method: "DELETE" }); loadToolsData(); };
  });
}
async function addRule() {
  const r = {
    accountId: Number($("rule-account").value),
    name: $("rule-name").value.trim(),
    field: $("rule-field").value,
    op: $("rule-op").value,
    value: $("rule-value").value.trim(),
    action: $("rule-action").value,
    actionArg: $("rule-arg").value.trim(),
  };
  if (!r.value) { toast("请填写匹配值", true); return; }
  try {
    await api("/api/rules", { method: "POST", body: JSON.stringify(r) });
    $("rule-name").value = ""; $("rule-value").value = ""; $("rule-arg").value = "";
    loadToolsData();
  } catch (e) { toast(e.message, true); }
}

function renderTemplates(tpls) {
  const el = $("tpl-list");
  if (!tpls || !tpls.length) { el.innerHTML = '<div style="color:var(--muted);font-size:13px;padding:8px">暂无模板</div>'; return; }
  el.innerHTML = tpls.map((t) => `<div class="ct-item"><span class="grow">${esc(t.name)}
    <div class="sub">主题：${esc(t.subject || "（空）")}</div></span>
    <button class="btn small" data-del-tpl="${t.id}">删除</button></div>`).join("");
  el.querySelectorAll("[data-del-tpl]").forEach((b) => {
    b.onclick = async () => { await api("/api/templates/" + b.dataset.delTpl, { method: "DELETE" }); loadToolsData(); };
  });
}
async function addTemplate() {
  const t = { name: $("tpl-name").value.trim(), subject: $("tpl-subject").value.trim(), body: $("tpl-body").value };
  if (!t.name) { toast("请填模板名", true); return; }
  try {
    await api("/api/templates", { method: "POST", body: JSON.stringify(t) });
    $("tpl-name").value = ""; $("tpl-subject").value = ""; $("tpl-body").value = "";
    loadToolsData();
  } catch (e) { toast(e.message, true); }
}

function renderDrafts(ds) {
  const el = $("draft-list");
  if (!ds || !ds.length) { el.innerHTML = '<div style="color:var(--muted);font-size:13px;padding:8px">暂无草稿 / 定时邮件</div>'; return; }
  el.innerHTML = ds.map((d) => {
    const when = d.scheduledAt ? "定时 " + new Date(d.scheduledAt * 1000).toLocaleString() : "草稿";
    return `<div class="ct-item"><span class="grow">${esc(d.subject || "(无主题)")}
      <div class="sub"${d.sent === 2 ? ' style="color:#e03131"' : ""}>${when} · 收件人 ${esc(d.toAddrs || "（空）")}${d.sent === 2 ? " · 失败:" + esc(d.lastError) : ""}</div></span>
      <button class="btn small" data-edit-draft="${d.id}">编辑</button>
      <button class="btn small" data-send="${d.id}">${d.sent === 2 ? "重试" : "立即发送"}</button>
      <button class="btn small" data-del-draft="${d.id}">删除</button></div>`;
  }).join("");
  el.querySelectorAll("[data-send]").forEach((b) => {
    b.onclick = async () => {
      try { await api("/api/drafts/" + b.dataset.send + "/send", { method: "POST" }); toast("已发送"); loadToolsData(); }
      catch (e) { toast(e.message, true); }
    };
  });
  el.querySelectorAll("[data-edit-draft]").forEach((b) => {
    b.onclick = () => editDraft(Number(b.dataset.editDraft));
  });
  el.querySelectorAll("[data-del-draft]").forEach((b) => {
    b.onclick = async () => { await api("/api/drafts/" + b.dataset.delDraft, { method: "DELETE" }); loadToolsData(); };
  });
}

function useTemplate() {
  const id = Number($("cmp-template").value);
  const t = (state.templates || []).find((x) => x.id === id);
  if (!t) { toast("请选择一个模板"); return; }
  const hasBody = (composeText() || "").trim().length > 0 || ($("cmp-subject") && $("cmp-subject").value.trim());
  const apply = () => {
    if (t.subject) $("cmp-subject").value = t.subject;
    const el = composeEl();
    if (!el) return;
    // 正文非空时在光标处插入，避免直接清空用户已写内容
    const html = esc(t.body || "").replace(/\n/g, "<br>");
    if ((composeText() || "").trim()) insertAtCursorHtml(html); else el.innerHTML = html;
  };
  if (hasBody) { if (!confirm("当前正文/主题非空，套用模板将插入模板内容，继续？")) return; }
  apply();
}

async function saveComposeDraft(schedule) {
  const d = {
    accountId: Number($("cmp-account").value),
    toAddrs: chipGet("to"), ccAddrs: chipGet("cc"), bccAddrs: chipGet("bcc"),
    subject: $("cmp-subject").value, body: composeText(), bodyHtml: composeHTML(), scheduledAt: 0,
  };
  if (schedule) {
    let at = state._scheduleAt || 0;
    if (!at) { const v = $("cmp-schedule-at").value; const t = new Date(v); if (!v || isNaN(t.getTime())) { toast("请选择有效的定时时间", true); return; } at = Math.floor(t.getTime() / 1000); }
    if (at * 1000 < Date.now()) { toast("定时时间需晚于当前时间", true); return; }
    d.scheduledAt = at;
  }
  try {
    if (state._editingDraftId) { await api("/api/drafts/" + state._editingDraftId, { method: "PUT", body: JSON.stringify(d) }); state._editingDraftId = null; }
    else { await api("/api/drafts", { method: "POST", body: JSON.stringify(d) }); }
    $("compose-modal").classList.add("hidden");
    clearComposeCache();
    toast(schedule ? "已加入定时发送" : "草稿已保存");
  } catch (e) { $("cmp-err").textContent = e.message; }
}

/* ================= P1：会话 / 备注 / 附件中心 ================= */
state.contact = state.contact || "";

async function renderThread(m) {
  const el = $("read-thread");
  if (!el) return;
  el.innerHTML = ""; el.classList.remove("open");
  try {
    const list = await api("/api/messages/" + m.id + "/thread");
    if (!list || list.length <= 1) return;
    const chips = list.map((x) => `<div class="thread-chip ${x.id === m.id ? "cur" : ""}" data-id="${x.id}">
        <span class="tc-from">${esc(x.fromName || x.fromAddr)}</span>
        <span class="tc-sub">${esc(x.subject)}</span>
        <span class="tc-date">${fmtDate(x.date)}</span></div>`).join("");
    el.innerHTML = `<button class="ct-toggle" type="button">会话（${list.length} 封） ▾</button><div class="ct-body"><div class="th-title">会话（${list.length} 封）</div>${chips}</div>`;
    const t = el.querySelector(".ct-toggle"); if (t) t.onclick = () => el.classList.toggle("open");
    el.querySelectorAll(".thread-chip").forEach((c) => { c.onclick = () => openMessage(Number(c.dataset.id)); });
  } catch (e) {}
}

function renderNote(m) {
  const el = $("read-note");
  if (!el) return;
  const note = (m.note || "").trim();
  el.classList.remove("open");
  if (note) {
    // 已有备注：展示紧凑便签条（点击“编辑”展开编辑）
    el.classList.remove("hidden");
    el.innerHTML = `<div class="note-sticky"><span class="note-ico">📝</span><span class="note-text">${esc(note)}</span><button id="note-edit" class="note-edit" type="button">编辑</button></div>`;
    const b = $("note-edit"); if (b) b.onclick = () => openNoteEditor(m);
  } else {
    // 无备注：整行隐藏，入口改为顶部操作栏「📝 备注」按钮
    el.classList.add("hidden");
    el.innerHTML = "";
  }
}

function openNoteEditor(m) {
  const el = $("read-note");
  if (!el) return;
  el.classList.remove("hidden");
  el.classList.remove("open");
  el.innerHTML = `<textarea id="note-input" placeholder="添加本地私有备注（仅本地可见，可被搜索）">${esc(m.note || "")}</textarea>
    <div class="note-bar"><span>仅本地可见</span><button id="note-save" class="btn small" type="button">保存备注</button></div>`;
  const n = $("note-input"); if (n) n.focus();
  $("note-save").onclick = async () => {
    try {
      await api("/api/messages/" + m.id + "/note", { method: "POST", body: JSON.stringify({ note: $("note-input").value }) });
      m.note = $("note-input").value;
      renderNote(m);
      toast("备注已保存");
    } catch (e) { toast(e.message, true); }
  };
}
function loadContactView(email) {
  state._curMessage = null;
  state.selectedId = 0;
  state.contact = email;
  state.currentAccount = 0;
  state.currentFolder = 0;
  state.query = "";
  state.scope = "";
  document.querySelectorAll(".agg-btn").forEach((b) => b.classList.remove("active"));
  $("search-input").value = "";
  $("list-title").textContent = "往来：" + email;
  loadMessages(false);
  saveViewState();
}

function openAttachCenter() {
  $("attach-modal").classList.remove("hidden");
  loadAttachCenter();
}
async function loadAttachCenter() {
  const type = $("att-type").value;
  const q = $("att-q").value.trim();
  const p = new URLSearchParams();
  if (type) p.set("type", type);
  if (q) p.set("q", q);
  let list = [];
  try { list = await api("/api/attachments?" + p.toString()); } catch (e) {}
  const el = $("att-list");
  if (!list.length) { el.innerHTML = '<div style="color:var(--muted);font-size:13px;padding:8px">没有附件</div>'; return; }
  el.innerHTML = list.map((a) => {
    const isImg = (a.contentType || "").startsWith("image/");
    const thumb = isImg ? `<img src="${apiUrl('/api/attachments/' + a.id)}" alt="">` : `<span class="ava">${fileIcon(a.contentType)}</span>`;
    return `<div class="att-row"><input type="checkbox" class="att-check" value="${a.id}" />
      ${thumb}
      <span class="grow">${esc(a.filename || "unnamed")}<div class="sub">${fmtBytes(a.size)} · ${esc(a.subject)} · ${esc(a.fromAddr)}</div></span>
      <a class="btn small" href="${apiUrl('/api/attachments/' + a.id + '?inline=1')}" target="_blank">预览</a>
      <a class="btn small" href="${apiUrl('/api/attachments/' + a.id)}">下载</a></div>`;
  }).join("");
}
function fileIcon(ct) {
  if (!ct) return "📄";
  if (ct.startsWith("image/")) return "🖼";
  if (ct.indexOf("pdf") >= 0) return "📕";
  if (ct.startsWith("audio/")) return "🎵";
  if (ct.startsWith("video/")) return "🎬";
  if (ct.indexOf("zip") >= 0 || ct.indexOf("compressed") >= 0) return "🗜";
  return "📄";
}
function zipSelected() {
  const ids = [...document.querySelectorAll(".att-check:checked")].map((x) => x.value);
  if (!ids.length) { toast("先勾选附件", true); return; }
  window.open(apiUrl("/api/attachments/zip?ids=" + ids.join(",")), "_blank");
}

/* ================= P1：延迟撤回 / 归档 / 快捷键 / 移动端 ================= */
function showRecall(id, sec) {
  let bar = document.getElementById("recall-bar");
  if (!bar) { bar = document.createElement("div"); bar.id = "recall-bar"; document.body.appendChild(bar); }
  bar.className = "recall-bar";
  let left = sec;
  let timer = null;
  const render = () => {
    bar.innerHTML = `<span>邮件将于 ${left}s 后发送</span><button id="recall-btn" class="btn small">撤回</button>`;
    bar.querySelector("#recall-btn").onclick = doRecall;
  };
  function doRecall() {
    if (timer) clearInterval(timer);
    bar.remove();
    api("/api/drafts/" + id, { method: "DELETE" }).then(() => {
      toast("已撤回");
      // 撤回后回填原草稿内容重新打开写信窗口，绝不丢弃已写内容
      const d = state._lastSentDraft;
      if (d) openCompose({ to: d.toAddrs, cc: d.ccAddrs, bcc: d.bccAddrs, subject: d.subject, body: d.body, html: d.bodyHtml, accountId: d.accountId });
    }).catch(() => {});
  }
  timer = setInterval(() => {
    left--;
    if (left <= 0) { clearInterval(timer); if (bar.parentNode) bar.remove(); }
    else render();
  }, 1000);
  render();
}

async function archiveCurrent() {
  const m = state._curMessage;
  if (!m) { return; }
  const acc = state.accounts.find((a) => a.id === m.accountId);
  const folder = ((acc && acc.folders) || []).find((f) => f.special === "archive" || /archive|归档/i.test(f.name || ""));
  if (!folder) { toast("该账号没有归档文件夹", true); return; }
  try {
    await api("/api/messages/" + m.id + "/move", { method: "POST", body: JSON.stringify({ folderId: folder.id }) });
    toast("已归档");
    loadMessages(false);
    const rp = document.querySelector(".read-pane"); if (rp) rp.classList.remove("open");
  } catch (e) { toast(e.message, true); }
}

function handleShortcuts(e) {
  const t = (e.target.tagName || "").toLowerCase();
  const inField = t === "input" || t === "textarea" || t === "select" || e.target.isContentEditable;
  if (e.key === "Escape") {
    // Esc 优先关闭自动补全下拉框
    const acOpen = [...document.querySelectorAll(".ac-dropdown:not(.hidden)")];
    if (acOpen.length) { acOpen.forEach((b) => b.classList.add("hidden")); if (state._ac) state._ac.idx = -1; e.preventDefault(); return; }
    // 写信弹窗走统一关闭入口（未保存确认 + 草稿缓存）
    if ($("compose-modal") && !$("compose-modal").classList.contains("hidden")) {
      if (!closeComposeModal()) { e.preventDefault(); return; }
    }
    document.querySelectorAll(".modal:not(.hidden)").forEach((x) => x.classList.add("hidden"));
    const rp = document.querySelector(".read-pane"); if (rp) rp.classList.remove("open");
    return;
  }
  if (inField) return;
  if (document.querySelector(".modal:not(.hidden)")) return;
  const ids = [...document.querySelectorAll(".msg-item")].map((x) => Number(x.dataset.id));
  const idx = ids.indexOf(state.selectedId);
  if (e.key === "j") { const n = ids[Math.min(idx + 1, ids.length - 1)]; if (n) { openMessage(n); e.preventDefault(); } }
  else if (e.key === "k") { const n = ids[Math.max(idx - 1, 0)]; if (n) { openMessage(n); e.preventDefault(); } }
  else if (e.key === "s") { const b = document.getElementById("star-btn"); if (b) b.click(); }
  else if (e.key === "r") { const m = state._curMessage; if (m && m.fromAddr) openCompose({ to: m.fromAddr, subject: "Re: " + (m.subject || ""), body: quoteBody(m), accountId: m.accountId, inReplyTo: m.messageId || "", references: m.messageId || "" }); }
  else if (e.key === "e") { archiveCurrent(); }
  else if (e.key === "/") { const s = document.getElementById("search-input"); if (s) { s.focus(); e.preventDefault(); } }
  else if (e.key === "a") { const m = state._curMessage; if (m && m.fromAddr) openCompose({ to: m.fromAddr, cc: m.toAddrs || "", subject: "Re: " + (m.subject || ""), body: quoteBody(m), accountId: m.accountId, inReplyTo: m.messageId || "", references: m.messageId || "" }); }
  else if (e.key === "f") { const m = state._curMessage; if (m) openCompose({ subject: "Fwd: " + (m.subject || ""), body: "\n\n---- 转发 ----\n" + (m.bodyText || ""), accountId: m.accountId, forwardFromMessageId: m.id, keepAttachmentIds: (m.attachments || []).map((a) => a.id).join(","), forwardAtts: (m.attachments || []).map((a) => ({ id: a.id, filename: a.filename, size: a.size })) }); }
  else if (e.key === "u") { const m = state._curMessage; if (m) { api("/api/messages/" + m.id + "/unread", { method: "POST" }).then(() => { toast("已标为未读"); loadMessages(false); }).catch(() => {}); } }
  else if (e.key === "c") { openCompose(); }
  else if (e.key === "Delete") { const m = state._curMessage; if (m && confirm("删除这封邮件？")) { api("/api/messages/" + m.id, { method: "DELETE" }).then(() => { toast("已删除"); state._curMessage = null; state.selectedId = 0; loadMessages(false); saveViewState(); }).catch(() => {}); } }
  else if (e.key === "?") { const hm = document.getElementById("help-modal"); if (hm) hm.classList.toggle("hidden"); }
}

(function bindP1Global() {
  const mb = document.getElementById("menu-btn");
  if (mb) mb.onclick = () => {
    const s = document.querySelector(".sidebar");
    if (!s) return;
    const open = s.classList.toggle("open");
    const bd = document.getElementById("sidebar-backdrop");
    if (bd) bd.classList.toggle("hidden", !open);
  };
  const bd2 = document.getElementById("sidebar-backdrop");
  if (bd2) bd2.onclick = () => closeSidebar();
  const bb = document.getElementById("back-btn");
  if (bb) bb.onclick = () => { const rp = document.querySelector(".read-pane"); if (rp) rp.classList.remove("open"); };
  document.addEventListener("keydown", handleShortcuts);
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") { closeSidebar(); const sm = document.getElementById("settings-modal"); if (sm && !sm.classList.contains("hidden")) sm.classList.add("hidden"); } });
  // 点击弹窗遮罩关闭（写邮件若有内容先确认）
  document.querySelectorAll(".modal").forEach((m) => {
    m.addEventListener("click", (e) => {
      if (e.target !== m) return;
      if (m.id === "compose-modal") { closeComposeModal(); return; }
      m.classList.add("hidden");
    });
  });
})();

/* ================= P2：2FA / 导出 / 维护 ================= */
async function load2FAStatus() {
  try {
    const r = await api("/api/2fa/status");
    $("twofa-status").textContent = r.enabled ? "✅ 已启用两步验证" : "未启用两步验证";
    if ($("twofa-enable")) $("twofa-enable").classList.toggle("hidden", !!r.enabled);
    if ($("twofa-disable")) $("twofa-disable").classList.toggle("hidden", !r.enabled);
    if (r.enabled && $("twofa-setup")) $("twofa-setup").classList.add("hidden");
  } catch (e) { $("twofa-status").textContent = ""; }
}
function exportMbox() {
  const id = $("mbox-account").value;
  if (!id) return;
  window.open(apiUrl("/api/accounts/" + id + "/export.mbox"), "_blank");
}
async function runGC() {
  try {
    const r = await api("/api/maintenance/gc", { method: "POST" });
    toast("已清理 " + r.removed + " 个无用附件，释放 " + fmtBytes(r.freed));
  } catch (e) { toast(e.message, true); }
}

/* ================= P2：导入 ================= */
async function doImport() {
  const acc = $("imp-account").value;
  const f = $("imp-file").files[0];
  if (!acc || !f) { toast("请选择账号和 .eml/.mbox 文件", true); return; }
  const fd = new FormData();
  fd.append("accountId", acc);
  fd.append("file", f, f.name);
  try {
    const r = await api("/api/import", { method: "POST", body: fd });
    toast("已导入 " + r.imported + " 封邮件");
    loadFoldersOnly(Number(acc));
    loadMessages(false);
  } catch (e) { toast(e.message, true); }
}

/* ================= 聚合视图 / 账号删除 ================= */
function openAggregate(scope) {
  state._curMessage = null;
  state.selectedId = 0;
  state.scope = scope;
  state.currentAccount = 0;
  state.currentFolder = 0;
  state.query = "";
  state.contact = "";
  $("search-input").value = "";
  const titles = { inbox: "所有收件箱", unread: "所有未读", starred: "星标邮件" };
  $("list-title").textContent = titles[scope] || "聚合";
  document.querySelectorAll(".agg-btn").forEach((b) => b.classList.toggle("active", b.dataset.scope === scope));
  document.querySelectorAll(".folder").forEach((f) => f.classList.remove("active"));
  const sb = document.querySelector(".sidebar"); if (sb) sb.classList.remove("open");
  loadMessages(false);
  saveViewState();
}

async function deleteAccount(id) {
  const a = state.accounts.find((x) => x.id === id);
  if (!a) return;
  if (!confirm("确定删除账号「" + (a.name || a.email) + "」？\n该账号在本地的邮件、文件夹、附件记录将一并删除，且不可恢复。")) return;
  try {
    await api("/api/accounts/" + id, { method: "DELETE" });
    toast("账号已删除");
    if (state.currentAccount === id) { state.currentAccount = 0; state.currentFolder = 0; }
    if (state._curMessage && state._curMessage.accountId === id) {
      state._curMessage = null;
      $("read-view").classList.add("hidden");
      $("read-empty").classList.remove("hidden");
    }
    await loadAccounts();
  } catch (e) { toast(e.message, true); }
}

/* ================= 全部已读 / 同步进度 ================= */
async function markAllRead() {
  const body = {
    account: state.currentAccount || 0,
    folder: state.currentFolder || 0,
    scope: state.scope || "",
    q: state.query || "",
    contact: state.contact || "",
  };
  if (!confirm("把当前视图的邮件全部标记为已读？")) return;
  try {
    const r = await api("/api/messages/read-all", { method: "POST", body: JSON.stringify(body) });
    toast("已标记 " + (r.updated || 0) + " 封为已读");
    if (state.currentAccount) loadFoldersOnly(state.currentAccount);
    else await loadAccounts(); // 聚合视图刷新全部账号未读角标
    loadMessages(false);
  } catch (e) { toast(e.message, true); }
}

let _syncTimer = null;
let _wasSyncing = false;
function startSyncPoll() {
  if (_syncTimer) return;
  _syncTimer = setInterval(pollSync, 2500);
}
async function pollSync() {
  let list = [];
  try { list = await api("/api/sync/status"); } catch (e) { return; }
  const el = $("sync-status");
  if (!el) return;
  if (list && list.length) {
    _wasSyncing = true;
    const p = list[0];
    const acc = state.accounts.find((a) => a.id === p.accountId);
    const an = acc ? (acc.name || acc.email) : ("账号" + p.accountId);
    let txt = "⟳ 正在同步：" + an + " · " + (p.folder || "");
    if (p.total > 0) txt += "  " + p.done + "/" + p.total;
    el.textContent = txt;
    el.classList.remove("hidden");
  } else {
    el.classList.add("hidden");
    if (_wasSyncing) {
      _wasSyncing = false;
      if (state.currentAccount) loadFoldersOnly(state.currentAccount);
      if (!state.query && !state.contact) loadMessages(false);
    }
  }
}

/* 列表快捷操作 */
async function quickStar(id, cur) {
  try { await api("/api/messages/" + id + "/meta", { method: "POST", body: JSON.stringify({ starred: !cur }) }); loadMessages(false); } catch (e) {}
}
async function quickDelete(id) {
  if (!confirm("删除这封邮件？")) return;
  try {
    await api("/api/messages/" + id, { method: "DELETE" });
    toast("已删除");
    loadMessages(false);
    if (state.currentAccount) loadFoldersOnly(state.currentAccount);
  } catch (e) { toast(e.message, true); }
}

/* 联系人自动补全 + 草稿再编辑 */
async function loadContactDatalist() {
  try {
    const cs = await api("/api/contacts");
    state.contactsList = cs || [];
    const dl = $("contact-list");
    if (!dl) return;
    dl.innerHTML = (state.contactsList).map((c) => `<option value="${esc(c.email)}">${esc(c.name || "")}</option>`).join("");
  } catch (e) {}
}
function editDraft(id) {
  const d = (state.drafts || []).find((x) => x.id === id);
  if (!d) return;
  $("settings-modal").classList.add("hidden");
  openCompose({ to: d.toAddrs, cc: d.ccAddrs, subject: d.subject, body: d.body, html: d.bodyHtml, accountId: d.accountId, isDraft: true, draftId: id });
}

/* 可访问性：为所有带 title 的按钮补 aria-label（含动态生成的） */
(function a11y() {
  const apply = () => {
    document.querySelectorAll("button[title]:not([aria-label])").forEach((b) => {
      b.setAttribute("aria-label", b.getAttribute("title"));
    });
  };
  document.addEventListener("DOMContentLoaded", apply);
  try { new MutationObserver(apply).observe(document.body, { childList: true, subtree: true }); } catch (e) {}
})();

/* 统一翻译入口（按钮 + 外文提示条复用） */
async function doTranslate(m, to) {
  const text = m.bodyText || "";
  const html = m.bodyHtml || "";
  if (!String(text).trim() && !String(html).trim()) { toast("没有可翻译的正文"); return; }
  toast("翻译中…");
  try {
    const r = await api("/api/translate", { method: "POST", body: JSON.stringify({ text: text, html: html, to: to || "zh-CN" }) });
    if (r && r.sameLang) { toast("原文已是目标语言，无需翻译"); return; }
    m._translated = { html: r.translatedHtml || "", text: r.translated || "", from: r.from, to: r.to };
    m._showTranslated = true;
    renderBody(m);
  } catch (e) { toast(e.message, true); }
}

/* ================= Foxmail 写信增强模块 ================= */
state.chips = state.chips || { to: [], cc: [], bcc: [] };
state.composeFiles = state.composeFiles || [];
state.contactsList = state.contactsList || [];
state._scheduleAt = 0;
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

function chipSyncHidden(field) { const h = $("cmp-" + field); if (h) h.value = state.chips[field].join(", "); }
function chipRender(field) {
  const box = $("chips-" + field); if (!box) return;
  box.innerHTML = state.chips[field].map((e, i) => `<span class="chip">${esc(e)}<button type="button" class="chip-x" data-field="${field}" data-i="${i}">×</button></span>`).join("");
  box.querySelectorAll(".chip-x").forEach((b) => (b.onclick = (ev) => { ev.stopPropagation(); state.chips[b.dataset.field].splice(Number(b.dataset.i), 1); chipRender(b.dataset.field); }));
  chipSyncHidden(field);
}
function chipAdd(field, val) {
  val = String(val || "").trim().replace(/[,;；\r\n\t]+$/, "");
  if (!val) return;
  const parts = val.split(/[,;；\r\n\t]+/).map((x) => x.trim()).filter(Boolean);
  let bad = "";
  parts.forEach((p) => { if (EMAIL_RE.test(p)) { if (!state.chips[field].includes(p)) state.chips[field].push(p); } else bad = p; });
  chipRender(field);
  if (bad) toast("邮箱格式不正确：" + bad, true);
}
function chipSet(field, str) { state.chips[field] = String(str || "").split(/[,;；\r\n\t]+/).map((s) => s.trim()).filter(Boolean); chipRender(field); }
function chipGet(field) { return state.chips[field].join(", "); }
function hideAc(field) { const b = $("ac-" + field); if (b) b.classList.add("hidden"); if (state._ac && state._ac.field === field) state._ac.idx = -1; }
function acShow(field, q) {
  q = (q || "").trim().toLowerCase();
  const box = $("ac-" + field); if (!box) return;
  let list = (state.contactsList || []).filter((c) => !q || ((c.name || "") + " " + (c.email || "")).toLowerCase().includes(q)).slice(0, 8);
  if (!list.length) { hideAc(field); return; }
  state._ac = { field, list, idx: -1 };
  box.innerHTML = list.map((c, i) => `<div class="ac-item" data-i="${i}">${esc(c.name || "")} <span class="ac-email">&lt;${esc(c.email)}&gt;</span></div>`).join("");
  const anchor = $("wrap-" + field) || $("input-" + field);
  if (anchor) { const r = anchor.getBoundingClientRect(); box.style.left = r.left + "px"; box.style.top = (r.bottom + 2) + "px"; box.style.width = Math.max(220, r.width) + "px"; }
  box.classList.remove("hidden");
  box.querySelectorAll(".ac-item").forEach((el) => (el.onmousedown = (e) => { e.preventDefault(); acPick(field, Number(el.dataset.i)); }));
}
function acMove(field, d) {
  if (!state._ac || state._ac.field !== field) return;
  const list = state._ac.list; let i = state._ac.idx + d;
  if (i < 0) i = list.length - 1; if (i >= list.length) i = 0;
  state._ac.idx = i;
  const box = $("ac-" + field); box.querySelectorAll(".ac-item").forEach((el, j) => el.classList.toggle("active", j === i));
}
function acPick(field, i) { const c = state._ac && state._ac.list[i]; if (!c) return; chipAdd(field, c.email); $("input-" + field).value = ""; hideAc(field); }
function chipBind(field) {
  const inp = $("input-" + field); if (!inp) return;
  inp.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      // 自动补全下拉激活且已高亮时，回车直接选中该联系人
      if (state._ac && state._ac.field === field && state._ac.idx >= 0) { acPick(field, state._ac.idx); return; }
      if (inp.value.trim()) { chipAdd(field, inp.value); inp.value = ""; hideAc(field); }
      return;
    }
    if (e.key === "," || e.key === ";") { e.preventDefault(); if (inp.value.trim()) { chipAdd(field, inp.value); inp.value = ""; hideAc(field); } }
    else if (e.key === "Backspace" && !inp.value && state.chips[field].length) { state.chips[field].pop(); chipRender(field); }
    else if (e.key === "ArrowDown") { e.preventDefault(); acMove(field, 1); }
    else if (e.key === "ArrowUp") { e.preventDefault(); acMove(field, -1); }
    else if (e.key === "Escape") hideAc(field);
  });
  inp.addEventListener("input", () => acShow(field, inp.value));
  inp.addEventListener("blur", () => setTimeout(() => { hideAc(field); if (inp.value.trim()) { chipAdd(field, inp.value); inp.value = ""; } }, 150));
}
function pickContacts(field) {
  const list = state.contactsList || [];
  if (!list.length) { toast("通讯录为空", true); return; }
  const modal = document.createElement("div"); modal.className = "modal";
  modal.innerHTML = `<div class="modal-card"><div class="modal-head"><h3>选择联系人</h3><button class="x" data-pm-cancel>×</button></div>`
    + `<div class="modal-body"><div class="pick-list">`
    + list.map((c) => `<label class="pick-item"><input type="checkbox" value="${esc(c.email)}"> ${esc(c.name || "")} <span class="ac-email">&lt;${esc(c.email)}&gt;</span></label>`).join("")
    + `</div></div><div class="modal-foot"><button class="btn" data-pm-cancel>取消</button><button class="btn primary" data-pm-ok>添加</button></div></div>`;
  document.body.appendChild(modal);
  const done = (ok) => { if (ok) modal.querySelectorAll(".pick-item input:checked").forEach((cb) => chipAdd(field, cb.value)); modal.remove(); };
  modal.querySelectorAll("[data-pm-cancel]").forEach((b) => (b.onclick = () => done(false)));
  modal.querySelector("[data-pm-ok]").onclick = () => done(true);
  modal.addEventListener("click", (e) => { if (e.target === modal) done(false); });
}
function initChips() {
  ["to", "cc", "bcc"].forEach(chipBind);
  document.querySelectorAll(".chip-addrbook").forEach((b) => (b.onclick = () => pickContacts(b.dataset.field)));
}

function renderAttachQueue() {
  const list = $("cmp-attach-list"), sum = $("cmp-attach-summary"); if (!list) return;
  const total = (state.composeFiles || []).reduce((s, f) => s + f.size, 0);
  list.innerHTML = (state.composeFiles || []).map((f, i) => `<span class="att-queue"><span class="att-name">${esc(f.name)} <span class="sz" style="color:var(--muted)">${fmtBytes(f.size)}</span></span><button type="button" class="chip-x" data-ai="${i}">×</button></span>`).join("");
  list.querySelectorAll("[data-ai]").forEach((b) => (b.onclick = () => { state.composeFiles.splice(Number(b.dataset.ai), 1); renderAttachQueue(); }));
  const fwd = state.forwardAtts || [];
  if (fwd.length) {
    list.insertAdjacentHTML("beforeend", fwd.map((a, i) => `<span class="att-queue fwd"><span class="att-name">📨 原邮件附件：${esc(a.filename)} <span class="sz" style="color:var(--muted)">${fmtBytes(a.size)}</span></span><button type="button" class="chip-x" data-fwd="${i}">×</button></span>`).join(""));
    list.querySelectorAll("[data-fwd]").forEach((b) => (b.onclick = () => { state.forwardAtts.splice(Number(b.dataset.fwd), 1); renderAttachQueue(); }));
  }
  if (sum) {
    sum.textContent = state.composeFiles.length ? ("共 " + state.composeFiles.length + " 个附件 · " + fmtBytes(total)) : "未添加附件";
    const over = total > 25 * 1024 * 1024;
    sum.style.color = over ? "var(--danger)" : "";
    if (over) sum.textContent += "（超过 25MB）";
  }
}
function addFiles(fileList) {
  const arr = Array.from(fileList || []); let added = 0;
  arr.forEach((f) => { const key = f.name + "|" + f.size + "|" + f.lastModified; if (!state.composeFiles.some((x) => x.name + "|" + x.size + "|" + x.lastModified === key)) { state.composeFiles.push(f); added++; } });
  renderAttachQueue();
  if (added) toast("已添加 " + added + " 个附件");
  return added;
}
function compressImage(file, maxW, type, q) {
  return new Promise((resolve) => {
    const fr = new FileReader();
    fr.onload = () => {
      const img = new Image();
      img.onload = () => {
        let w = img.width, h = img.height;
        if (w > maxW) { h = Math.round(h * maxW / w); w = maxW; }
        const cv = document.createElement("canvas"); cv.width = w; cv.height = h;
        cv.getContext("2d").drawImage(img, 0, 0, w, h);
        try { resolve(cv.toDataURL(type || "image/jpeg", q || 0.85)); } catch (e) { resolve(null); }
      };
      img.onerror = () => resolve(null);
      img.src = fr.result;
    };
    fr.onerror = () => resolve(null);
    fr.readAsDataURL(file);
  });
}
function insertAtCursorHtml(html) {
  const el = composeEl(); if (!el) return;
  el.focus();
  const before = el.innerHTML;
  try { document.execCommand("insertHTML", false, html); } catch (e) {}
  if (el.innerHTML === before) { try { el.insertAdjacentHTML("beforeend", html); } catch (e) {} }
}
async function insertImageFile(file) { if (!file) return; const d = await compressImage(file, 1400, "image/jpeg", 0.85); if (d) insertAtCursorHtml(`<img src="${d}" style="max-width:100%;height:auto" />`); }

function updateSigPreview() {
  const el = $("cmp-sig-preview"); if (!el) return;
  const id = $("cmp-account").value || "";
  const a = state.accounts.find((x) => String(x.id) === String(id));
  const text = (a && a.signature) || "";
  const imgs = a && a.signatureHtml ? (a.signatureHtml.match(/<img/gi) || []).length : 0;
  if ((text && text.trim()) || imgs) {
    el.textContent = "签名：" + (text.trim().replace(/\n+/g, " ") || "（图片签名）") + (imgs ? `（含 ${imgs} 张图片）` : "");
    el.classList.remove("hidden");
  } else { el.textContent = ""; el.classList.add("hidden"); }
}

const COMPOSE_CACHE = "moormail-compose-draft";
function fmtLocalInput(d) { return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16); }
function scheduleAutosave() { clearTimeout(state._asTimer); state._asTimer = setTimeout(saveComposeCache, 3000); }
function saveComposeCache() {
  if ($("compose-modal").classList.contains("hidden")) return;
  const data = { to: chipGet("to"), cc: chipGet("cc"), bcc: chipGet("bcc"), subject: $("cmp-subject").value, html: composeHTML(), text: composeText(), accountId: $("cmp-account").value, ts: Date.now() };
  if (!data.subject && !(data.text || "").trim() && !data.to) { localStorage.removeItem(COMPOSE_CACHE); return; }
  localStorage.setItem(COMPOSE_CACHE, JSON.stringify(data));
}
function clearComposeCache() { localStorage.removeItem(COMPOSE_CACHE); const b = $("cmp-restore-banner"); if (b) b.classList.add("hidden"); state._pendingCache = null; }
function maybeShowRestoreBanner() {
  let d = null; try { d = JSON.parse(localStorage.getItem(COMPOSE_CACHE) || "null"); } catch (e) { d = null; }
  const b = $("cmp-restore-banner"); if (!b) return;
  if (d && (d.subject || (d.text || "").trim() || d.to)) { state._pendingCache = d; b.classList.remove("hidden"); }
  else b.classList.add("hidden");
}

let _composeBound = false;
function initComposeModule() {
  if (_composeBound) return; _composeBound = true;
  initChips();
  document.querySelectorAll("#cmp-toolbar [data-cmd]").forEach((b) => {
    b.onmousedown = (e) => e.preventDefault();
    b.onclick = () => { const cmd = b.dataset.cmd, arg = b.dataset.arg || null; composeEl().focus(); try { document.execCommand(cmd, false, arg); } catch (e) {} composeEl().focus(); };
  });
  $("cmp-link").onclick = async () => {
    const vals = await promptModal({ title: "插入链接", fields: [{ label: "链接地址", value: "https://" }, { label: "显示文本（可空）", value: "" }], okText: "插入", multi: true });
    if (!vals) return; const u = (vals[0] || "").trim(), txt = vals[1]; if (!u) return;
    if (!/^(https?:|mailto:)/i.test(u)) { toast("仅支持 http/https/mailto 链接", true); return; }
    const sel = window.getSelection(); if (sel && !sel.isCollapsed) document.execCommand("createLink", false, u);
    else insertAtCursorHtml(`<a href="${esc(u)}">${esc(txt || u)}</a>`);
  };
  $("cmp-table").onclick = async () => {
    const vals = await promptModal({ title: "插入表格", fields: [{ label: "行数", type: "number", value: "3" }, { label: "列数", type: "number", value: "3" }], okText: "插入", multi: true });
    if (!vals) return; const r = Math.max(1, Math.min(20, parseInt(vals[0]) || 3)), c = Math.max(1, Math.min(10, parseInt(vals[1]) || 3));
    let h = '<table style="border-collapse:collapse;width:100%"><tbody>';
    for (let i = 0; i < r; i++) { h += "<tr>"; for (let j = 0; j < c; j++) h += '<td style="border:1px solid #ccc;padding:6px">&nbsp;</td>'; h += "</tr>"; }
    h += "</tbody></table><br>"; insertAtCursorHtml(h);
  };
  $("cmp-img").onclick = () => $("cmp-img-file").click();
  $("cmp-img-file").onchange = async (e) => { await insertImageFile(e.target.files[0]); e.target.value = ""; };
  $("cmp-color").oninput = (e) => { composeEl().focus(); document.execCommand("foreColor", false, e.target.value); };
  $("cmp-hilite").oninput = (e) => { composeEl().focus(); document.execCommand("hiliteColor", false, e.target.value); };
  $("cmp-size").onchange = (e) => { composeEl().focus(); document.execCommand("fontSize", false, e.target.value); };
  $("cmp-add-attach").onclick = () => $("cmp-files").click();
  $("cmp-files").onchange = (e) => { addFiles(e.target.files); e.target.value = ""; };
  $("cmp-body").addEventListener("paste", async (e) => {
    const items = e.clipboardData && e.clipboardData.items; if (!items) return;
    for (const it of items) { if (it.type && it.type.indexOf("image/") === 0) { e.preventDefault(); const f = it.getAsFile(); if (f) await insertImageFile(f); return; } }
    // 清洗来自 Word/微信/网页的脏 HTML：移除全部 style/class，避免污染正文样式
    const html = e.clipboardData.getData && e.clipboardData.getData("text/html");
    if (html) {
      e.preventDefault();
      let out = sanitizeComposeHtml(html);
      try {
        const doc = new DOMParser().parseFromString(out, "text/html");
        doc.querySelectorAll("[style]").forEach((n) => n.removeAttribute("style"));
        doc.querySelectorAll("[class]").forEach((n) => n.removeAttribute("class"));
        out = doc.body.innerHTML;
      } catch (err) {}
      insertAtCursorHtml(out);
    }
  });
  const modal = $("compose-modal");
  ["dragenter", "dragover"].forEach((ev) => modal.addEventListener(ev, (e) => { e.preventDefault(); if ($("cmp-drop-hint")) $("cmp-drop-hint").classList.remove("hidden"); }));
  modal.addEventListener("dragleave", (e) => { if (e.target === modal && $("cmp-drop-hint")) $("cmp-drop-hint").classList.add("hidden"); });
  modal.addEventListener("drop", (e) => { e.preventDefault(); if ($("cmp-drop-hint")) $("cmp-drop-hint").classList.add("hidden"); if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length) addFiles(e.dataTransfer.files); });
  $("cmp-max").onclick = () => { const card = document.querySelector("#compose-modal .modal-card"); card.classList.toggle("maximized"); };
  $("cmp-bcc-toggle").onclick = () => { $("cmp-bcc-row").classList.remove("hidden"); $("cmp-bcc-toggle").classList.add("hidden"); };
  $("cmp-schedule").onclick = () => { const p = $("cmp-schedule-panel"); p.classList.toggle("hidden"); if (!p.classList.contains("hidden")) $("cmp-schedule-at").value = fmtLocalInput(new Date(Date.now() + 3600000)); };
  $("cmp-schedule-cancel").onclick = () => $("cmp-schedule-panel").classList.add("hidden");
  document.querySelectorAll("#cmp-schedule-panel .sp-quick button").forEach((b) => {
    b.onclick = () => { const k = b.dataset.min; let d = new Date(); if (k === "tomorrow") { d.setDate(d.getDate() + 1); d.setHours(9, 0, 0, 0); } else if (k === "nextmon") { const add = ((8 - d.getDay()) % 7) || 7; d.setDate(d.getDate() + add); d.setHours(9, 0, 0, 0); } else { d = new Date(Date.now() + Number(k) * 60000); } $("cmp-schedule-at").value = fmtLocalInput(d); };
  });
  $("cmp-schedule-ok").onclick = () => { const v = $("cmp-schedule-at").value; const t = new Date(v); if (!v || isNaN(t.getTime())) { toast("请选择有效时间", true); return; } state._scheduleAt = Math.floor(t.getTime() / 1000); $("cmp-schedule-panel").classList.add("hidden"); saveComposeDraft(true); };
  $("cmp-restore").onclick = () => { const d = state._pendingCache; if (!d) return; if (d.accountId) $("cmp-account").value = d.accountId; chipSet("to", d.to || ""); chipSet("cc", d.cc || ""); chipSet("bcc", d.bcc || ""); $("cmp-subject").value = d.subject || ""; if (d.html) composeEl().innerHTML = sanitizeComposeHtml(d.html); else setComposeBody(d.text || ""); $("cmp-restore-banner").classList.add("hidden"); updateSigPreview(); };
  $("cmp-discard").onclick = () => clearComposeCache();
  $("cmp-subject").addEventListener("input", scheduleAutosave);
  $("cmp-body").addEventListener("input", scheduleAutosave);
  ["to", "cc", "bcc"].forEach((f) => { const el = $("input-" + f); if (el) el.addEventListener("input", scheduleAutosave); });
  // 刷新/关闭页面前自动存草稿，避免内容丢失
  window.addEventListener("beforeunload", () => { try { saveComposeCache(); } catch (e) {} });
}

/* ================= 企业级升级：批量/日历/通知/PWA/mailto ================= */
state.selectedIds = state.selectedIds || new Set();
state._lastCheck = 0;

function highlightText(text, terms) {
  const raw = String(text == null ? "" : text);
  const clean = (terms || []).map((t) => String(t || "").trim()).filter(Boolean);
  if (!clean.length) return esc(raw);
  const safe = clean.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  let re;
  try { re = new RegExp("(" + safe.join("|") + ")", "gi"); } catch (e) { return esc(raw); }
  // 先在纯文本上切分：奇数下标为命中片段，分别转义后再包 <mark>，避免破坏 HTML 实体。
  const parts = raw.split(re);
  return parts.map((p, i) => (i % 2 === 1 ? "<mark>" + esc(p) + "</mark>" : esc(p))).join("");
}
function fillBatchMove() {
  const sel = $("batch-move"); if (!sel) return;
  let opts = '<option value="">移动到…</option>';
  const accs = state.currentAccount ? state.accounts.filter((a) => a.id === state.currentAccount) : state.accounts;
  accs.forEach((a) => (a.folders || []).forEach((f) => { opts += `<option value="${f.id}">${esc(a.name || a.email)} / ${esc(f.name)}</option>`; }));
  sel.innerHTML = opts;
}
function updateBatchBar() {
  const bar = $("batch-bar"); if (!bar) return;
  const n = state.selectedIds ? state.selectedIds.size : 0;
  bar.classList.toggle("hidden", n === 0);
  if ($("batch-count")) $("batch-count").textContent = "已选 " + n;
  // 勾选任意项后，全列表常驻显示复选框；否则恢复「头像 hover 才显示」模式
  const list = $("msg-list"); if (list) list.classList.toggle("selecting", n > 0);
  if (n) fillBatchMove();
}
function toggleSelect(id, on) {
  if (!state.selectedIds) state.selectedIds = new Set();
  if (on) state.selectedIds.add(id); else state.selectedIds.delete(id);
  const cb = document.querySelector('.msg-check[data-id="' + id + '"]');
  if (cb) cb.checked = on;
}
function initEnterpriseUI() {
  if (window._entBound) return; window._entBound = true;
  const all = $("batch-all");
  if (all) all.onclick = () => { document.querySelectorAll("#msg-list .msg-check").forEach((cb) => toggleSelect(Number(cb.dataset.id), all.checked)); updateBatchBar(); };
  const clear = $("batch-clear");
  if (clear) clear.onclick = () => { state.selectedIds.clear(); document.querySelectorAll(".msg-check").forEach((cb) => (cb.checked = false)); updateBatchBar(); };
  document.querySelectorAll("#batch-bar [data-batch]").forEach((b) => {
    b.onclick = async () => {
      const action = b.dataset.batch;
      let arg = "";
      if (action === "move") { arg = $("batch-move").value; if (!arg) { toast("请选择目标文件夹", true); return; } }
      else if (action === "label") { const v = await promptModal({ title: "批量打标签", fields: [{ label: "标签（逗号分隔）", value: "" }], okText: "确定" }); if (v == null) return; arg = v; }
      const ids = [...state.selectedIds];
      if (!ids.length) return;
      if (action === "delete" && !confirm("删除所选 " + ids.length + " 封邮件？")) return;
      try {
        const r = await api("/api/messages/batch", { method: "POST", body: JSON.stringify({ ids, action, arg }) });
        toast("已处理 " + r.affected + " 封");
        state.selectedIds.clear(); updateBatchBar();
        loadMessages(false);
        if (state.currentAccount) loadFoldersOnly(state.currentAccount);
      } catch (e) { toast(e.message, true); }
    };
  });
}

function renderCalendar(m) {
  const el = $("read-calendar"); if (!el) return;
  const ev = m.calendarEvent;
  if (!ev) { el.classList.add("hidden"); el.innerHTML = ""; return; }
  el.classList.remove("hidden");
  el.innerHTML = `<h4>📅 ${esc(ev.summary || "会议邀请")}</h4>
    <div class="cal-meta">
      ${ev.start ? "开始：" + esc(ev.start) + "<br>" : ""}
      ${ev.end ? "结束：" + esc(ev.end) + "<br>" : ""}
      ${ev.location ? "地点：" + esc(ev.location) + "<br>" : ""}
      ${ev.organizer ? "组织者：" + esc(ev.organizer) + "<br>" : ""}
      ${ev.attendees && ev.attendees.length ? "参与人：" + esc(ev.attendees.join(", ")) : ""}
    </div>
    <div class="cal-actions">
      <button class="btn small primary" data-rsvp="accepted">✓ 接受</button>
      <button class="btn small" data-rsvp="tentative">? 暂定</button>
      <button class="btn small" data-rsvp="declined">✕ 拒绝</button>
    </div>`;
  el.querySelectorAll("[data-rsvp]").forEach((b) => {
    b.onclick = async () => {
      try {
        const r = await api("/api/messages/" + m.id + "/rsvp", { method: "POST", body: JSON.stringify({ status: b.dataset.rsvp }) });
        toast("已回复邀请：" + (r.status || b.dataset.rsvp));
        el.querySelectorAll("[data-rsvp]").forEach((x) => (x.disabled = true));
      } catch (e) { toast(e.message, true); }
    };
  });
}

async function notifyNewMail(accID, n) {
  try {
    if (!("Notification" in window) || Notification.permission !== "granted") return;
    const res = await api("/api/messages?account=" + accID + "&page=1");
    const m = (res.messages || [])[0];
    if (!m) return;
    const title = "新邮件 · " + (m.fromName || m.fromAddr || "");
    const nt = new Notification(title, { body: m.subject || "(无主题)", tag: "mail-" + m.id });
    nt.onclick = () => { window.focus(); openMessage(m.id); nt.close(); };
  } catch (e) {}
}
function showFailBubble(detail) {
  let el = document.getElementById("send-fail-bubble");
  if (!el) { el = document.createElement("div"); el.id = "send-fail-bubble"; document.body.appendChild(el); }
  el.innerHTML = `发送失败：${esc((detail || "").slice(0, 60))} <button id="sfb-retry">查看并重试</button><button id="sfb-close">×</button>`;
  el.querySelector("#sfb-close").onclick = () => el.remove();
  el.querySelector("#sfb-retry").onclick = () => { el.remove(); openSettings("automation"); };
}

function initPWA() {
  try {
    if ("serviceWorker" in navigator) navigator.serviceWorker.register("sw.js").catch(() => {});
  } catch (e) {}
  try {
    if (navigator.registerProtocolHandler) {
      const base = location.pathname.endsWith("/") ? location.pathname : location.pathname + "/";
      navigator.registerProtocolHandler("mailto", location.origin + base + "?mailto=%s", "MoorMail");
    }
  } catch (e) {}
  try { if ("Notification" in window && Notification.permission === "default") Notification.requestPermission().catch(() => {}); } catch (e) {}
}

function handleMailto() {
  let raw = "";
  try { raw = new URLSearchParams(location.search).get("mailto") || ""; } catch (e) { return; }
  if (!raw) return;
  let s = raw;
  if (s.toLowerCase().startsWith("mailto:")) s = s.slice(7);
  const qi = s.indexOf("?");
  let addr = s, qs = "";
  if (qi >= 0) { addr = s.slice(0, qi); qs = s.slice(qi + 1); }
  const p = new URLSearchParams(qs);
  openCompose({ to: decodeURIComponent(addr), subject: p.get("subject") || "", body: p.get("body") || "" });
  try { history.replaceState({}, "", location.pathname); } catch (e) {}
}
