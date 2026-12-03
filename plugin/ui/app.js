import {
  App,
  applyDocumentTheme,
  applyHostStyleVariables,
} from '@modelcontextprotocol/ext-apps';

const app = new App({ name: 'AGY Nexus', version: '0.1.1' }, {});
let latestState = null;
let latestPairing = null;
let pollTimer = null;

const $ = (id) => document.getElementById(id);

function showToast(msg) {
  const el = $('toast');
  el.textContent = msg;
  el.classList.remove('hidden');
  clearTimeout(showToast._t);
  showToast._t = setTimeout(() => el.classList.add('hidden'), 2800);
}

function escapeHtml(s) {
  return String(s ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

async function callTool(name, args = {}) {
  const res = await app.callServerTool({ name, arguments: args });
  return res?.structuredContent ?? null;
}

function render(state) {
  latestState = state;
  const banner = $('banner');
  const cards = $('status-cards');

  if (!state || !state.daemonOnline) {
    $('subtitle').textContent = `本地守护进程未连接 (${state?.daemonUrl || '127.0.0.1:18490'})`;
    banner.textContent = `提示：${state?.error || '请先在 Windows 本机运行 agy-nexus-daemon.exe，启动后点击右上角“刷新”。'}`;
    banner.classList.remove('hidden');
    cards.innerHTML = `
      <div class="stat-card"><div class="stat-label">本地守护进程</div><div class="stat-value"><span class="dot err"></span>未运行</div></div>
      <div class="stat-card"><div class="stat-label">LS 环境上报</div><div class="stat-value"><span class="dot ${state?.lsEnvPresent ? 'ok' : 'warn'}"></span>${state?.lsEnvPresent ? '已就绪' : '无环境变量'}</div></div>
    `;
    $('account-list').innerHTML = '<div class="muted">等待守护进程上线…</div>';
    return;
  }

  const h = state.health || {};
  const ls = h.ls || {};
  const tun = h.tunnel || {};
  const sw = h.switchState || {};
  const accs = state.accounts?.profiles || [];
  const activeId = state.accounts?.activeProfileId || h.activeProfileId || '';

  $('subtitle').textContent = `${h.hostname || 'Windows'} · Daemon v${h.version || '0.1.0'} · ${h.launchMode || 'codex-guard'}`;

  if (sw.inProgress) {
    banner.textContent = `正在执行账号切换 / 重启：阶段 [${sw.stage || 'working'}]…`;
    banner.classList.remove('hidden');
    startPolling();
  } else if (sw.stage === 'failed' && sw.error) {
    banner.textContent = `上次切换失败：${sw.error}`;
    banner.classList.remove('hidden');
  } else {
    banner.classList.add('hidden');
  }

  cards.innerHTML = `
    <div class="stat-card">
      <div class="stat-label">HZ 反向隧道</div>
      <div class="stat-value"><span class="dot ${tun.connected ? 'ok' : 'err'}"></span>${tun.connected ? '已连接' : '未连接'}</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">AGY 后端 (LS)</div>
      <div class="stat-value"><span class="dot ${ls.httpsPort > 0 ? 'ok' : 'warn'}"></span>${ls.httpsPort > 0 ? `:${ls.httpsPort}${ls.hasCsrfToken ? ' · CSRF✓' : ''}` : '探测中'}</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">代理通道 (7891)</div>
      <div class="stat-value"><span class="dot ${h.proxyGuardHealthy ? 'ok' : 'err'}"></span>${h.proxyGuardHealthy ? '正常' : '不可达'}</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">当前账号</div>
      <div class="stat-value">${escapeHtml(h.activeProfileName || ls.accountEmail || '未录入快照')}</div>
    </div>
  `;

  if (!$('cap-email').value && ls.accountEmail) {
    $('cap-email').placeholder = `自动识别：${ls.accountEmail}`;
  }

  $('acc-count').textContent = `${accs.length} 个账号`;
  if (!accs.length) {
    $('account-list').innerHTML = '<div class="muted">还没有保存任何账号快照。在上方输入昵称点击“保存当前快照”即可录入当前账号。</div>';
  } else {
    $('account-list').innerHTML = accs.map((p) => {
      const isActive = p.id === activeId;
      return `
        <div class="acc-item ${isActive ? 'active' : ''}">
          <div>
            <div class="acc-title">
              ${escapeHtml(p.name)}
              ${isActive ? '<span class="badge">当前活跃</span>' : ''}
            </div>
            <div class="acc-meta">${escapeHtml(p.email || '未填邮箱')} ${p.note ? '· ' + escapeHtml(p.note) : ''} · Scope: ${escapeHtml(p.scopeId || '-')}</div>
          </div>
          <div class="acc-actions">
            <button class="btn primary sm" data-action="switch" data-id="${escapeHtml(p.id)}" ${sw.inProgress ? 'disabled' : ''}>${isActive ? '重新激活' : '切换'}</button>
            <button class="btn ghost sm" data-action="recapture" data-id="${escapeHtml(p.id)}" data-name="${escapeHtml(p.name)}">更新快照</button>
            <button class="btn danger sm" data-action="delete" data-id="${escapeHtml(p.id)}" data-name="${escapeHtml(p.name)}">删除</button>
          </div>
        </div>
      `;
    }).join('');
  }

  const cfg = state.config || {};
  if (document.activeElement?.tagName !== 'INPUT' && document.activeElement?.tagName !== 'SELECT') {
    $('cfg-relay-url').value = cfg.relayUrl || '';
    $('cfg-public-url').value = cfg.relayPublicUrl || '';
    $('cfg-launch-mode').value = cfg.launchMode || 'codex-guard';
    $('cfg-proxy-addr').value = cfg.proxyAddr || 'http://127.0.0.1:7891';
  }
}

function startPolling() {
  if (pollTimer) return;
  pollTimer = setInterval(async () => {
    try {
      const st = await callTool('nexus_get_state');
      if (st) render(st);
      if (!st?.health?.switchState?.inProgress) {
        clearInterval(pollTimer);
        pollTimer = null;
      }
    } catch {
      // ignore transient reconnect during AGY restart
    }
  }, 2000);
}

async function refresh() {
  const st = await callTool('nexus_get_state');
  if (st) render(st);
}

// Tabs
document.querySelectorAll('.tab').forEach((btn) => {
  btn.addEventListener('click', () => {
    document.querySelectorAll('.tab').forEach((b) => b.classList.remove('active'));
    btn.classList.add('active');
    const target = btn.dataset.tab;
    ['accounts', 'pairing', 'settings'].forEach((t) => {
      $(`tab-${t}`).classList.toggle('hidden', t !== target);
    });
  });
});

$('btn-refresh').addEventListener('click', async () => {
  await refresh();
  showToast('已刷新状态');
});

$('btn-restart').addEventListener('click', async () => {
  const res = await callTool('nexus_restart_agy');
  if (res?.ok) {
    showToast('正在通过 CodexProxyGuard 代理重启 AGY…');
    startPolling();
  } else {
    showToast(res?.result?.error || '重启请求失败');
  }
});

$('btn-capture').addEventListener('click', async () => {
  const name = $('cap-name').value.trim();
  if (!name) {
    showToast('请先输入账号昵称');
    return;
  }
  const email = $('cap-email').value.trim();
  const note = $('cap-note').value.trim();
  const res = await callTool('nexus_capture_account', { name, email: email || undefined, note: note || undefined });
  if (res?.ok) {
    $('cap-name').value = '';
    $('cap-note').value = '';
    if (res.state) render(res.state);
    showToast(`已保存快照「${name}」`);
  } else {
    showToast(res?.result?.error || '保存快照失败');
  }
});

$('account-list').addEventListener('click', async (ev) => {
  const btn = ev.target.closest('button[data-action]');
  if (!btn) return;
  const action = btn.dataset.action;
  const id = btn.dataset.id;
  const name = btn.dataset.name || id;

  if (action === 'switch') {
    const res = await callTool('nexus_switch_account', { profileId: id });
    if (res?.ok) {
      showToast('切号已启动，AGY 将自动重启…');
      startPolling();
    } else {
      showToast(res?.result?.error || '切号失败');
    }
  } else if (action === 'recapture') {
    const res = await callTool('nexus_capture_account', { id, name });
    if (res?.ok) {
      if (res.state) render(res.state);
      showToast(`已用当前凭据覆盖更新「${name}」`);
    } else {
      showToast(res?.result?.error || '更新失败');
    }
  } else if (action === 'delete') {
    const res = await callTool('nexus_delete_account', { id });
    if (res?.ok) {
      if (res.state) render(res.state);
      showToast(`已删除账号「${name}」`);
    } else {
      showToast(res?.result?.error || '删除失败');
    }
  }
});

$('btn-load-pairing').addEventListener('click', async () => {
  const res = await callTool('nexus_get_pairing');
  if (!res?.ok || !res.pairing) {
    showToast('获取配对信息失败');
    return;
  }
  latestPairing = res.pairing;
  $('pair-url').textContent = res.pairing.serverUrl || '';
  $('pair-token').textContent = res.pairing.clientToken || '';
  $('pair-auth').textContent = res.pairing.authUrl || '';
  $('pairing-box').classList.remove('hidden');
});

$('btn-copy-json').addEventListener('click', async () => {
  if (!latestPairing) return;
  const payload = JSON.stringify({
    serverUrl: latestPairing.serverUrl,
    clientToken: latestPairing.clientToken,
  });
  await navigator.clipboard.writeText(payload);
  showToast('已复制平板配对 JSON');
});

$('btn-copy-auth').addEventListener('click', async () => {
  if (!latestPairing?.authUrl) return;
  await navigator.clipboard.writeText(latestPairing.authUrl);
  showToast('已复制直连认证 URL');
});

$('btn-save-cfg').addEventListener('click', async () => {
  const payload = {
    relayUrl: $('cfg-relay-url').value.trim(),
    relayPublicUrl: $('cfg-public-url').value.trim(),
    launchMode: $('cfg-launch-mode').value,
    proxyAddr: $('cfg-proxy-addr').value.trim(),
  };
  const ts = $('cfg-tunnel-secret').value.trim();
  const ct = $('cfg-client-token').value.trim();
  if (ts) payload.tunnelSecret = ts;
  if (ct) payload.clientToken = ct;
  const res = await callTool('nexus_update_config', payload);
  if (res?.ok) {
    $('cfg-tunnel-secret').value = '';
    $('cfg-client-token').value = '';
    if (res.state) render(res.state);
    showToast('配置已保存（若修改了隧道地址/密钥请重启守护进程）');
  } else {
    showToast(res?.result?.error || '保存配置失败');
  }
});

// Connect MCP App SDK
app.ontoolresult = (result) => {
  if (result?.structuredContent) {
    render(result.structuredContent);
  }
};

app.onhostcontextchanged = (ctx) => {
  if (ctx?.theme) applyDocumentTheme(ctx.theme);
  if (ctx?.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
};

await app.connect();
const ctx = app.getHostContext();
if (ctx?.theme) applyDocumentTheme(ctx.theme);
if (ctx?.styles?.variables) applyHostStyleVariables(ctx.styles.variables);

if (!latestState) {
  await refresh();
}
